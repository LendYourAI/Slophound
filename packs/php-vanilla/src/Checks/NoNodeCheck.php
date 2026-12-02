<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class NoNodeCheck implements Check
{
    private const FORBIDDEN_NAMES = [
        'package.json',
        'package-lock.json',
        'pnpm-lock.yaml',
        'yarn.lock',
        'node_modules',
    ];

    public function id(): string
    {
        return 'no-node';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $entries = $scanner->findAllEntriesExcludingGit();
        $violations = [];

        foreach ($entries as $relPath) {
            $parts = explode('/', $relPath);
            $base = end($parts);
            if (!is_string($base)) {
                continue;
            }

            $isNodeModulesChild = in_array('node_modules', $parts, true) && $base !== 'node_modules';
            if ($isNodeModulesChild) {
                continue;
            }

            if (
                in_array($base, self::FORBIDDEN_NAMES, true)
                || preg_match('/^(?:vite|webpack|tailwind)\.config\.(?:js|ts|mjs|cjs)$/i', $base) === 1
            ) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    1,
                    'forbidden-node-artifact',
                    "Node/npm/bundler artifact '{$relPath}' is forbidden in zero-build PHP repositories"
                );
            }
        }

        return $violations;
    }
}
