<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

final class RunContext
{
    public readonly ?string $baseRef;
    public readonly ?string $headRef;
    public readonly ?string $rangeSpec;
    public readonly bool $staged;

    public function __construct(
        ?string $baseRef = null,
        ?string $headRef = null,
        ?string $rangeSpec = null,
        bool $staged = false
    ) {
        $this->baseRef = $baseRef !== '' ? $baseRef : null;
        $this->headRef = $headRef !== '' ? $headRef : null;
        $this->rangeSpec = $rangeSpec !== '' ? $rangeSpec : null;
        $this->staged = $staged;
    }
}
