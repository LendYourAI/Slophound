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
                    $firstExpr = PhpTokenizer::nextSignificantIndex($tokens, $i);
                    $isSafe = false;
                    if ($firstExpr !== null) {
                        $fn = PhpTokenizer::globalFunctionName($tokens[$firstExpr]);
                        if ($fn !== null && in_array($fn, $allowedHelpers, true)) {
                            $afterFn = PhpTokenizer::nextSignificantIndex($tokens, $firstExpr);
                            if ($afterFn !== null && $tokens[$afterFn]->text === '(') {
                                $isSafe = true;
                            }
                        }
                    }
                    if (!$isSafe) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $tok->line,
                            'unescaped-short-echo',
                            '<?= in template must call an allowed escape helper (e, url, asset, component, slot, asset_tags)'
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
}
