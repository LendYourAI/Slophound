<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class MigrationImmutableCheck implements Check
{
    public function id(): string
    {
        return 'migration-immutable';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $migrationDirs = $config->stringList('paths.migrations', ['database/migrations']);
        $pattern = $config->string('migration.filenamePattern', '/^\d{14}_[a-z0-9_]+\.sql$/');
        $files = $scanner->findFiles($migrationDirs, ['sql'], false);
        $violations = [];

        foreach ($files as $relPath) {
            $base = basename($relPath);
            if (preg_match($pattern, $base) !== 1) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    1,
                    'invalid-migration-filename',
                    "Migration filename '{$base}' must match YYYYMMDDHHMMSS_description.sql"
                );
            }
        }

        $diffArgs = $this->resolveGitDiffArgs($scanner->repoDir(), $context);
        if ($diffArgs !== null) {
            $this->checkGitImmutability($scanner->repoDir(), $migrationDirs, $diffArgs, $violations);
        }

        return $violations;
    }

    /**
     * @return list<string>|null
     */
    private function resolveGitDiffArgs(string $repoDir, RunContext $context): ?array
    {
        if (!file_exists($repoDir . DIRECTORY_SEPARATOR . '.git')) {
            return null;
        }
        if ($context->staged) {
            return ['--cached'];
        }
        if ($context->rangeSpec !== null && strpos($context->rangeSpec, '-') !== 0) {
            return [$context->rangeSpec];
        }
        if ($context->baseRef !== null) {
            if (strpos($context->baseRef, '-') === 0) {
                return null;
            }
            $head = $context->headRef ?? 'HEAD';
            if (strpos($head, '-') === 0) {
                return null;
            }
            $sep = $this->hasMergeBase($repoDir, $context->baseRef, $head) ? '...' : '..';
            return [$context->baseRef . $sep . $head];
        }
        return null;
    }

    private function hasMergeBase(string $repoDir, string $baseRef, string $headRef): bool
    {
        $cmd = ['git', '-C', $repoDir, 'merge-base', '--', $baseRef, $headRef];
        $proc = proc_open($cmd, [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes);
        if (!is_resource($proc)) {
            return false;
        }
        fclose($pipes[0]);
        fclose($pipes[1]);
        fclose($pipes[2]);
        return proc_close($proc) === 0;
    }

    /**
     * @param list<string> $migrationDirs
     * @param list<string> $diffArgs
     * @param list<Violation> $violations
     */
    private function checkGitImmutability(
        string $repoDir,
        array $migrationDirs,
        array $diffArgs,
        array &$violations
    ): void {
        if ($migrationDirs === []) {
            return;
        }
        $cmd = array_merge(
            ['git', '-C', $repoDir, 'diff', '--raw', '-M', '-z'],
            $diffArgs,
            ['--'],
            $migrationDirs
        );
        $proc = proc_open($cmd, [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['pipe', 'w']], $pipes);
        if (!is_resource($proc)) {
            return;
        }
        fclose($pipes[0]);
        $stdout = stream_get_contents($pipes[1]);
        fclose($pipes[1]);
        fclose($pipes[2]);
        $code = proc_close($proc);
        if ($code !== 0 || !is_string($stdout) || $stdout === '') {
            return;
        }

        $tokens = explode("\0", $stdout);
        $count = count($tokens);
        $i = 0;

        while ($i < $count) {
            $tok = $tokens[$i++];
            if ($tok === '' || $tok[0] !== ':') {
                continue;
            }
            $parts = preg_split('/\s+/', substr($tok, 1));
            if ($parts === false || count($parts) < 5) {
                continue;
            }
            $status = $parts[4];
            if ($status[0] === 'R' || $status[0] === 'C') {
                if ($i + 1 >= $count) {
                    break;
                }
                $oldPath = str_replace('\\', '/', $tokens[$i]);
                $i += 2;
                if ($status[0] === 'R' && substr($oldPath, -4) === '.sql') {
                    $violations[] = new Violation(
                        $this->id(),
                        $oldPath,
                        1,
                        'immutable-migration-renamed',
                        "Existing migration {$oldPath} must not be renamed"
                    );
                }
                continue;
            }

            if ($i >= $count) {
                break;
            }
            $path = str_replace('\\', '/', $tokens[$i++]);
            if (substr($path, -4) === '.sql' && in_array($status[0], ['M', 'D', 'T'], true)) {
                $violations[] = new Violation(
                    $this->id(),
                    $path,
                    1,
                    'immutable-migration-modified',
                    "Existing migration {$path} must not be modified or deleted (status {$status})"
                );
            }
        }
    }
}
