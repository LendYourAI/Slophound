<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class MigrationSafetyCheck implements Check
{
    public function id(): string
    {
        return 'migration-safety';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $migrationDirs = $config->stringList('paths.migrations', ['database/migrations']);
        $requireTimeouts = $config->bool('migration.requireTimeouts', true);
        $noTxMarker = $config->string('migration.noTransactionMarker', '-- migrate:no-transaction');
        $files = $scanner->findFiles($migrationDirs, ['sql'], false);
        $violations = [];

        foreach ($files as $relPath) {
            $raw = $scanner->readFile($relPath);
            $this->inspectMigration($relPath, $raw, $requireTimeouts, $noTxMarker, $violations);
        }

        return $violations;
    }

    /**
     * @param list<Violation> $violations
     */
    private function inspectMigration(
        string $relPath,
        string $raw,
        bool $requireTimeouts,
        string $noTxMarker,
        array &$violations
    ): void {
        $isNoTx = $this->startsWithMarker($raw, $noTxMarker);
        $cleaned = $this->stripSqlCommentsAndStrings($raw);

        if ($requireTimeouts && !$isNoTx) {
            $hasLockTimeout = preg_match('/\bSET\s+(?:LOCAL\s+)?lock_timeout\s*=/i', $cleaned) === 1;
            $hasStmtTimeout = preg_match('/\bSET\s+(?:LOCAL\s+)?statement_timeout\s*=/i', $cleaned) === 1;
            if (!$hasLockTimeout || !$hasStmtTimeout) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    1,
                    'missing-timeout-header',
                    'Transactional migration must set lock_timeout and statement_timeout'
                );
            }
        }

        $createdTables = [];
        if (preg_match_all('/\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-zA-Z0-9_."]+)/i', $cleaned, $m)) {
            foreach ($m[1] as $tbl) {
                $createdTables[strtolower(str_replace('"', '', $tbl))] = true;
            }
        }

        $statements = $this->splitStatementsWithLines($cleaned);
        foreach ($statements as $stmt) {
            $sql = $stmt['sql'];
            $line = $stmt['line'];
            $trimmed = ltrim($sql);
            if ($trimmed === '') {
                continue;
            }

            if (preg_match('/^(SELECT|INSERT|UPDATE|DELETE)\b/i', $trimmed, $dmlMatch) === 1) {
                $kw = strtoupper($dmlMatch[1]);
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'migration-dml',
                    "Data manipulation statement ({$kw}) is forbidden inside schema migrations"
                );
            }

            if (preg_match('/\bALTER\s+TABLE\b[^;]*\bRENAME\b|\bRENAME\s+(?:COLUMN|TO)\b/i', $trimmed) === 1) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'unsafe-rename',
                    'In-place RENAME in migration breaks zero-downtime deploys; use expand-and-contract'
                );
            }

            if (preg_match('/\bALTER\s+COLUMN\s+\S+\s+(?:SET\s+DATA\s+)?TYPE\b/i', $trimmed) === 1) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'unsafe-alter-column-type',
                    'ALTER COLUMN ... TYPE locks table; use expand-and-contract'
                );
            }

            if (preg_match('/\b(serial|bigserial|smallserial|float|float4|float8|double\s+precision|real|money)\b/i', $trimmed, $typeMatch) === 1) {
                $badType = strtolower((string) preg_replace('/\s+/', ' ', $typeMatch[1]));
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'forbidden-column-type',
                    "Column type '{$badType}' is forbidden; use uuid/bigint identity/integer minor units"
                );
            }

            if (preg_match('/\bCREATE\s+TYPE\b[^;]*\bAS\s+ENUM\b/i', $trimmed) === 1) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'forbidden-enum-type',
                    'CREATE TYPE ... AS ENUM is forbidden; use text with CHECK constraint'
                );
            }

            if (preg_match('/\bCREATE\s+(?:UNIQUE\s+)?INDEX\b(?:\s+(CONCURRENTLY)\b)?[^;]*\bON\s+([a-zA-Z0-9_."]+)/i', $trimmed, $idxMatch) === 1) {
                $concurrent = strtoupper($idxMatch[1]);
                $targetTable = strtolower(str_replace('"', '', $idxMatch[2]));
                if ($concurrent !== 'CONCURRENTLY' && !isset($createdTables[$targetTable])) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $line,
                        'non-concurrent-index',
                        "CREATE INDEX on existing table '{$targetTable}' must use CONCURRENTLY"
                    );
                }
            }

            if (preg_match('/\bVACUUM\s+FULL\b/i', $trimmed) === 1) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'vacuum-full',
                    'VACUUM FULL takes an exclusive lock and is forbidden in migrations'
                );
            }
        }
    }

    private function startsWithMarker(string $raw, string $marker): bool
    {
        $lines = preg_split('/\r\n|\n|\r/', $raw);
        if ($lines === false) {
            return false;
        }
        foreach ($lines as $line) {
            $t = trim($line);
            if ($t === '') {
                continue;
            }
            return stripos($t, $marker) === 0;
        }
        return false;
    }

    /**
     * Strip SQL comments and single-quoted literal contents while preserving newlines for line numbers.
     */
    private function stripSqlCommentsAndStrings(string $sql): string
    {
        $len = strlen($sql);
        $out = '';
        $i = 0;

        while ($i < $len) {
            $ch = $sql[$i];
            $next = $i + 1 < $len ? $sql[$i + 1] : '';

            if ($ch === '-' && $next === '-') {
                while ($i < $len && $sql[$i] !== "\n") {
                    $i++;
                }
                continue;
            }

            if ($ch === '/' && $next === '*') {
                $i += 2;
                while ($i < $len) {
                    if ($sql[$i] === "\n") {
                        $out .= "\n";
                    }
                    if ($sql[$i] === '*' && $i + 1 < $len && $sql[$i + 1] === '/') {
                        $i += 2;
                        break;
                    }
                    $i++;
                }
                continue;
            }

            if ($ch === "'") {
                $out .= "''";
                $i++;
                while ($i < $len) {
                    if ($sql[$i] === "\n") {
                        $out .= "\n";
                    }
                    if ($sql[$i] === "'") {
                        if ($i + 1 < $len && $sql[$i + 1] === "'") {
                            $i += 2;
                            continue;
                        }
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

    /**
     * @return list<array{sql: string, line: int}>
     */
    private function splitStatementsWithLines(string $cleaned): array
    {
        $parts = explode(';', $cleaned);
        $out = [];
        $currentLine = 1;

        foreach ($parts as $part) {
            $leadingTrimmed = ltrim($part);
            $leadingWs = substr($part, 0, strlen($part) - strlen($leadingTrimmed));
            $stmtStartLine = $currentLine + substr_count($leadingWs, "\n");
            if (trim($part) !== '') {
                $out[] = ['sql' => $part, 'line' => $stmtStartLine];
            }
            $currentLine += substr_count($part, "\n");
        }

        return $out;
    }
}
