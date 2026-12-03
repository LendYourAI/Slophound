package phpvanilla

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/packs"
	"regexp"
	"strings"
)

var shebangLineRe = regexp.MustCompile(`^#![^\r\n]*(?:\r?\n)?$`)

// 1. strict-types
func checkStrictTypes(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.PHP, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		code := sc.readFile(relPath)
		if code == "" {
			continue
		}
		tokens := sc.tokenize(relPath)
		if !hasStrictTypesDeclaration(tokens) {
			findings = append(findings, packs.Finding{
				RuleID:   "strict-types",
				Severity: "error",
				Path:     relPath,
				Line:     1,
				Message:  "PHP file must begin with declare(strict_types=1);",
			})
		}
	}
	return findings
}

func hasStrictTypesDeclaration(tokens []Token) bool {
	count := len(tokens)
	idx := 0

	if idx < count && tokens[idx].Kind == TokInlineHTML && shebangLineRe.MatchString(tokens[idx].Text) {
		idx++
	}
	if idx >= count || tokens[idx].Kind != TokOpenTag {
		return false
	}
	idx++

	for idx < count && IsIgnorable(tokens[idx]) {
		idx++
	}
	if idx >= count || tokens[idx].Kind != TokDeclare {
		return false
	}
	idx++

	expected := []string{"(", "strict_types", "=", "1", ")", ";"}
	for _, part := range expected {
		for idx < count && IsIgnorable(tokens[idx]) {
			idx++
		}
		if idx >= count || strings.ToLower(tokens[idx].Text) != part {
			return false
		}
		idx++
	}
	return true
}

// 2. final-class
func checkFinalClass(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	files := sc.findFiles(cfg.Paths.Source, []string{"php"}, false)
	baseSet := make(map[string]bool, len(cfg.FinalClass.AbstractExceptionBases))
	for _, b := range cfg.FinalClass.AbstractExceptionBases {
		baseSet[b] = true
	}

	var findings []packs.Finding
	for _, relPath := range files {
		tokens := sc.tokenize(relPath)
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind != TokClass {
				continue
			}
			prevIdx := PrevSignificantIndex(tokens, i)
			if prevIdx >= 0 && (tokens[prevIdx].Kind == TokDoubleColon ||
				tokens[prevIdx].Kind == TokNew ||
				tokens[prevIdx].Kind == TokObjectOperator ||
				tokens[prevIdx].Kind == TokNullsafeObjectOperator) {
				continue
			}

			isFinal, isAbstract, isAnon := scanClassModifiers(tokens, i)
			if isAnon || isFinal || isAbstract {
				continue
			}

			nextIdx := NextSignificantIndex(tokens, i)
			if nextIdx < 0 || tokens[nextIdx].Kind != TokIdent {
				continue
			}
			className := tokens[nextIdx].Text
			if baseSet[className] {
				continue
			}

			findings = append(findings, packs.Finding{
				RuleID:   "final-class",
				Severity: "error",
				Path:     relPath,
				Line:     tok.Line,
				Message:  fmt.Sprintf("Concrete class %s must be declared final class or final readonly class", className),
			})
		}
	}
	return findings
}

func scanClassModifiers(tokens []Token, classIndex int) (isFinal, isAbstract, isAnonymous bool) {
	i := PrevSignificantIndex(tokens, classIndex)
	bracketDepth := 0

	for i >= 0 {
		tok := tokens[i]
		if tok.Text == "]" {
			bracketDepth++
			i = PrevSignificantIndex(tokens, i)
			continue
		}
		if bracketDepth > 0 {
			if tok.Kind == TokAttribute || tok.Text == "[" {
				bracketDepth--
			}
			i = PrevSignificantIndex(tokens, i)
			continue
		}

		switch tok.Kind {
		case TokFinal:
			isFinal = true
		case TokAbstract:
			isAbstract = true
		case TokReadonly:
			// Modifier compatible with final readonly class.
		case TokNew:
			return isFinal, isAbstract, true
		default:
			return isFinal, isAbstract, isAnonymous
		}

		i = PrevSignificantIndex(tokens, i)
	}
	return isFinal, isAbstract, isAnonymous
}

