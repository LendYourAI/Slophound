<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class StrictTypesCheck implements Check
{
    public function id(): string
    {
        return 'strict-types';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $phpPaths = array_merge(
            $config->stringList('paths.php', ['src', 'bin', 'tests']),
            $config->stringList('paths.templates', ['ui'])
        );
        $files = $scanner->findFiles($phpPaths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            $code = $scanner->readFile($relPath);
            if ($code === '') {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($code);
            if (!$this->hasStrictTypesDeclaration($tokens)) {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    1,
                    'missing-strict-types',
                    'PHP file must begin with declare(strict_types=1);'
                );
            }
        }

        return $violations;
    }

    /**
     * @param list<\PhpToken> $tokens
     */
    private function hasStrictTypesDeclaration(array $tokens): bool
    {
        $count = count($tokens);
        $idx = 0;

        // Allow a single POSIX shebang line before <?php in CLI scripts.
        if (
            $idx < $count
            && $tokens[$idx]->id === T_INLINE_HTML
            && preg_match('/^#![^\r\n]*(?:\r?\n)?$/', $tokens[$idx]->text) === 1
        ) {
            $idx++;
        }

        if ($idx >= $count || $tokens[$idx]->id !== T_OPEN_TAG) {
            return false;
        }
        $idx++;

        while ($idx < $count && PhpTokenizer::isIgnorable($tokens[$idx])) {
            $idx++;
        }

        if ($idx >= $count || $tokens[$idx]->id !== T_DECLARE) {
            return false;
        }
        $idx++;

        $expected = ['(', 'strict_types', '=', '1', ')', ';'];
        foreach ($expected as $part) {
            while ($idx < $count && PhpTokenizer::isIgnorable($tokens[$idx])) {
                $idx++;
            }
            if ($idx >= $count || strtolower($tokens[$idx]->text) !== $part) {
                return false;
            }
            $idx++;
        }

        return true;
    }
}
