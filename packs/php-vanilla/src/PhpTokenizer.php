<?php
declare(strict_types=1);

namespace PhpVanilla\Guardrails;

use PhpToken;

final class PhpTokenizer
{
    /**
     * Tokenize PHP source without TOKEN_PARSE so PHP 8.2-8.5 constructs parse cleanly on PHP 8.1+.
     *
     * @return list<PhpToken>
     */
    public static function tokenize(string $code): array
    {
        return PhpToken::tokenize($code);
    }

    public static function isIgnorable(PhpToken $token): bool
    {
        return $token->id === T_WHITESPACE
            || $token->id === T_COMMENT
            || $token->id === T_DOC_COMMENT;
    }

    public static function isComment(PhpToken $token): bool
    {
        return $token->id === T_COMMENT || $token->id === T_DOC_COMMENT;
    }

    /**
     * Find previous non-whitespace, non-comment token index.
     *
     * @param list<PhpToken> $tokens
     */
    public static function prevSignificantIndex(array $tokens, int $index): ?int
    {
        for ($i = $index - 1; $i >= 0; $i--) {
            if (!self::isIgnorable($tokens[$i])) {
                return $i;
            }
        }
        return null;
    }

    /**
     * Find next non-whitespace, non-comment token index.
     *
     * @param list<PhpToken> $tokens
     */
    public static function nextSignificantIndex(array $tokens, int $index): ?int
    {
        $count = count($tokens);
        for ($i = $index + 1; $i < $count; $i++) {
            if (!self::isIgnorable($tokens[$i])) {
                return $i;
            }
        }
        return null;
    }

    /**
     * Returns true when a token at $index is preceded by ->, ?->, ::, function, const, class, new, etc.
     *
     * @param list<PhpToken> $tokens
     */
    public static function isMethodOrDeclarationName(array $tokens, int $index): bool
    {
        $prevIdx = self::prevSignificantIndex($tokens, $index);
        if ($prevIdx === null) {
            return false;
        }
        $prev = $tokens[$prevIdx];
        $blockedPrev = [
            T_OBJECT_OPERATOR,
            T_DOUBLE_COLON,
            T_FUNCTION,
            T_CONST,
            T_CLASS,
            T_INTERFACE,
            T_TRAIT,
            T_ENUM,
        ];
        if (defined('T_NULLSAFE_OBJECT_OPERATOR')) {
            $blockedPrev[] = T_NULLSAFE_OBJECT_OPERATOR;
        }
        return in_array($prev->id, $blockedPrev, true);
    }

    /**
     * Extract argument token lists from a "(" token at $openParenIndex.
     *
     * @param list<PhpToken> $tokens
     * @return array{args: list<list<PhpToken>>, closeIndex: int}|null
     */
    public static function extractCallArguments(array $tokens, int $openParenIndex): ?array
    {
        if (!isset($tokens[$openParenIndex]) || $tokens[$openParenIndex]->text !== '(') {
            return null;
        }

        $depth = 0;
        $args = [];
        $current = [];
        $count = count($tokens);

        for ($i = $openParenIndex; $i < $count; $i++) {
            $tok = $tokens[$i];
            $text = $tok->text;

            if ($i === $openParenIndex) {
                $depth = 1;
                continue;
            }

            if ($text === '(' || $text === '[' || $text === '{' || $tok->id === T_CURLY_OPEN || $tok->id === T_DOLLAR_OPEN_CURLY_BRACES) {
                $depth++;
                $current[] = $tok;
                continue;
            }

            if ($text === ')' || $text === ']' || $text === '}') {
                $depth--;
                if ($depth === 0) {
                    if ($current !== []) {
                        $args[] = $current;
                    }
                    return ['args' => $args, 'closeIndex' => $i];
                }
                $current[] = $tok;
                continue;
            }

            if ($text === ',' && $depth === 1) {
                $args[] = $current;
                $current = [];
                continue;
            }

            if (!self::isIgnorable($tok)) {
                $current[] = $tok;
            }
        }

        return null;
    }