// 3. banned-functions
var bannedCalls = map[string]bool{
	"eval":       true,
	"exec":       true,
	"shell_exec": true,
	"system":     true,
	"passthru":   true,
	"proc_open":  true,
	"popen":      true,
	"var_dump":   true,
	"dd":         true,
}

func checkBannedFunctions(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.Source, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		tokens := sc.tokenize(relPath)
		inBacktick := false
		isProcessAllowed := pathMatchesAnyPrefix(relPath, cfg.Owners.ProcessAllowlist)

		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind == TokBacktick {
				if !inBacktick {
					findings = append(findings, packs.Finding{
						RuleID:   "banned-functions",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "Backtick shell execution operator is forbidden",
					})
				}
				inBacktick = !inBacktick
				continue
			}

			if inBacktick || IsIgnorable(tok) {
				continue
			}

			if tok.Text == "@" {
				findings = append(findings, packs.Finding{
					RuleID:   "banned-functions",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  "Error suppression operator @ is forbidden",
				})
				continue
			}

			if tok.Kind == TokEval {
				if !IsMethodOrDeclarationName(tokens, i) {
					findings = append(findings, packs.Finding{
						RuleID:   "banned-functions",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "Call to eval() is forbidden",
					})
				}
				continue
			}

			lower := GlobalFunctionName(tok)
			if lower == "" || !bannedCalls[lower] {
				continue
			}
			if IsMethodOrDeclarationName(tokens, i) {
				continue
			}
			nextIdx := NextSignificantIndex(tokens, i)
			if nextIdx < 0 || tokens[nextIdx].Text != "(" {
				continue
			}
			if lower == "proc_open" && isProcessAllowed {
				continue
			}

			findings = append(findings, packs.Finding{
				RuleID:   "banned-functions",
				Severity: "error",
				Path:     relPath,
				Line:     tok.Line,
				Message:  fmt.Sprintf("Call to %s() is forbidden", lower),
			})
		}
	}
	return findings
}

// 4. loose-comparison
func checkLooseComparison(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.Source, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		tokens := sc.tokenize(relPath)
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind == TokIsEqual || tok.Kind == TokIsNotEqual {
				findings = append(findings, packs.Finding{
					RuleID:   "loose-comparison",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  fmt.Sprintf("Loose comparison operator '%s' is forbidden; use === or !==", tok.Text),
				})
				continue
			}
			if tok.Kind == TokEmpty {
				if !IsMethodOrDeclarationName(tokens, i) {
					findings = append(findings, packs.Finding{
						RuleID:   "loose-comparison",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "empty() is forbidden; use explicit strict checks",
					})
				}
				continue
			}

			fn := GlobalFunctionName(tok)
			if fn != "in_array" && fn != "array_search" && fn != "array_keys" {
				continue
			}
			if IsMethodOrDeclarationName(tokens, i) {
				continue
			}
			nextIdx := NextSignificantIndex(tokens, i)
			if nextIdx < 0 || tokens[nextIdx].Text != "(" {
				continue
			}
			args, _, ok := ExtractCallArguments(tokens, nextIdx)
			if !ok {
				continue
			}
			if fn == "array_keys" && len(args) <= 1 {
				continue
			}
			if !hasStrictTrueArg(args) {
				findings = append(findings, packs.Finding{
					RuleID:   "loose-comparison",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  fmt.Sprintf("%s() must pass strict: true (3rd argument true)", fn),
				})
			}
		}
	}
	return findings
}

func hasStrictTrueArg(args [][]Token) bool {
	for idx, argTokens := range args {
		if idx == 2 && len(argTokens) == 1 && argTokens[0].Kind == TokIdent && strings.EqualFold(argTokens[0].Text, "true") {
			return true
		}
		if len(argTokens) >= 3 &&
			argTokens[0].Kind == TokIdent && strings.EqualFold(argTokens[0].Text, "strict") &&
			argTokens[1].Text == ":" &&
			argTokens[2].Kind == TokIdent && strings.EqualFold(argTokens[2].Text, "true") {
			return true
		}
	}
	return false
}

// 5. superglobals
