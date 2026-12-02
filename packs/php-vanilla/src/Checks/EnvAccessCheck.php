<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class EnvAccessCheck implements Check
{
    public function id(): string
    {
        return 'env-access';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = array_merge(
            $config->stringList('paths.source', ['src', 'bin', 'tools']),
            $config->stringList('paths.templates', ['ui'])
        );
        $envOwners = $config->stringList('owners.env', ['src/Kernel/Config/Env.php']);
        $files = $scanner->findFiles($paths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            if (RepoScanner::pathMatchesAnyPrefix($relPath, $envOwners)) {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];
                if ($tok->id === T_VARIABLE && $tok->text === '$_ENV') {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'env-access',
                        '$_ENV access is restricted to configured env owner paths'
                    );
                    continue;
                }

                $fn = PhpTokenizer::globalFunctionName($tok);
                if ($fn === 'getenv' || $fn === 'putenv') {
                    if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                        continue;
                    }
                    $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                    if ($nextIdx !== null && $tokens[$nextIdx]->text === '(') {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'env-access',
                            "{$fn}() is restricted to configured env owner paths"
                        );
                    }
                }
            }
        }

        return $violations;
    }
}
