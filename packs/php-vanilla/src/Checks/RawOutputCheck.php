<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class RawOutputCheck implements Check
{
    public function id(): string
    {
        return 'raw-output';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $templateDirs = $config->stringList('paths.templates', ['ui']);
        $allowlist = $config->stringList('owners.rawOutputAllowlist', ['ui/copy.php']);
        $allowedHelpers = array_map(
            'strtolower',
            $config->rawStringList('templates.allowedEchoHelpers', ['e', 'url', 'asset', 'component', 'slot', 'asset_tags'])
        );

        $files = $scanner->findFiles($templateDirs, ['php'], false);
        $violations = [];

        foreach ($files as $relPath) {
            if (RepoScanner::pathMatchesAnyPrefix($relPath, $allowlist)) {
                continue;
            }
            $tokens = PhpTokenizer::tokenize($scanner->readFile($relPath));
            $count = count($tokens);

            for ($i = 0; $i < $count; $i++) {
                $tok = $tokens[$i];

                if ($tok->id === T_OPEN_TAG_WITH_ECHO) {
                    $isSafe = $this->isSingleSafeEchoCall($tokens, $i, $allowedHelpers);
                    if (!$isSafe) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'unescaped-short-echo',
                            '<?= in template must contain solely a single allowed escape helper call (e, url, asset, component, slot, asset_tags)'
                        );
                    }
                    continue;
                }

                if ($tok->id === T_ECHO || $tok->id === T_PRINT) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $tok->line,
                        'raw-echo-in-template',
                        "Raw '{$tok->text}' is forbidden in templates; use <?= e(...) ?>"
                    );
                    continue;
                }

                $fn = PhpTokenizer::globalFunctionName($tok);
                if ($fn === 'printf' && !PhpTokenizer::isMethodOrDeclarationName($tokens, $i)) {
                    $nextIdx = PhpTokenizer::nextSignificantIndex($tokens, $i);
                    if ($nextIdx !== null && $tokens[$nextIdx]->text === '(') {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'raw-echo-in-template',
                            'printf() is forbidden in templates; use <?= e(...) ?>'
                        );
                    }
                }
            }
        }

        return $violations;
    }

    /**
     * @param list<\PhpToken> $tokens
     * @param list<string> $allowedHelpers
     */
    private function isSingleSafeEchoCall(array $tokens, int $openTagIndex, array $allowedHelpers): bool
    {
        $firstExpr = PhpTokenizer::nextSignificantIndex($tokens, $openTagIndex);
        if ($firstExpr === null) {
            return false;
        }
        $fn = PhpTokenizer::globalFunctionName($tokens[$firstExpr]);
        if ($fn === null || !in_array($fn, $allowedHelpers, true)) {
            return false;
        }
        $afterFn = PhpTokenizer::nextSignificantIndex($tokens, $firstExpr);
        if ($afterFn === null || $tokens[$afterFn]->text !== '(') {
            return false;
        }

        $call = PhpTokenizer::extractCallArguments($tokens, $afterFn);
        if ($call === null) {
            return false;
        }

        $trailingIdx = PhpTokenizer::nextSignificantIndex($tokens, $call['closeIndex']);
        if ($trailingIdx === null || $tokens[$trailingIdx]->id === T_CLOSE_TAG) {
            return true;
        }

        if ($tokens[$trailingIdx]->text === ';') {
            $afterSemi = PhpTokenizer::nextSignificantIndex($tokens, $trailingIdx);
            return $afterSemi === null || $tokens[$afterSemi]->id === T_CLOSE_TAG;
        }

        return false;
    }
}
