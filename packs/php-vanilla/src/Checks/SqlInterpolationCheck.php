<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class SqlInterpolationCheck implements Check
{
    public function id(): string
    {
        return 'sql-interpolation';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = $config->stringList('paths.source', ['src', 'bin', 'tools']);
        $dataDirs = $config->stringList('dataDirs', ['Data', 'src/Kernel/Database']);
        $files = $scanner->findFiles($paths, ['php'], false);
        $violations = [];

        foreach ($files as $relPath) {
            if (!SqlOutsideDataCheck::isInsideDataLayer($relPath, $dataDirs)) {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $this->inspectDataFile($tokens, $relPath, $violations);
        }

        return $violations;
    }

    /**
     * @param list<\PhpToken> $tokens
     * @param list<Violation> $violations
     */
    private function inspectDataFile(array $tokens, string $relPath, array &$violations): void
    {
        $count = count($tokens);

        // 1. Check interpolated double-quoted strings and heredocs containing SQL.
        for ($i = 0; $i < $count; $i++) {
            $tok = $tokens[$i];
            if ($tok->text === '"' || $tok->id === T_START_HEREDOC) {
                $endMarker = $tok->text === '"' ? '"' : null;
                $buf = '';
                $hasVar = false;
                $startLine = $tok->line;

                for ($j = $i + 1; $j < $count; $j++) {
                    $inner = $tokens[$j];
                    if ($endMarker !== null && $inner->text === '"') {
                        $i = $j;
                        break;
                    }
                    if ($endMarker === null && $inner->id === T_END_HEREDOC) {
                        $i = $j;
                        break;
                    }
                    if ($inner->id === T_VARIABLE || $inner->id === T_CURLY_OPEN || $inner->id === T_DOLLAR_OPEN_CURLY_BRACES) {
                        $hasVar = true;
                    } elseif ($inner->id === T_ENCAPSED_AND_WHITESPACE) {
                        $buf .= $inner->text;
                    }
                }

                if ($hasVar && SqlOutsideDataCheck::looksLikeSqlStatement($buf)) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $startLine,
                        'sql-string-interpolation',
                        'Variable interpolation inside SQL string is forbidden; use bound parameters'
                    );
                }
            }
        }

        // 2. Check string concatenation ('.' or '.=') involving SQL literals, plus sprintf/implode building SQL.
        for ($i = 0; $i < $count; $i++) {
            $tok = $tokens[$i];
            if (PhpTokenizer::isIgnorable($tok)) {
                continue;
            }

            if ($tok->text === '.' || $tok->id === T_CONCAT_EQUAL) {
                if ($this->statementHasSqlLiteral($tokens, $i)) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'sql-concatenation',
                        'Dynamic string concatenation in SQL query is forbidden; use bound parameters'
                    );
                }
                continue;
            }

            $fn = PhpTokenizer::globalFunctionName($tok);
            if ($fn === 'sprintf' || $fn === 'implode') {
                if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                    continue;
                }
                $parenIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($parenIdx === null || $tokens[$parenIdx]->text !== '(') {
                    continue;
                }
                if ($fn === 'sprintf') {
                    $call = PhpTokenizer::extractCallArguments($tokens, $parenIdx);
                    if ($call !== null && $call['args'] !== []) {
                        $firstArg = $call['args'][0];
                        if (count($firstArg) === 1 && $firstArg[0]->id === T_CONSTANT_ENCAPSED_STRING) {
                            $fmt = PhpTokenizer::unquoteString($firstArg[0]->text);
                            if (SqlOutsideDataCheck::looksLikeSqlStatement($fmt)) {
                                $violations[] = new Violation(
                                    $this->id(),
                                    $relPath,
                                    $tok->line,
                                    'sql-sprintf',
                                    'sprintf() in SQL query construction is forbidden; use bound parameters'
                                );
                            }
                        }
                    }
                } elseif ($this->statementHasSqlLiteral($tokens, $i)) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'sql-implode',
                        'implode() in SQL query construction is forbidden; use bound array parameters (= ANY(...))'
                    );
                }
            }
        }
    }

    /**
     * Scan within current statement boundaries (;, {, }) around $index for a SQL string literal.
     *
     * @param list<\PhpToken> $tokens
     */
    private function statementHasSqlLiteral(array $tokens, int $index): bool
    {
        $start = $index;
        while ($start > 0) {
            $t = $tokens[$start - 1]->text;
            if ($t === ';' || $t === '{' || $t === '}') {
                break;
            }
            $start--;
        }

        $count = count($tokens);
        $end = $index;
        while ($end + 1 < $count) {
            $t = $tokens[$end + 1]->text;
            if ($t === ';' || $t === '{' || $t === '}') {
                break;
            }
            $end++;
        }

        $combined = '';
        for ($k = $start; $k <= $end; $k++) {
            $tok = $tokens[$k];
            if ($tok->id === T_CONSTANT_ENCAPSED_STRING) {
                $combined .= PhpTokenizer::unquoteString($tok->text) . ' ';
            } elseif ($tok->id === T_ENCAPSED_AND_WHITESPACE) {
                $combined .= $tok->text . ' ';
            }
        }

        return SqlOutsideDataCheck::looksLikeSqlStatement($combined);
    }
}
