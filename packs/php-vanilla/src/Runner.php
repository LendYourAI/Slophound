<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

use InvalidArgumentException;
use PhpVanilla\Guardrails\Checks\BannedFunctionsCheck;
use PhpVanilla\Guardrails\Checks\ClockCheck;
use PhpVanilla\Guardrails\Checks\CrossModuleCheck;
use PhpVanilla\Guardrails\Checks\CssArchitectureCheck;
use PhpVanilla\Guardrails\Checks\DomainIoCheck;
use PhpVanilla\Guardrails\Checks\EnvAccessCheck;
use PhpVanilla\Guardrails\Checks\FinalClassCheck;
use PhpVanilla\Guardrails\Checks\InlineScriptStyleCheck;
use PhpVanilla\Guardrails\Checks\JsSinksCheck;
use PhpVanilla\Guardrails\Checks\KernelImportsModuleCheck;
use PhpVanilla\Guardrails\Checks\LooseComparisonCheck;
use PhpVanilla\Guardrails\Checks\MigrationImmutableCheck;
use PhpVanilla\Guardrails\Checks\MigrationSafetyCheck;
use PhpVanilla\Guardrails\Checks\NoNodeCheck;
use PhpVanilla\Guardrails\Checks\PolicyFirstCheck;
use PhpVanilla\Guardrails\Checks\RawOutputCheck;
use PhpVanilla\Guardrails\Checks\SelectStarOffsetCheck;
use PhpVanilla\Guardrails\Checks\SqlInterpolationCheck;
use PhpVanilla\Guardrails\Checks\SqlOutsideDataCheck;
use PhpVanilla\Guardrails\Checks\StrictTypesCheck;
use PhpVanilla\Guardrails\Checks\SuperglobalsCheck;

final class Runner
{
    /** @var list<Check> */
    private array $checks;

    public function __construct()
    {
        $this->checks = [
            new StrictTypesCheck(),
            new FinalClassCheck(),
            new BannedFunctionsCheck(),
            new LooseComparisonCheck(),
            new SuperglobalsCheck(),
            new EnvAccessCheck(),
            new ClockCheck(),
            new KernelImportsModuleCheck(),
            new CrossModuleCheck(),
            new DomainIoCheck(),
            new PolicyFirstCheck(),
            new SqlOutsideDataCheck(),
            new SqlInterpolationCheck(),
            new SelectStarOffsetCheck(),
            new MigrationImmutableCheck(),
            new MigrationSafetyCheck(),
            new RawOutputCheck(),
            new InlineScriptStyleCheck(),
            new JsSinksCheck(),
            new NoNodeCheck(),
            new CssArchitectureCheck(),
        ];
    }

    /**
     * @param list<string> $selectedChecks
     * @return array{violations: list<Violation>, suppressedCount: int, checksRun: list<string>}
     */
    public function run(
        RepoScanner $scanner,
        Config $config,
        ExceptionRegistry $exceptions,
        RunContext $context,
        array $selectedChecks = []
    ): array {
        $known = [];
        foreach ($this->checks as $check) {
            $known[$check->id()] = $check;
        }

        foreach ($selectedChecks as $name) {
            if (!isset($known[$name])) {
                throw new InvalidArgumentException("Unknown check: {$name}");
            }
        }

        $activeChecks = $this->checks;
        if ($selectedChecks !== []) {
            $activeChecks = [];
            foreach ($this->checks as $check) {
                if (in_array($check->id(), $selectedChecks, true)) {
                    $activeChecks[] = $check;
                }
            }
        }

        $violations = [];
        $suppressedCount = 0;
        $checksRun = [];

        foreach ($activeChecks as $check) {
            $checksRun[] = $check->id();
            $found = $check->run($scanner, $config, $context);
            foreach ($found as $violation) {
                if ($exceptions->isSuppressed($violation)) {
                    $suppressedCount++;
                    continue;
                }
                $violations[] = $violation;
            }
        }

        usort(
            $violations,
            static function (Violation $a, Violation $b): int {
                return [$a->path, $a->line, $a->check, $a->ruleId] <=> [$b->path, $b->line, $b->check, $b->ruleId];
            }
        );

        return [
            'violations' => $violations,
            'suppressedCount' => $suppressedCount,
            'checksRun' => $checksRun,
        ];
    }
}