    /**
     * Extract string literals (collapsing interpolated expressions to __VAR__) with start line and interpolation flag.
     *
     * @param list<PhpToken> $tokens
     * @return list<array{text: string, line: int, hasInterpolation: bool}>
     */
    public static function extractStringLiterals(array $tokens): array
    {
        $literals = [];
        $count = count($tokens);

        for ($i = 0; $i < $count; $i++) {
            $tok = $tokens[$i];
            if ($tok->id === T_CONSTANT_ENCAPSED_STRING) {
                $literals[] = [
                    'text' => self::unquoteString($tok->text),
                    'line' => $tok->line,
                    'hasInterpolation' => false,
                ];
                continue;
            }

            if ($tok->text === '"' || $tok->id === T_START_HEREDOC) {
                $isHeredoc = $tok->id === T_START_HEREDOC;
                $buf = '';
                $hasInterpolation = false;
                $startLine = $tok->line;
                $interpBraceDepth = 0;

                for ($j = $i + 1; $j < $count; $j++) {
                    $inner = $tokens[$j];
                    if ($interpBraceDepth === 0) {
                        if (!$isHeredoc && $inner->text === '"') {
                            $i = $j;
                            break;
                        }
                        if ($isHeredoc && $inner->id === T_END_HEREDOC) {
                            $i = $j;
                            break;
                        }
                    }

                    if ($inner->id === T_CURLY_OPEN || $inner->id === T_DOLLAR_OPEN_CURLY_BRACES) {
                        $hasInterpolation = true;
                        if ($interpBraceDepth === 0) {
                            $buf .= ' __VAR__ ';
                        }
                        $interpBraceDepth++;
                        continue;
                    }

                    if ($interpBraceDepth > 0) {
                        if ($inner->text === '{') {
                            $interpBraceDepth++;
                        } elseif ($inner->text === '}') {
                            $interpBraceDepth--;
                        }
                        continue;
                    }

                    if ($inner->id === T_VARIABLE) {
                        $hasInterpolation = true;
                        $buf .= ' __VAR__ ';
                        // Skip simple object property / array index access directly attached to $var in string.
                        if ($j + 1 < $count && $tokens[$j + 1]->id === T_OBJECT_OPERATOR) {
                            $j += 2;
                        } elseif ($j + 1 < $count && $tokens[$j + 1]->text === '[') {
                            $bracketDepth = 1;
                            $j++;
                            while ($j + 1 < $count && $bracketDepth > 0) {
                                $j++;
                                if ($tokens[$j]->text === '[') {
                                    $bracketDepth++;
                                } elseif ($tokens[$j]->text === ']') {
                                    $bracketDepth--;
                                }
                            }
                        }
                        continue;
                    }

                    if ($inner->id === T_ENCAPSED_AND_WHITESPACE) {
                        $buf .= $inner->text;
                    }
                }

                $literals[] = [
                    'text' => $buf,
                    'line' => $startLine,
                    'hasInterpolation' => $hasInterpolation,
                ];
            }
        }

        return $literals;
    }

    /**
     * Strip quotes from T_CONSTANT_ENCAPSED_STRING.
     */
    public static function unquoteString(string $literal): string
    {
        $len = strlen($literal);
        if ($len >= 2) {
            $first = $literal[0];
            $last = $literal[$len - 1];
            if (($first === "'" && $last === "'") || ($first === '"' && $last === '"')) {
                return substr($literal, 1, -1);
            }
        }
        return $literal;
    }

    /**
     * Returns lowercase unqualified function name if token is T_STRING or single-backslash \fn T_NAME_FULLY_QUALIFIED.
     */
    public static function globalFunctionName(PhpToken $token): ?string
    {
        if ($token->id === T_STRING) {
            return strtolower($token->text);
        }
        if ($token->id === T_NAME_FULLY_QUALIFIED) {
            $trimmed = ltrim($token->text, '\\');
            if (strpos($trimmed, '\\') === false) {
                return strtolower($trimmed);
            }
        }
        return null;
    }

