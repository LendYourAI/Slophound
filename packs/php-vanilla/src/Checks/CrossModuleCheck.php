<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class CrossModuleCheck implements Check
{
    public function id(): string
    {
        return 'cross-module';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $modulesDir = trim($config->string('modulesDir', 'src/Modules'), '/');
        $modulesPrefix = ltrim($config->string('namespaces.modules', 'App\\Modules\\'), '\\');
        $contractsSubdir = str_replace('/', '\\', trim($config->string('contractsSubdir', 'Domain/Contracts'), '/\\'));
        $dependsOn = $config->dependsOnMap();

        if ($modulesDir === '' || $modulesPrefix === '') {
            return [];
        }

        $files = $scanner->findFiles([$modulesDir], ['php'], false);
        $violations = [];
        $dirPrefix = $modulesDir . '/';

        foreach ($files as $relPath) {
            if (strncmp($relPath, $dirPrefix, strlen($dirPrefix)) !== 0) {
                continue;
            }
            $remainder = substr($relPath, strlen($dirPrefix));
            $slashPos = strpos($remainder, '/');
            if ($slashPos === false) {
                continue;
            }
            $currentModule = substr($remainder, 0, $slashPos);

            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $refs = PhpTokenizer::extractNamespaceReferences($tokens);

            foreach ($refs as $ref) {
                $fqn = $ref['fqn'];
                if (stripos($fqn, $modulesPrefix) !== 0) {
                    continue;
                }
                $afterPrefix = substr($fqn, strlen($modulesPrefix));
                $parts = explode('\\', $afterPrefix);
                $targetModule = $parts[0] ?? '';
                if ($targetModule === '' || strcasecmp($targetModule, $currentModule) === 0) {
                    continue;
                }

                $allowedPrefix = $modulesPrefix . $targetModule . '\\' . $contractsSubdir . '\\';
                if (stripos($fqn, $allowedPrefix) !== 0) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $ref['line'],
                        'forbidden-cross-module-layer',
                        "Module {$currentModule} may only import {$targetModule} via {$contractsSubdir} (found {$fqn})"
                    );
                    continue;
                }

                $allowedDeps = $dependsOn[$currentModule] ?? [];
                $isDeclared = false;
                foreach ($allowedDeps as $dep) {
                    if (strcasecmp($dep, $targetModule) === 0) {
                        $isDeclared = true;
                        break;
                    }
                }
                if (!$isDeclared) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $ref['line'],
                        'undeclared-module-dependency',
                        "Module {$currentModule} depends on {$targetModule} without an entry in dependsOn"
                    );
                }
            }
        }

        return $violations;
    }
}
