<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class FinalClassCheck implements Check
{
    public function id(): string
    {
        return 'final-class';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $sourceDirs = $config->stringList('paths.source', ['src', 'bin', 'tools']);
        $abstractBases = $config->rawStringList('finalClass.abstractExceptionBases', ['ProblemException']);
        $files = $scanner->findFiles($sourceDirs, ['php'], false);
        $violations = [];

        foreach ($files as $relPath) {
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];
                if ($tok->id !== T_CLASS) {
                    continue;
                }

                $prevIdx = PhpTokenizer::prevSignificantIndex($tokens, $i);
                if ($prevIdx !== null && ($tokens[$prevIdx]->id === T_DOUBLE_COLON || $tokens[$prevIdx]->id === T_NEW)) {
                    continue;
                }

                $scan = $this->scanClassModifiers($tokens, $i);
                if ($scan['isAnonymous'] || $scan['isFinal'] || $scan['isAbstract']) {
                    continue;
                }

                $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                if ($nextIdx === null || $tokens[$nextIdx]->id !== T_STRING) {
                    continue;
                }
                $className = $tokens[$nextIdx]->text;
                if (in_array($className, $abstractBases, true)) {
                    continue;
                }

                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $tok->line,
                    'non-final-class',
                    "Concrete class {$className} must be declared final class or final readonly class"
                );
            }
        }

        return $violations;
    }

    /**
     * @param list<\PhpToken> $tokens
     * @return array{isFinal: bool, isAbstract: bool, isAnonymous: bool}
     */
    private function scanClassModifiers(array $tokens, int $classIndex): array
    {
        $isFinal = false;
        $isAbstract = false;
        $isAnonymous = false;

        $i = PhpTokenizer::prevSignificantIndex($tokens, $classIndex);
        $bracketDepth = 0;

        while ($i !== null) {
            $tok = $tokens[$i];
            if ($tok->text === ']') {
                $bracketDepth++;
                $i = PhpTokenizer::prevSignificantIndex($tokens, $i);
                continue;
            }
            if ($bracketDepth > 0) {
                if ($tok->id === T_ATTRIBUTE || $tok->text === '[') {
                    $bracketDepth--;
                }
                $i = PhpTokenizer::prevSignificantIndex($tokens, $i);
                continue;
            }

            if ($tok->id === T_FINAL) {
                $isFinal = true;
            } elseif ($tok->id === T_ABSTRACT) {
                $isAbstract = true;
            } elseif ($tok->id === T_READONLY) {
                // Modifier compatible with final readonly class.
            } elseif ($tok->id === T_NEW) {
                $isAnonymous = true;
                break;
            } else {
                break;
            }

            $i = PhpTokenizer::prevSignificantIndex($tokens, $i);
        }

        return [
            'isFinal' => $isFinal,
            'isAbstract' => $isAbstract,
            'isAnonymous' => $isAnonymous,
        ];
    }
}