    /**
     * Extract imported and inline namespace references (excluding comments, strings, and namespace declarations).
     *
     * @param list<PhpToken> $tokens
     * @return list<array{fqn: string, line: int}>
     */
    public static function extractNamespaceReferences(array $tokens): array
    {
        $refs = [];
        $count = count($tokens);

        for ($i = 0; $i < $count; $i++) {
            $tok = $tokens[$i];
            if (self::isIgnorable($tok)) {
                continue;
            }

            // Skip namespace declarations: namespace App\Foo;
            if ($tok->id === T_NAMESPACE) {
                $next = self::nextSignificantIndex($tokens, $i);
                if ($next !== null && $tokens[$next]->text !== '\\') {
                    while ($i < $count && $tokens[$i]->text !== ';' && $tokens[$i]->text !== '{') {
                        $i++;
                    }
                    continue;
                }
            }

            // Parse use statements (single, aliased, and grouped use Prefix\{A, B};).
            if ($tok->id === T_USE) {
                $prev = self::prevSignificantIndex($tokens, $i);
                // Ignore closure "function () use ($x)"
                if ($prev !== null && $tokens[$prev]->text === ')') {
                    continue;
                }
                // Ignore trait use inside a class body? Actually trait use inside class is also a type reference we want to inspect!
                $i = self::parseUseStatement($tokens, $i + 1, $refs);
                continue;
            }

            if ($tok->id === T_NAME_QUALIFIED || $tok->id === T_NAME_FULLY_QUALIFIED) {
                $refs[] = [
                    'fqn' => ltrim($tok->text, '\\'),
                    'line' => $tok->line,
                ];
            }
        }

        return $refs;
    }

    /**
     * @param list<PhpToken> $tokens
     * @param list<array{fqn: string, line: int}> $refs
     */
    private static function parseUseStatement(array $tokens, int $startIndex, array &$refs): int
    {
        $count = count($tokens);
        $i = $startIndex;

        // Skip optional "function" or "const" modifier after use.
        while ($i < $count && self::isIgnorable($tokens[$i])) {
            $i++;
        }
        if ($i < $count && ($tokens[$i]->id === T_FUNCTION || $tokens[$i]->id === T_CONST)) {
            $i++;
        }

        $currentName = '';
        $currentLine = $tokens[$startIndex - 1]->line;
        $groupPrefix = null;

        for (; $i < $count; $i++) {
            $tok = $tokens[$i];
            if (self::isIgnorable($tok)) {
                continue;
            }
            if ($tok->text === ';') {
                if ($currentName !== '') {
                    $full = ($groupPrefix !== null ? $groupPrefix : '') . ltrim($currentName, '\\');
                    $refs[] = ['fqn' => ltrim($full, '\\'), 'line' => $currentLine];
                }
                return $i;
            }
            if ($tok->text === '{') {
                $groupPrefix = rtrim(ltrim($currentName, '\\'), '\\') . '\\';
                $currentName = '';
                continue;
            }
            if ($tok->text === '}') {
                if ($currentName !== '') {
                    $full = ($groupPrefix !== null ? $groupPrefix : '') . ltrim($currentName, '\\');
                    $refs[] = ['fqn' => ltrim($full, '\\'), 'line' => $currentLine];
                    $currentName = '';
                }
                $groupPrefix = null;
                continue;
            }
            if ($tok->text === ',') {
                if ($currentName !== '') {
                    $full = ($groupPrefix !== null ? $groupPrefix : '') . ltrim($currentName, '\\');
                    $refs[] = ['fqn' => ltrim($full, '\\'), 'line' => $currentLine];
                    $currentName = '';
                }
                continue;
            }
            if ($tok->id === T_AS) {
                // Skip alias identifier.
                $next = self::nextSignificantIndex($tokens, $i);
                if ($next !== null) {
                    $i = $next;
                }
                continue;
            }
            if ($tok->id === T_FUNCTION || $tok->id === T_CONST) {
                continue;
            }
            if ($currentName === '') {
                $currentLine = $tok->line;
            }
            $currentName .= $tok->text;
        }

        return $i;
    }
}
