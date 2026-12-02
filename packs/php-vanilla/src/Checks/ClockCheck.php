<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class ClockCheck implements Check
{
    private const BANNED_CLOCK_FUNCTIONS = [
        'time',
        'date',
        'gmdate',
        'microtime',
        'strtotime',
    ];

    public function id(): string
    {
        return 'clock';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $paths = array_merge(
            $config->stringList('paths.source', ['src', 'bin', 'tools']),
            $config->stringList('paths.templates', ['ui'])
        );
        $clockOwners = $config->stringList('owners.clock', ['src/Kernel/Clock/']);
        $files = $scanner->findFiles($paths, ['php'], true);
        $violations = [];

        foreach ($files as $relPath) {
            if (RepoScanner::pathMatchesAnyPrefix($relPath, $clockOwners)) {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];

                if ($tok->id === T_NEW) {
                    $this->checkNewDateTime($tokens, $i, $relPath, $violations);
                    continue;
                }

                $fn = PhpTokenizer::globalFunctionName($tok);
                if ($fn === null || !in_array($fn, self::BANNED_CLOCK_FUNCTIONS, true)) {
                    continue;
                }
                if (PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                    continue;
                }
                $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($nextIdx !== null && $tokens[$nextIdx]->text === '(') {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'wall-clock-function',
                        "Wall-clock call {$fn}() is forbidden outside Clock owner; inject Clock instead"
                    );
                }
            }
        }

        return $violations;
    }

    /**
     * @param list<\PhpToken> $tokens
     * @param list<Violation> $violations
     */
    private function checkNewDateTime(array $tokens, int $newIndex, string $relPath, array &$violations): void
    {
        $classIdx = PhpTokenizer::nextSignificantIndex($tokens, $newIndex);
        if ($classIdx === null) {
            return;
        }
        $classTok = $tokens[$classIdx];
        $className = ltrim($classTok->text, '\\');
        $lower = strtolower($className);

        if ($lower === 'datetime') {
            $violations[] = new Violation(
                $this->id(),
                $relPath,
                $tokens[$newIndex]->line,
                'banned-datetime',
                'Mutable DateTime is forbidden; use Clock / DateTimeImmutable'
            );
            return;
        }

        if ($lower !== 'datetimeimmutable') {
            return;
        }

        $parenIdx = PhpTokenizer::nextSignificantIndex($tokens, $classIdx);
        if ($parenIdx === null || $tokens[$parenIdx]->text !== '(') {
            $violations[] = new Violation(
                $this->id(),
                $relPath,
                $tokens[$newIndex]->line,
                'wall-clock-datetime-immutable',
                'new DateTimeImmutable() reads wall-clock time; inject Clock instead'
            );
            return;
        }

        $call = PhpTokenizer::extractCallArguments($tokens, $parenIdx);
        if ($call === null) {
            return;
        }
        $args = $call['args'];
        if ($args === []) {
            $violations[] = new Violation(
                $this->id(),
                $relPath,
                $tokens[$newIndex]->line,
                'wall-clock-datetime-immutable',
                'new DateTimeImmutable() with zero args reads wall-clock time; inject Clock instead'
            );
            return;
        }

        $first = $args[0];
        if (count($first) === 1 && $first[0]->id === T_CONSTANT_ENCAPSED_STRING) {
            $val = strtolower(trim(PhpTokenizer::unquoteString($first[0]->text)));
            if ($val === 'now' || $val === '') {
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $tokens[$newIndex]->line,
                    'wall-clock-datetime-immutable',
                    "new DateTimeImmutable('now') reads wall-clock time; inject Clock instead"
                );
            }
        }
    }
}
