<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

interface Check
{
    public function id(): string;

    /**
     * @return list<Violation>
     */
    public function run(RepoScanner $scanner, Config $config, RunContext $context): array;
}
