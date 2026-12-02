<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class BannedFunctionsCheck implements Check
{
    private const BANNED_CALLS = [
        'eval',
        'exec',
        'shell_exec',
        'system',
        'passthru',
        'proc_open',
        'popen',
        'var_dump',
        'dd',
    ];

    public function id(): string
    {
        return 'banned-functions';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = array_merge(
            $config->stringList('paths.source', ['src', 'bin', 'tools']),
            $config->stringList('paths.templates', ['ui'])
        );
        $allowlist = $config->stringList('owners.processAllowlist', ['tools/Git/GitRunner.php']);
        $files = $scanner->findFiles($paths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);
            $inBacktick = false;
            $isProcessAllowed = RepoScanner::pathMatchesAnyPrefix($relPath, $allowlist);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];

                if ($tok->text === '`') {
                    if (!$inBacktick) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'backtick-exec',
                            'Backtick shell execution operator is forbidden'
                        );
                    }
                    $inBacktick = !$inBacktick;
                    continue;
                }

                if ($inBacktick || PhpTokenizer::isIgnorable($tok)) {
                    continue;
                }

                if ($tok->text === '@') {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'error-suppression',
                        'Error suppression operator @ is forbidden'
                    );
                    continue;
                }

                if ($tok->id === T_EVAL) {
                    if (!PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'banned-call',
                            'Call to eval() is forbidden'
                        );
                    }
                    continue;
                }

                $lower = PhpTokenizer::globalFunctionName($tok);
                if ($lower === null || !in_array($lower, self::BANNED_CALLS, true)) {
                    continue;
                }

                if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                    continue;
                }

                $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($nextIdx === null || $tokens[$nextIdx]->text !== '(') {
                    continue;
                }

                if ($lower === 'proc_open' && $isProcessAllowed) {
                    continue;
                }

                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $tok->line,
                    'banned-call',
                    "Call to {$lower}() is forbidden"
                );
            }
        }

        return $violations;
    }
}
