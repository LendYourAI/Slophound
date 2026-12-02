<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class JsSinksCheck implements Check
{
    public function id(): string
    {
        return 'js-sinks';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $jsDirs = $config->stringList('paths.js', ['public/assets/js']);
        $files = $scanner->findFiles($jsDirs, ['js', 'mjs'], false);
        $violations = [];

        $patterns = [
            'unsafe-dom-sink' => '/\b(?:innerHTML|outerHTML)\b|\binsertAdjacentHTML\s*\(|\bdocument\s*\.\s*write\s*\(/',
            'unsafe-eval' => '/\beval\s*\(/',
            'unsafe-new-function' => '/\bnew\s+Function\s*\(/',
        ];

        foreach ($files as $relPath) {
            $stripped = self::stripJsCommentsAndStrings($scanner->readFile($relPath));
            foreach ($patterns as $ruleId => $regex) {
                if (preg_match_all($regex, $stripped, $matches, PREG_OFFSET_CAPTURE)) {
                    foreach ($matches[0] as $match) {
                        $line = substr_count(substr($stripped, 0, $match[1]), "\n") + 1;
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $line,
                            $ruleId,
                            "Unsafe JS sink '{$match[0]}' is forbidden; clone <template> nodes and use textContent"
                        );
                    }
                }
            }
        }

        return $violations;
    }

    /**
     * Strip JS comments and string literal bodies while preserving newlines and quote delimiters.
     */
    public static function stripJsCommentsAndStrings(string $js): string
    {
        $len = strlen($js);
        $out = '';
        $i = 0;

        while ($i < $len) {
            $ch = $js[$i];
            $next = $i + 1 < $len ? $js[$i + 1] : '';

            if ($ch === '/' && $next === '/') {
                while ($i < $len && $js[$i] !== "\n") {
                    $i++;
                }
                continue;
            }

            if ($ch === '/' && $next === '*') {
                $i += 2;
                while ($i < $len) {
                    if ($js[$i] === "\n") {
                        $out .= "\n";
                    }
                    if ($js[$i] === '*' && $i + 1 < $len && $js[$i + 1] === '/') {
                        $i += 2;
                        break;
                    }
                    $i++;
                }
                continue;
            }

            if ($ch === "'" || $ch === '"' || $ch === '`') {
                $quote = $ch;
                $out .= $quote . $quote;
                $i++;
                while ($i < $len) {
                    if ($js[$i] === "\n") {
                        $out .= "\n";
                    }
                    if ($js[$i] === '\\' && $i + 1 < $len) {
                        if ($js[$i + 1] === "\n") {
                            $out .= "\n";
                        }
                        $i += 2;
                        continue;
                    }
                    if ($js[$i] === $quote) {
                        $i++;
                        break;
                    }
                    $i++;
                }
                continue;
            }

            $out .= $ch;
            $i++;
        }

        return $out;
    }
}
