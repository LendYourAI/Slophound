<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\PhpTokenizer;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class InlineScriptStyleCheck implements Check
{
    public function id(): string
    {
        return 'inline-script-style';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $htmlDirs = $config->stringList('paths.html', ['ui', 'public']);
        $jsDirs = $config->stringList('paths.js', ['public/assets/js']);

        $htmlFiles = $scanner->findFiles($htmlDirs, ['php', 'html', 'htm'], false);
        $jsFiles = $scanner->findFiles($jsDirs, ['js', 'mjs'], false);
        $violations = [];

        foreach ($htmlFiles as $relPath) {
            $raw = $scanner->readFile($relPath);
            $markup = substr($relPath, -4) === '.php' ? $this->extractHtmlFromPhp($raw) : $raw;
            $this->checkHtmlMarkup($relPath, $markup, $violations);
        }

        foreach ($jsFiles as $relPath) {
            $stripped = JsSinksCheck::stripJsCommentsAndStrings($scanner->readFile($relPath));
            $this->checkJsStyleMutations($relPath, $stripped, $violations);
        }

        return $violations;
    }

    private function extractHtmlFromPhp(string $phpCode): string
    {
        $tokens = PhpTokenizer::tokenize($phpCode);
        $out = '';
        foreach ($tokens as $tok) {
            if ($tok->id === T_INLINE_HTML) {
                $out .= $tok->text;
            } else {
                // Replace PHP blocks with spaces/newlines so HTML attribute scanning stays line-accurate.
                $out .= preg_replace('/[^\n]/', ' ', $tok->text);
            }
        }
        return $out;
    }

    /**
     * @param list<Violation> $violations
     */
    private function checkHtmlMarkup(string $relPath, string $markup, array &$violations): void
    {
        if (preg_match_all('/<script\b([^>]*)>/i', $markup, $matches, PREG_OFFSET_CAPTURE)) {
            foreach ($matches[0] as $idx => $fullMatch) {
                $attrs = $matches[1][$idx][0];
                $offset = $fullMatch[1];
                $line = substr_count(substr($markup, 0, $offset), "\n") + 1;
                if (preg_match('/\bsrc\s*=/i', $attrs) !== 1) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $line,
                        'inline-script',
                        'Inline <script> without src= is forbidden under CSP'
                    );
                }
            }
        }

        if (preg_match_all('/<style\b/i', $markup, $styleMatches, PREG_OFFSET_CAPTURE)) {
            foreach ($styleMatches[0] as $match) {
                $line = substr_count(substr($markup, 0, $match[1]), "\n") + 1;
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'inline-style-tag',
                    '<style> tag is forbidden; place styles in layered CSS files'
                );
            }
        }

        if (preg_match_all('/<[a-zA-Z][a-zA-Z0-9-]*\b([^>]*)>/s', $markup, $tagMatches, PREG_OFFSET_CAPTURE)) {
            foreach ($tagMatches[1] as $attrMatch) {
                $attrs = $attrMatch[0];
                $baseOffset = $attrMatch[1];

                if (preg_match_all('/\bstyle\s*=/i', $attrs, $sMatches, PREG_OFFSET_CAPTURE)) {
                    foreach ($sMatches[0] as $sm) {
                        $line = substr_count(substr($markup, 0, $baseOffset + $sm[1]), "\n") + 1;
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $line,
                            'inline-style-attr',
                            'Inline style= attribute is forbidden under CSP'
                        );
                    }
                }

                if (preg_match_all('/\bon[a-z]+\s*=/i', $attrs, $evMatches, PREG_OFFSET_CAPTURE)) {
                    foreach ($evMatches[0] as $em) {
                        $line = substr_count(substr($markup, 0, $baseOffset + $em[1]), "\n") + 1;
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $line,
                            'inline-event-handler',
                            'Inline HTML event attribute (on*=) is forbidden'
                        );
                    }
                }

                if (preg_match_all('/\b(?:href|src|action)\s*=\s*["\']?\s*javascript:/i', $attrs, $jsUrlMatches, PREG_OFFSET_CAPTURE)) {
                    foreach ($jsUrlMatches[0] as $jm) {
                        $line = substr_count(substr($markup, 0, $baseOffset + $jm[1]), "\n") + 1;
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $line,
                            'javascript-url',
                            'javascript: URL is forbidden'
                        );
                    }
                }
            }
        }
    }

    /**
     * @param list<Violation> $violations
     */
    private function checkJsStyleMutations(string $relPath, string $strippedJs, array &$violations): void
    {
        if (preg_match_all('/\.\s*style\s*(?:\.|\[)/', $strippedJs, $matches, PREG_OFFSET_CAPTURE)) {
            foreach ($matches[0] as $match) {
                $line = substr_count(substr($strippedJs, 0, $match[1]), "\n") + 1;
                $violations[] = new Violation(
                    $this->id(),
                    $relPath,
                    $line,
                    'js-style-mutation',
                    'Direct .style mutation in JS is forbidden; toggle is-* classes or ARIA/hidden attributes'
                );
            }
        }
    }
}
