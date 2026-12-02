<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

use InvalidArgumentException;

final class ExceptionRegistry
{
    /** @var list<array{path: string, start: int, end: int, check: string, ref: string, reason: string}> */
    private array $entries;

    /**
     * @param list<array{path: string, start: int, end: int, check: string, ref: string, reason: string}> $entries
     */
    private function __construct(array $entries)
    {
        $this->entries = $entries;
    }

    public static function load(string $repoDir, ?string $explicitPath): self
    {
        $path = null;
        if ($explicitPath !== null && $explicitPath !== '') {
            if (!is_file($explicitPath)) {
                throw new InvalidArgumentException("Exceptions file not found: {$explicitPath}");
            }
            $path = $explicitPath;
        } else {
            $candidate = rtrim($repoDir, '/\\') . DIRECTORY_SEPARATOR . 'guardrails.exceptions';
            if (is_file($candidate)) {
                $path = $candidate;
            }
        }

        if ($path === null) {
            return new self([]);
        }

        $raw = file_get_contents($path);
        if ($raw === false) {
            throw new InvalidArgumentException("Unable to read guardrails.exceptions: {$path}");
        }

        $lines = preg_split('/\r\n|\n|\r/', $raw);
        if ($lines === false) {
            return new self([]);
        }

        $entries = [];
        foreach ($lines as $idx => $rawLine) {
            $lineNo = $idx + 1;
            $trimmed = trim($rawLine);
            if ($trimmed === '' || str_starts_with($trimmed, '#')) {
                continue;
            }

            if (preg_match('/^([^\s:]+):(\d+)-(\d+)\s+([a-z0-9-]+)\s+(#[A-Za-z0-9_.-]+):\s+(.+)$/', $trimmed, $m) !== 1) {
                throw new InvalidArgumentException(
                    "Invalid guardrails.exceptions line {$lineNo} in {$path}: expected '<path>:<start>-<end> <check> #<ref>: <reason>'"
                );
            }

            $start = (int) $m[2];
            $end = (int) $m[3];
            if ($start < 1 || $end < $start) {
                throw new InvalidArgumentException(
                    "Invalid line range on guardrails.exceptions line {$lineNo} in {$path}: {$start}-{$end}"
                );
            }

            $entries[] = [
                'path' => self::normalizeRelPath($m[1]),
                'start' => $start,
                'end' => $end,
                'check' => $m[4],
                'ref' => $m[5],
                'reason' => trim($m[6]),
            ];
        }

        return new self($entries);
    }

    public function isSuppressed(Violation $violation): bool
    {
        $vPath = self::normalizeRelPath($violation->path);
        foreach ($this->entries as $entry) {
            if (
                $entry['path'] === $vPath
                && $entry['check'] === $violation->check
                && $violation->line >= $entry['start']
                && $violation->line <= $entry['end']
            ) {
                return true;
            }
        }
        return false;
    }

    private static function normalizeRelPath(string $path): string
    {
        $norm = str_replace('\\', '/', $path);
        while (str_starts_with($norm, './')) {
            $norm = substr($norm, 2);
        }
        return ltrim($norm, '/');
    }
}
