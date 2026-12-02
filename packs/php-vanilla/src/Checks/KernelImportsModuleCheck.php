<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class KernelImportsModuleCheck implements Check
{
    public function id(): string
    {
        return 'kernel-imports-module';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $kernelDir = trim($config->string('kernelDir', 'src/Kernel'), '/');
        $modulesPrefix = ltrim($config->string('namespaces.modules', 'App\\Modules\\'), '\\');
        if ($kernelDir === '' || $modulesPrefix === '') {
            return [];
        }

        $files = $scanner->findFiles([$kernelDir], ['php'], false);
        $violations = [];

        foreach ($files as $relPath) {
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $refs = PhpTokenizer::extractNamespaceReferences($tokens);
            foreach ($refs as $ref) {
                if (stripos($ref['fqn'], $modulesPrefix) === 0) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $ref['line'],
                        'kernel-imports-module',
                        "Kernel file must not import or reference module namespace {$ref['fqn']}"
                    );
                }
            }
        }

        return $violations;
    }
}
