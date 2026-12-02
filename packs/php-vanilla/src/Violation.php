<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

final class Violation
{
    public readonly string $check;
    public readonly string $path;
    public readonly int $line;
    public readonly string $ruleId;
    public readonly string $message;

    public function __construct(
        string $check,
        string $path,
        int $line,
        string $ruleId,
        string $message
    ) {
        $this->check = $check;
        $this->path = str_replace('\\', '/', $path);
        $this->line = $line > 0 ? $line : 1;
        $this->ruleId = $ruleId;
        $this->message = $message;
    }

    public function formatText(): string
    {
        return sprintf('%s %s:%d %s: %s', $this->check, $this->path, $this->line, $this->ruleId, $this->message);
    }

    /**
     * @return array{check: string, path: string, line: int, ruleId: string, message: string}
     */
    public function toArray(): array
    {
        return [
            'check' => $this->check,
            'path' => $this->path,
            'line' => $this->line,
            'ruleId' => $this->ruleId,
            'message' => $this->message,
        ];
    }
}
