<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails\Checks;

use PhpVanilla\Guardrails\Check;
use PhpVanilla\Guardrails\Config;
use PhpVanilla\Guardrails\RepoScanner;
use PhpVanilla\Guardrails\RunContext;
use PhpVanilla\Guardrails\Violation;

final class CssArchitectureCheck implements Check
{
    public function id(): string
    {
        return 'css-architecture';
    }

    public function run(RepoScanner $scanner, Config $config, RunContext $context): array
    {
        $cssDirs = $config->stringList('paths.css', ['public/assets/css']);
        $tokensCssPath = ltrim(str_replace('\\', '/', $config->string('tokensCssPath', 'public/assets/css/tokens.css')), './');
        $allowedBreakpoints = $config->rawStringList('css.allowedBreakpoints', ['30rem', '48rem', '64rem', '80rem']);

        $files = $scanner->findFiles($cssDirs, ['css'], false);
        $violations = [];

        foreach ($files as $relPath) {
            $isTokens = ltrim($relPath, './') === $tokensCssPath;
            $stripped = $this->stripCssComments($scanner->readFile($relPath));
            $this->inspectCssFile($relPath, $stripped, $isTokens, $allowedBreakpoints, $violations);
        }

        return $violations;
    }

    /**
     * @param list<string> $allowedBreakpoints
     * @param list<Violation> $violations
     */
    private function inspectCssFile(
        string $relPath,
        string $css,
        bool $isTokens,
        array $allowedBreakpoints,
        array &$violations
    ): void {
        $len = strlen($css);
        $line = 1;
        /** @var list<array{isLayer: bool, isAt: bool, prelude: string}> $stack */
        $stack = [];
        $buf = '';
        $bufLine = 1;
        $inQuote = null;

        for ($i = 0; $i < $len; $i++) {
            $ch = $css[$i];
            if ($ch === "\n") {
                $line++;
            }

            if ($inQuote !== null) {
                $buf .= $ch;
                if ($ch === '\\' && $i + 1 < $len) {
                    $i++;
                    if ($css[$i] === "\n") {
                        $line++;
                    }
                    $buf .= $css[$i];
                    continue;
                }
                if ($ch === $inQuote) {
                    $inQuote = null;
                }
                continue;
            }

            if ($ch === '"' || $ch === "'") {
                if (trim($buf) === '') {
                    $bufLine = $line;
                }
                $inQuote = $ch;
                $buf .= $ch;
                continue;
            }

            if ($ch === '{') {
                $prelude = trim($buf);
                $preludeLine = $bufLine;
                $buf = '';
                $bufLine = $line;

                $insideLayer = $this->isInsideLayer($stack);
                $isAtRule = strpos($prelude, '@') === 0;
                $isLayerBlock = preg_match('/^@layer\b/i', $prelude) === 1;

                if ($isLayerBlock) {
                    $stack[] = ['isLayer' => true, 'isAt' => true, 'prelude' => $prelude];
                    continue;
                }

                if (!$insideLayer) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $preludeLine,
                        'unlayered-css',
                        'CSS rules must sit inside an @layer block'
                    );
                }

                if ($isAtRule) {
                    if (!$isTokens && preg_match('/^@(?:media|container)\b/i', $prelude) === 1) {
                        $this->checkRawValues($relPath, $prelude, $preludeLine, $allowedBreakpoints, true, $violations);
                    }
                    $stack[] = ['isLayer' => false, 'isAt' => true, 'prelude' => $prelude];
                    continue;
                }

                // Selector prelude: check for #id selectors.
                $selWithoutAttr = (string) preg_replace('/\[[^\]]*\]/', '', $prelude);
                if (preg_match('/(?:^|[\s,>+~(])#[a-zA-Z_-][a-zA-Z0-9_-]*/', $selWithoutAttr) === 1) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $preludeLine,
                        'no-id-selector',
                        'CSS #id selectors are forbidden; use .c-* / .l-* / .u-* classes'
                    );
                }

                $stack[] = ['isLayer' => false, 'isAt' => false, 'prelude' => $prelude];
                continue;
            }

            if ($ch === ';') {
                $stmt = trim($buf);
                $stmtLine = $bufLine;
                $buf = '';
                $bufLine = $line;

                if ($stmt === '') {
                    continue;
                }

                if (preg_match('/!\s*important\b/i', $stmt) === 1) {
                    $violations[] = new Violation(
                        $this->id(),
                        $relPath,
                        $stmtLine,
                        'no-important',
                        '!important is forbidden in CSS'
                    );
                }

                if (!$isTokens && $this->isInsideSelector($stack)) {
                    // Property declaration inside a selector rule (including nested @media/@container/@supports).
                    $colonPos = strpos($stmt, ':');
                    if ($colonPos !== false) {
                        $val = substr($stmt, $colonPos + 1);
                        $this->checkRawValues($relPath, $val, $stmtLine, $allowedBreakpoints, false, $violations);
                    }
                }
                continue;
            }

            if ($ch === '}') {
                $stmt = trim($buf);
                $stmtLine = $bufLine;
                $buf = '';
                $bufLine = $line;

                if ($stmt !== '') {
                    if (preg_match('/!\s*important\b/i', $stmt) === 1) {
                        $violations[] = new Violation(
                            $this->id(),
                            $relPath,
                            $stmtLine,
                            'no-important',
                            '!important is forbidden in CSS'
                        );
                    }
                    if (!$isTokens && $this->isInsideSelector($stack)) {
                        $colonPos = strpos($stmt, ':');
                        if ($colonPos !== false) {
                            $val = substr($stmt, $colonPos + 1);
                            $this->checkRawValues($relPath, $val, $stmtLine, $allowedBreakpoints, false, $violations);
                        }
                    }
                }

                if ($stack !== []) {
                    array_pop($stack);
                }
                continue;
            }

            if (trim($buf) === '' && !ctype_space($ch)) {
                $bufLine = $line;
            }
            $buf .= $ch;
        }
    }

    /**
     * @param list<array{isLayer: bool, isAt: bool, prelude: string}> $stack
     */
    private function isInsideLayer(array $stack): bool
    {
        foreach ($stack as $frame) {
            if ($frame['isLayer']) {
                return true;
            }
        }
        return false;
    }

    /**
     * @param list<array{isLayer: bool, isAt: bool, prelude: string}> $stack
     */
    private function isInsideSelector(array $stack): bool
    {
        foreach ($stack as $frame) {
            if (!$frame['isAt']) {
                return true;
            }
        }
        return false;
    }

    /**
     * @param list<string> $allowedBreakpoints
     * @param list<Violation> $violations
     */
    private function checkRawValues(
        string $relPath,
        string $value,
        int $line,
        array $allowedBreakpoints,
        bool $isBreakpointPrelude,
        array &$violations
    ): void {
        $cleaned = (string) preg_replace('/!\s*important\b/i', '', $value);

        if (
            preg_match('/#[0-9a-fA-F]{3,8}\b/', $cleaned) === 1
            || preg_match('/\b(?:rgb|rgba|hsl|hsla|oklch|oklab|color-mix|light-dark)\s*\(/i', $cleaned) === 1
        ) {
            $violations[] = new Violation(
                $this->id(),
                $relPath,
                $line,
                'raw-design-value',
                'Raw color values are forbidden outside tokens.css; use var(--color-*)'
            );
        }

        // Remove var(--...) calls (supporting one level of fallback parens) so token fallbacks don't trigger.
        $withoutVars = (string) preg_replace('/var\(\s*--[a-zA-Z0-9_-]+\s*(?:,[^()]*)?\)/', '', $cleaned);
        if ($isBreakpointPrelude) {
            foreach ($allowedBreakpoints as $bp) {
                $withoutVars = str_ireplace($bp, '', $withoutVars);
            }
        }

        if (preg_match('/(?<![a-zA-Z0-9_-])-?\d*\.?\d+(?:px|rem|em|ms|s)\b/i', $withoutVars) === 1) {
            $violations[] = new Violation(
                $this->id(),
                $relPath,
                $line,
                'raw-design-value',
                'Raw length/duration literals are forbidden outside tokens.css; use design tokens'
            );
        }
    }

    private function stripCssComments(string $css): string
    {
        $len = strlen($css);
        $out = '';
        $i = 0;

        while ($i < $len) {
            if ($css[$i] === '/' && $i + 1 < $len && $css[$i + 1] === '*') {
                $i += 2;
                while ($i < $len) {
                    if ($css[$i] === "\n") {
                        $out .= "\n";
                    }
                    if ($css[$i] === '*' && $i + 1 < $len && $css[$i + 1] === '/') {
                        $i += 2;
                        break;
                    }
                    $i++;
                }
                continue;
            }
            $out .= $css[$i];
            $i++;
        }

        return $out;
    }
}
