<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class SelectStarOffsetCheck implements Check
{
    public function id(): string
    {
        return 'select-star-offset';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = $config->stringList('paths.source', ['src', 'bin', 'tools']);
        $files = $scanner->findFiles($paths, ['php'], false);
        $violations = [];

        foreach ($files as $relPath) {
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            foreach ($tokens as $tok) {
                if ($tok->id !== T_CONSTANT_ENCAPSED_STRING && $tok->id !== T_ENCAPSED_AND_WHITESPACE) {
                    continue;
                }
                $text = $tok->id === T_CONSTANT_ENCAPSED_STRING
                    ? PhpTokenizer::unquoteString($tok->text)
                    : $tok->text;

                if (!SqlOutsideDataCheck::looksLikeSqlStatement($text)) {
                    continue;
                }

                if (
                    preg_match('/\bSELECT\s+(?:DISTINCT\s+)?(?:[a-zA-Z_][a-zA-Z0-9_]*\.\*|\*)(?=\s|,|\bFROM\b|$)/i', $text) === 1
                    || preg_match('/\bSELECT\b[^;]*,\s*(?:[a-zA-Z_][a-zA-Z0-9_]*\.\*|\*)(?=\s|,|\bFROM\b)/i', $text) === 1
                ) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'select-star',
                        'SELECT * / alias.* is forbidden; list columns explicitly'
                    );
                }

                if (preg_match('/\bOFFSET\b/i', $text) === 1) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'offset-pagination',
                        'SQL OFFSET pagination is forbidden; use keyset pagination'
                    );
                }
            }
        }

        return $violations;
    }
}
