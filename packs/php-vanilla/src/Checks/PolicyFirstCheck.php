<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class PolicyFirstCheck implements Check
{
    public function id(): string
    {
        return 'policy-first';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $modulesDir = trim($config->string('modulesDir', 'src/Modules'), '/');
        $domainSubdir = trim($config->string('domainSubdir', 'Domain'), '/');
        $contractsSubdir = trim($config->string('contractsSubdir', 'Domain/Contracts'), '/');
        $exemptDirs = $config->stringList('owners.policyExemptionDirs', []);
        $actorClass = $config->string('policy.actorClass', 'Actor');
        $handlerSuffixes = $config->rawStringList('policy.handlerSuffixes', ['Handler', 'UseCase']);
        $serviceSuffixes = $config->rawStringList('policy.serviceSuffixes', ['Service']);
        $mutatingPrefixes = $config->rawStringList('policy.mutatingMethodPrefixes', [
            'create',
            'update',
            'delete',
            'save',
            'store',
            'revoke',
            'grant',
            'assign',
            'release',
            'submit',
            'approve',
            'reject',
            'cancel',
        ]);

        if ($modulesDir === '' || $domainSubdir === '') {
            return [];
        }

        $files = $scanner->findFiles([$modulesDir], ['php'], false);
        $domainNeedle = '/' . $domainSubdir . '/';
        $contractsNeedle = '/' . $contractsSubdir . '/';
        $violations = [];

        foreach ($files as $relPath) {
            if (strpos($relPath, $domainNeedle) === false || strpos($relPath, $contractsNeedle) !== false) {
                continue;
            }
            if (RepoScanner::pathMatchesAnyPrefix($relPath, $exemptDirs)) {
                continue;
            }

            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $this->inspectFile($tokens, $relPath, $actorClass, $handlerSuffixes, $serviceSuffixes, $mutatingPrefixes, $violations);
        }

        return $violations;
    }

    /**
     * @param list<\PhpToken> $tokens
     * @param list<string> $handlerSuffixes
     * @param list<string> $serviceSuffixes
     * @param list<string> $mutatingPrefixes
     * @param list<Violation> $violations
     */
    private function inspectFile(
        array $tokens,
        string $relPath,
        string $actorClass,
        array $handlerSuffixes,
        array $serviceSuffixes,
        array $mutatingPrefixes,
        array &$violations
    ): void {
        $count = count($tokens);
        $currentClass = null;
        $braceDepth = 0;
        $classBraceDepth = null;

        for ($i = 0; $i < $count; $i++) {
            $tok = $tokens[$i];
            if (PhpTokenizer::isIgnorable($tok)) {
                continue;
            }

            if ($tok->text === '{' || $tok->id === T_CURLY_OPEN || $tok->id === T_DOLLAR_OPEN_CURLY_BRACES) {
                $braceDepth++;
                continue;
            }
            if ($tok->text === '}') {
                if ($classBraceDepth !== null && $braceDepth === $classBraceDepth) {
                    $currentClass = null;
                    $classBraceDepth = null;
                }
                $braceDepth--;
                continue;
            }

            if ($tok->id === T_CLASS) {
                $prevIdx = PhpTokenizer::prevSignificantIndex($tokens, $i);
                if ($prevIdx !== null && ($tokens[$prevIdx]->id === T_DOUBLE_COLON || $tokens[$prevIdx]->id === T_NEW)) {
                    continue;
                }
                $nameIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($nameIdx !== null && $tokens[$nameIdx]->id === T_STRING) {
                    $currentClass = $tokens[$nameIdx]->text;
                    $classBraceDepth = $braceDepth + 1;
                }
                continue;
            }

            if ($currentClass === null || $tok->id !== T_FUNCTION) {
                continue;
            }

            // Only inspect direct class methods (class body depth).
            if ($braceDepth !== $classBraceDepth) {
                continue;
            }

            $methodIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
            if ($methodIdx === null || $tokens[$methodIdx]->id !== T_STRING) {
                continue;
            }
            $methodName = $tokens[$methodIdx]->text;
            if (!$this->isPublicMethod($tokens, $i)) {
                continue;
            }

            $isHandlerClass = $this->endsWithAny($currentClass, $handlerSuffixes);
            $isServiceClass = $this->endsWithAny($currentClass, $serviceSuffixes);
            $mustCheck = false;
            if (strcasecmp($methodName, 'handle') === 0) {
                $mustCheck = true;
            } elseif ($isHandlerClass && $methodName !== '__construct') {
                $mustCheck = false;
            } elseif ($isServiceClass && $this->startsWithAny($methodName, $mutatingPrefixes)) {
                $mustCheck = true;
            }

            if (!$mustCheck) {
                continue;
            }

            $parenIdx = PhpTokenizer::nextSignificantIndex($tokens, $methodIdx);
            if ($parenIdx === null || $tokens[$parenIdx]->text !== '(') {
                continue;
            }
            $params = PhpTokenizer::extractCallArguments($tokens, $parenIdx);
            if ($params === null) {
                continue;
            }

            if (!$this->firstParamIsActor($params['args'], $actorClass)) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $tok->line,
                    'missing-actor-param',
                    "{$currentClass}::{$methodName}() must accept {$actorClass} as its first parameter"
                );
                continue;
            }

            $bodyOpenIdx = $this->findMethodBodyOpen($tokens, $params['closeIndex'] + 1);
            if ($bodyOpenIdx === null) {
                continue;
            }

            if (!$this->firstStatementAuthorizes($tokens, $bodyOpenIdx)) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $tok->line,
                    'missing-policy-authorize',
                    "{$currentClass}::{$methodName}() must call \$this->*policy*->authorize*(...) as its first statement"
                );
            }
        }
    }

    /**
     * @param list<\PhpToken> $tokens
     */
    private function isPublicMethod(array $tokens, int $fnIndex): bool
    {
        $i = PhpTokenizer::prevSignificantIndex($tokens, $fnIndex);
        while ($i !== null) {
            $tok = $tokens[$i];
            if ($tok->id === T_PRIVATE || $tok->id === T_PROTECTED) {
                return false;
            }
            if ($tok->id === T_PUBLIC) {
                return true;
            }
            if ($tok->id === T_STATIC || $tok->id === T_FINAL || $tok->id === T_ABSTRACT) {
                $i = PhpTokenizer::prevSignificantIndex($tokens, $i);
                continue;
            }
            break;
        }
        return true;
    }

    /**
     * @param list<list<\PhpToken>> $args
     */
    private function firstParamIsActor(array $args, string $actorClass): bool
    {
        if ($args === []) {
            return false;
        }
        $first = $args[0];
        foreach ($first as $tok) {
            if ($tok->id === T_VARIABLE) {
                break;
            }
            if ($tok->id === T_STRING || $tok->id === T_NAME_QUALIFIED || $tok->id === T_NAME_FULLY_QUALIFIED) {
                $parts = explode('\\', ltrim($tok->text, '\\'));
                $short = end($parts);
                if (is_string($short) && $short === $actorClass) {
                    return true;
                }
            }
        }
        return false;
    }

    /**
     * @param list<\PhpToken> $tokens
     */
    private function findMethodBodyOpen(array $tokens, int $afterParenIdx): ?int
    {
        $count = count($tokens);
        for ($i = $afterParenIdx; $i < $count; $i++) {
            $tok = $tokens[$i];
            if ($tok->text === ';') {
                return null;
            }
            if ($tok->text === '{') {
                return $i;
            }
        }
        return null;
    }

    /**
     * Checks that the first statement inside { ... } matches $this->*policy*->authorize*(...).
     *
     * @param list<\PhpToken> $tokens
     */
    private function firstStatementAuthorizes(array $tokens, int $bodyOpenIdx): bool
    {
        $stmt = [];
        $count = count($tokens);
        for ($i = $bodyOpenIdx + 1; $i < $count; $i++) {
            $tok = $tokens[$i];
            if (PhpTokenizer::isIgnorable($tok)) {
                continue;
            }
            if ($tok->text === ';' || $tok->text === '}') {
                break;
            }
            $stmt[] = $tok;
            if (count($stmt) >= 12) {
                break;
            }
        }

        if (count($stmt) < 6) {
            return false;
        }

        return $stmt[0]->id === T_VARIABLE
            && $stmt[0]->text === '$this'
            && $stmt[1]->id === T_OBJECT_OPERATOR
            && $stmt[2]->id === T_STRING
            && stripos($stmt[2]->text, 'policy') !== false
            && $stmt[3]->id === T_OBJECT_OPERATOR
            && $stmt[4]->id === T_STRING
            && stripos($stmt[4]->text, 'authorize') === 0
            && $stmt[5]->text === '(';
    }

    /**
     * @param list<string> $suffixes
     */
    private function endsWithAny(string $value, array $suffixes): bool
    {
        foreach ($suffixes as $suffix) {
            if ($suffix !== '' && substr($value, -strlen($suffix)) === $suffix) {
                return true;
            }
        }
        return false;
    }

    /**
     * @param list<string> $prefixes
     */
    private function startsWithAny(string $value, array $prefixes): bool
    {
        $lower = strtolower($value);
        foreach ($prefixes as $prefix) {
            if ($prefix !== '' && strpos($lower, strtolower($prefix)) === 0) {
                return true;
            }
        }
        return false;
    }
}
