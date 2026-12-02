<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class LooseComparisonCheck implements Check
{
    public function id(): string
    {
        return 'loose-comparison';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = array_merge(
            $config->stringList('paths.source', ['src', 'bin', 'tools']),
            $config->stringList('paths.templates', ['ui'])
        );
        $files = $scanner->findFiles($paths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];
                if ($tok->id === T_IS_EQUAL || $tok->id === T_IS_NOT_EQUAL) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'loose-equality',
                        "Loose comparison operator '{$tok->text}' is forbidden; use === or !=="
                    );
                    continue;
                }

                if ($tok->id === T_EMPTY) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'banned-empty',
                        'empty() is forbidden; use explicit strict checks'
                    );
                    continue;
                }

                $fn = PhpTokenizer::globalFunctionName($tok);
                if ($fn === null || !in_array($fn, ['in_array', 'array_search', 'array_keys'], true)) {
                    continue;
                }
                if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                    continue;
                }
                $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($nextIdx === null || $tokens[$nextIdx]->text !== '(') {
                    continue;
                }

                $call = PhpTokenizer::extractCallArguments($tokens, $nextIdx);
                if ($call === null) {
                    continue;
                }
                $args = $call['args'];

                // array_keys($arr) with 1 arg is safe; 2+ args performs a loose filter unless strict: true.
                if ($fn === 'array_keys' && count($args) <= 1) {
                    continue;
                }

                if (!$this->hasStrictTrueArg($args)) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'missing-strict-flag',
                        "{$fn}() must pass strict: true (3rd argument true)"
                    );
                }
            }
        }

        return $violations;
    }

    /**
     * @param list<list<\PhpToken>> $args
     */
    private function hasStrictTrueArg(array $args): bool
    {
        foreach ($args as $idx => $argTokens) {
            // Positional 3rd argument: must be literal true.
            if ($idx === 2 && count($argTokens) === 1 && $argTokens[0]->id === T_STRING && strtolower($argTokens[0]->text) === 'true') {
                return true;
            }
            // Named argument: strict: true
            if (
                count($argTokens) >= 3
                && $argTokens[0]->id === T_STRING
                && strtolower($argTokens[0]->text) === 'strict'
                && $argTokens[1]->text === ':'
                && $argTokens[2]->id === T_STRING
                && strtolower($argTokens[2]->text) === 'true'
            ) {
                return true;
            }
        }
        return false;
    }
}
