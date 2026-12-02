<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class SqlOutsideDataCheck implements Check
{
    public function id(): string
    {
        return 'sql-outside-data';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = array_merge(
            $config->stringList('paths.source', ['src', 'bin', 'tools']),
            $config->stringList('paths.templates', ['ui'])
        );
        $dataDirs = $config->stringList('dataDirs', ['Data', 'src/Kernel/Database']);
        $files = $scanner->findFiles($paths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            if ($this->isInsideDataLayer($relPath, $dataDirs)) {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            foreach (PhpTokenizer::extractStringLiterals($tokens) as $lit) {
                if (self::looksLikeSqlStatement($lit['text'])) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $lit['line'],
                        'sql-outside-data',
                        'SQL statements are permitted only in Data/ and Kernel/Database layers'
                    );
                }
            }
        }

        return $violations;
    }

    public static function looksLikeSqlStatement(string $text): bool
    {
        if (preg_match('/\bINSERT\s+INTO\s+[a-zA-Z_`"]/i', $text) === 1) {
            return true;
        }
        if (preg_match('/\bUPDATE\s+[a-zA-Z_`".]+\s+SET\s+[a-zA-Z_`".]+\s*=/i', $text) === 1) {
            return true;
        }
        if (preg_match('/\bDELETE\s+FROM\s+(?!the\b|a\b|an\b|your\b|this\b|that\b|my\b)[a-zA-Z_`"][a-zA-Z0-9_`".]*(?:\s*(?:$|;|\bWHERE\b|\bUSING\b|\bRETURNING\b|\bAS\b|\)|"))/i', $text) === 1) {
            return true;
        }

        if (preg_match_all('/\bSELECT\s+(?:DISTINCT\s+)?(?P<cols>.+?)\s+\bFROM\s+(?P<table>[a-zA-Z_`"][a-zA-Z0-9_`".]*)(?P<tail>.*)$/is', $text, $matches, PREG_SET_ORDER) >= 1) {
            foreach ($matches as $m) {
                $cols = trim($m['cols']);
                $table = strtolower(trim($m['table'], '`"'));
                $tail = $m['tail'];

                if (in_array($table, ['the', 'a', 'an', 'your', 'this', 'that', 'our', 'my'], true)) {
                    continue;
                }

                $hasSqlMarkers = strpos($cols, '*') !== false
                    || strpos($cols, ',') !== false
                    || strpos($cols, '.') !== false
                    || strpos($cols, '(') !== false
                    || preg_match('/\bAS\b/i', $cols) === 1
                    || preg_match('/^[a-zA-Z0-9_`"]+$/', $cols) === 1
                    || preg_match('/\b(?:WHERE|JOIN|ORDER\s+BY|GROUP\s+BY|HAVING|LIMIT|OFFSET|RETURNING|FOR\s+UPDATE|UNION)\b/i', $tail) === 1;

                if ($hasSqlMarkers) {
                    return true;
                }
            }
        }

        return false;
    }

    /**
     * @param list<string> $dataDirs
     */
    public static function isInsideDataLayer(string $relPath, array $dataDirs): bool
    {
        $norm = ltrim(str_replace('\\', '/', $relPath), './');
        foreach ($dataDirs as $dir) {
            $clean = trim(str_replace('\\', '/', $dir), '/');
            if ($clean === '') {
                continue;
            }
            if (strpos($clean, '/') === false) {
                if (strpos($norm, '/' . $clean . '/') !== false || strncmp($norm, $clean . '/', strlen($clean) + 1) === 0) {
                    return true;
                }
            } elseif (strncmp($norm, $clean . '/', strlen($clean) + 1) === 0 || $norm === $clean) {
                return true;
            }
        }
        return false;
    }
}
