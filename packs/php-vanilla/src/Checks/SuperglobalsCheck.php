<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class SuperglobalsCheck implements Check
{
    private const HTTP_SUPERGLOBALS = [
        '$_GET',
        '$_POST',
        '$_COOKIE',
        '$_SERVER',
        '$_FILES',
        '$_REQUEST',
        '$GLOBALS',
    ];

    public function id(): string
    {
        return 'superglobals';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = array_merge(
            $config->stringList('paths.source', ['src', 'bin', 'tools']),
            $config->stringList('paths.templates', ['ui'])
        );
        $httpOwners = $config->stringList('owners.httpRequest', ['src/Kernel/Http/']);
        $files = $scanner->findFiles($paths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            $isHttpOwner = RepoScanner::pathMatchesAnyPrefix($relPath, $httpOwners);
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];
                if ($tok->id === T_VARIABLE) {
                    if ($tok->text === '$_SESSION') {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'banned-session',
                            '$_SESSION is forbidden; use server-side SessionStore'
                        );
                    } elseif (!$isHttpOwner && in_array($tok->text, self::HTTP_SUPERGLOBALS, true)) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'superglobal-outside-http',
                            "Superglobal {$tok->text} is restricted to HTTP request owners"
                        );
                    }
                    continue;
                }

                $fn = PhpTokenizer::globalFunctionName($tok);
                if ($fn !== null && strpos($fn, 'session_') === 0) {
                    if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                        continue;
                    }
                    $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                    if ($nextIdx !== null && $tokens[$nextIdx]->text === '(') {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'banned-session',
                            "Call to {$fn}() is forbidden; PHP native sessions are disabled"
                        );
                    }
                }
            }
        }

        return $violations;
    }
}
