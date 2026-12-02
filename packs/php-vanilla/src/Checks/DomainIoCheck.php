<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class DomainIoCheck implements Check
{
    private const BANNED_IO_FUNCTIONS = [
        'file_get_contents',
        'file_put_contents',
        'fopen',
        'fwrite',
        'fread',
        'unlink',
        'rename',
        'mkdir',
        'rmdir',
        'scandir',
        'glob',
        'copy',
        'move_uploaded_file',
        'proc_open',
        'exec',
        'shell_exec',
        'system',
        'passthru',
        'popen',
    ];

    private const HTTP_SUPERGLOBALS = [
        '$_GET',
        '$_POST',
        '$_COOKIE',
        '$_SERVER',
        '$_FILES',
        '$_REQUEST',
        '$_SESSION',
    ];

    public function id(): string
    {
        return 'domain-io';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $modulesDir = trim($config->string('modulesDir', 'src/Modules'), '/');
        $domainSubdir = trim($config->string('domainSubdir', 'Domain'), '/');
        if ($modulesDir === '' || $domainSubdir === '') {
            return [];
        }

        $allModuleFiles = $scanner->findFiles([$modulesDir], ['php'], false);
        $domainNeedle = '/' . $domainSubdir . '/';
        $violations = [];

        foreach ($allModuleFiles as $relPath) {
            if (strpos($relPath, $domainNeedle) === false) {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];
                if (PhpTokenizer::isIgnorable($tok)) {
                    continue;
                }

                if ($tok->id === T_VARIABLE && in_array($tok->text, self::HTTP_SUPERGLOBALS, true)) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'domain-superglobal',
                        "Domain layer must not access {$tok->text}"
                    );
                    continue;
                }

                $fqnTrimmed = ltrim($tok->text, '\\');
                if (
                    ($tok->id === T_STRING || $tok->id === T_NAME_QUALIFIED || $tok->id === T_NAME_FULLY_QUALIFIED)
                    && (strcasecmp($fqnTrimmed, 'PDO') === 0 || strcasecmp($fqnTrimmed, 'Pdo\\Pgsql') === 0)
                ) {
                    if (!PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'domain-pdo',
                            "Domain layer must not reference {$fqnTrimmed}"
                        );
                        continue;
                    }
                }

                $fn = PhpTokenizer::globalFunctionName($tok);
                if ($fn === null) {
                    continue;
                }
                if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                    continue;
                }
                $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($nextIdx === null || $tokens[$nextIdx]->text !== '(') {
                    continue;
                }

                if (strpos($fn, 'curl_') === 0 || in_array($fn, self::BANNED_IO_FUNCTIONS, true)) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'domain-io-call',
                        "Domain layer must perform zero I/O (forbidden call {$fn}())"
                    );
                }
            }
        }

        return $violations;
    }
}
