package phpvanilla

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/packs"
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
var httpSuperglobals = map[string]bool{
	"$_GET":     true,
	"$_POST":    true,
	"$_COOKIE":  true,
	"$_SERVER":  true,
	"$_FILES":   true,
	"$_REQUEST": true,
	"$GLOBALS":  true,
}

func checkSuperglobals(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.Source, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		isHTTPOwner := pathMatchesAnyPrefix(relPath, cfg.Owners.HTTPRequest)
		tokens := sc.tokenize(relPath)

		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind == TokVariable {
				if tok.Text == "$_SESSION" {
					findings = append(findings, packs.Finding{
						RuleID:   "superglobals",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  "$_SESSION is forbidden; use server-side SessionStore",
					})
				} else if !isHTTPOwner && httpSuperglobals[tok.Text] {
					findings = append(findings, packs.Finding{
						RuleID:   "superglobals",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  fmt.Sprintf("Superglobal %s is restricted to HTTP request owners", tok.Text),
					})
				}
				continue
			}

			fn := GlobalFunctionName(tok)
			if strings.HasPrefix(fn, "session_") && !IsMethodOrDeclarationName(tokens, i) {
				nextIdx := NextSignificantIndex(tokens, i)
				if nextIdx >= 0 && tokens[nextIdx].Text == "(" {
					findings = append(findings, packs.Finding{
						RuleID:   "superglobals",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  fmt.Sprintf("Call to %s() is forbidden; PHP native sessions are disabled", fn),
					})
				}
			}
		}
	}
	return findings
}

// 6. env-access
func checkEnvAccess(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.Source, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		if pathMatchesAnyPrefix(relPath, cfg.Owners.Env) {
			continue
		}
		tokens := sc.tokenize(relPath)
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind == TokVariable && tok.Text == "$_ENV" {
				findings = append(findings, packs.Finding{
					RuleID:   "env-access",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  "$_ENV access is restricted to configured env owner paths",
				})
				continue
			}
			fn := GlobalFunctionName(tok)
			if (fn == "getenv" || fn == "putenv") && !IsMethodOrDeclarationName(tokens, i) {
				nextIdx := NextSignificantIndex(tokens, i)
				if nextIdx >= 0 && tokens[nextIdx].Text == "(" {
					findings = append(findings, packs.Finding{
						RuleID:   "env-access",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  fmt.Sprintf("%s() is restricted to configured env owner paths", fn),
					})
				}
			}
		}
	}
	return findings
}

// 7. clock
var bannedClockFuncs = map[string]bool{
	"time":      true,
	"date":      true,
	"gmdate":    true,
	"microtime": true,
	"strtotime": true,
}

func checkClock(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	paths := mergePathLists(cfg.Paths.Source, cfg.Paths.Templates)
	files := sc.findFiles(paths, []string{"php"}, true)
	var findings []packs.Finding

	for _, relPath := range files {
		if pathMatchesAnyPrefix(relPath, cfg.Owners.Clock) {
			continue
		}
		tokens := sc.tokenize(relPath)
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if tok.Kind == TokNew {
				checkNewDateTime(tokens, i, relPath, &findings)
				continue
			}

			fn := GlobalFunctionName(tok)
			if fn == "" || !bannedClockFuncs[fn] || IsMethodOrDeclarationName(tokens, i) {
				continue
			}
			nextIdx := NextSignificantIndex(tokens, i)
			if nextIdx >= 0 && tokens[nextIdx].Text == "(" {
				findings = append(findings, packs.Finding{
					RuleID:   "clock",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  fmt.Sprintf("Wall-clock call %s() is forbidden outside Clock owner; inject Clock instead", fn),
				})
			}
		}
	}
	return findings
}

func checkNewDateTime(tokens []Token, newIndex int, relPath string, findings *[]packs.Finding) {
	classIdx := NextSignificantIndex(tokens, newIndex)
	if classIdx < 0 {
		return
	}
	className := strings.TrimLeft(tokens[classIdx].Text, "\\")
	lower := strings.ToLower(className)

	if lower == "datetime" {
		*findings = append(*findings, packs.Finding{
			RuleID:   "clock",
			Severity: "error",
			Path:     relPath,
			Line:     tokens[newIndex].Line,
			Message:  "Mutable DateTime is forbidden; use Clock / DateTimeImmutable",
		})
		return
	}
	if lower != "datetimeimmutable" {
		return
	}

	parenIdx := NextSignificantIndex(tokens, classIdx)
	if parenIdx < 0 || tokens[parenIdx].Text != "(" {
		*findings = append(*findings, packs.Finding{
			RuleID:   "clock",
			Severity: "error",
			Path:     relPath,
			Line:     tokens[newIndex].Line,
			Message:  "new DateTimeImmutable() reads wall-clock time; inject Clock instead",
		})
		return
	}

	args, _, ok := ExtractCallArguments(tokens, parenIdx)
	if !ok {
		return
	}
	if len(args) == 0 {
		*findings = append(*findings, packs.Finding{
			RuleID:   "clock",
			Severity: "error",
			Path:     relPath,
			Line:     tokens[newIndex].Line,
			Message:  "new DateTimeImmutable() with zero args reads wall-clock time; inject Clock instead",
		})
		return
	}

	first := args[0]
	if len(first) == 1 && first[0].Kind == TokConstantString {
		val := strings.ToLower(strings.TrimSpace(UnquoteString(first[0].Text)))
		if val == "now" || val == "" {
			*findings = append(*findings, packs.Finding{
				RuleID:   "clock",
				Severity: "error",
				Path:     relPath,
				Line:     tokens[newIndex].Line,
				Message:  "new DateTimeImmutable('now') reads wall-clock time; inject Clock instead",
			})
		}
	}
}

// 8. kernel-imports-module
func checkKernelImportsModule(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	kernelDir := strings.Trim(cfg.KernelDir, "/")
	modulesPrefix := strings.TrimLeft(cfg.Namespaces.Modules, "\\")
	if kernelDir == "" || modulesPrefix == "" {
		return nil
	}

	files := sc.findFiles([]string{kernelDir}, []string{"php"}, false)
	var findings []packs.Finding
	modulesPrefixLower := strings.ToLower(modulesPrefix)

	for _, relPath := range files {
		refs := ExtractNamespaceReferences(sc.tokenize(relPath))
		for _, ref := range refs {
			if strings.HasPrefix(strings.ToLower(ref.FQN), modulesPrefixLower) {
				findings = append(findings, packs.Finding{
					RuleID:   "kernel-imports-module",
					Severity: "error",
					Path:     relPath,
					Line:     ref.Line,
					Message:  fmt.Sprintf("Kernel file must not import or reference module namespace %s", ref.FQN),
				})
			}
		}
	}
	return findings
}

// 9. cross-module
func checkCrossModule(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	modulesDir := strings.Trim(cfg.ModulesDir, "/")
	modulesPrefix := strings.TrimLeft(cfg.Namespaces.Modules, "\\")
	contractsSubdir := strings.Trim(strings.ReplaceAll(cfg.ContractsSubdir, "/", "\\"), "\\")
	if modulesDir == "" || modulesPrefix == "" {
		return nil
	}

	files := sc.findFiles([]string{modulesDir}, []string{"php"}, false)
	var findings []packs.Finding
	dirPrefix := modulesDir + "/"
	modulesPrefixLower := strings.ToLower(modulesPrefix)

	for _, relPath := range files {
		if !strings.HasPrefix(relPath, dirPrefix) {
			continue
		}
		rem := relPath[len(dirPrefix):]
		slashPos := strings.IndexByte(rem, '/')
		if slashPos < 0 {
			continue
		}
		currentModule := rem[:slashPos]

		refs := ExtractNamespaceReferences(sc.tokenize(relPath))
		for _, ref := range refs {
			if !strings.HasPrefix(strings.ToLower(ref.FQN), modulesPrefixLower) {
				continue
			}
			afterPrefix := ref.FQN[len(modulesPrefix):]
			parts := strings.SplitN(afterPrefix, "\\", 2)
			targetModule := parts[0]
			if targetModule == "" || strings.EqualFold(targetModule, currentModule) {
				continue
			}

			allowedPrefix := strings.ToLower(modulesPrefix + targetModule + "\\" + contractsSubdir + "\\")
			if !strings.HasPrefix(strings.ToLower(ref.FQN), allowedPrefix) {
				findings = append(findings, packs.Finding{
					RuleID:   "cross-module",
					Severity: "error",
					Path:     relPath,
					Line:     ref.Line,
					Message:  fmt.Sprintf("Module %s may only import %s via %s (found %s)", currentModule, targetModule, contractsSubdir, ref.FQN),
				})
				continue
			}

			allowedDeps := lookupModuleDeps(cfg.DependsOn, currentModule)
			isDeclared := false
			for _, dep := range allowedDeps {
				if strings.EqualFold(dep, targetModule) {
					isDeclared = true
					break
				}
			}
			if !isDeclared {
				findings = append(findings, packs.Finding{
					RuleID:   "cross-module",
					Severity: "error",
					Path:     relPath,
					Line:     ref.Line,
					Message:  fmt.Sprintf("Module %s depends on %s without an entry in dependsOn", currentModule, targetModule),
				})
			}
		}
	}
	return findings
}

func lookupModuleDeps(dependsOn map[string][]string, mod string) []string {
	if deps, ok := dependsOn[mod]; ok {
		return deps
	}
	for k, deps := range dependsOn {
		if strings.EqualFold(k, mod) {
			return deps
		}
	}
	return nil
}

// 10. domain-io
var bannedIOFunctions = map[string]bool{
	"file_get_contents":  true,
	"file_put_contents":  true,
	"fopen":              true,
	"fwrite":             true,
	"fread":              true,
	"unlink":             true,
	"rename":             true,
	"mkdir":              true,
	"rmdir":              true,
	"scandir":            true,
	"glob":               true,
	"copy":               true,
	"move_uploaded_file": true,
	"proc_open":          true,
	"exec":               true,
	"shell_exec":         true,
	"system":             true,
	"passthru":           true,
	"popen":              true,
}

var domainSuperglobals = map[string]bool{
	"$_GET":     true,
	"$_POST":    true,
	"$_COOKIE":  true,
	"$_SERVER":  true,
	"$_FILES":   true,
	"$_REQUEST": true,
	"$_SESSION": true,
}

func checkDomainIO(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	modulesDir := strings.Trim(cfg.ModulesDir, "/")
	domainSubdir := strings.Trim(cfg.DomainSubdir, "/")
	if modulesDir == "" || domainSubdir == "" {
		return nil
	}

	files := sc.findFiles([]string{modulesDir}, []string{"php"}, false)
	domainNeedle := "/" + domainSubdir + "/"
	var findings []packs.Finding

	for _, relPath := range files {
		if !strings.Contains(relPath, domainNeedle) {
			continue
		}
		tokens := sc.tokenize(relPath)
		for i := 0; i < len(tokens); i++ {
			tok := tokens[i]
			if IsIgnorable(tok) {
				continue
			}
			if tok.Kind == TokVariable && domainSuperglobals[tok.Text] {
				findings = append(findings, packs.Finding{
					RuleID:   "domain-io",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  fmt.Sprintf("Domain layer must not access %s", tok.Text),
				})
				continue
			}

			fqnTrimmed := strings.TrimLeft(tok.Text, "\\")
			if (tok.Kind == TokIdent || tok.Kind == TokNameQualified || tok.Kind == TokNameFullyQualified) &&
				(strings.EqualFold(fqnTrimmed, "PDO") || strings.EqualFold(fqnTrimmed, `Pdo\Pgsql`)) {
				if !IsMethodOrDeclarationName(tokens, i) {
					findings = append(findings, packs.Finding{
						RuleID:   "domain-io",
						Severity: "error",
						Path:     relPath,
						Line:     tok.Line,
						Message:  fmt.Sprintf("Domain layer must not reference %s", fqnTrimmed),
					})
					continue
				}
			}

			fn := GlobalFunctionName(tok)
			if fn == "" || IsMethodOrDeclarationName(tokens, i) {
				continue
			}
			nextIdx := NextSignificantIndex(tokens, i)
			if nextIdx < 0 || tokens[nextIdx].Text != "(" {
				continue
			}
			if strings.HasPrefix(fn, "curl_") || bannedIOFunctions[fn] {
				findings = append(findings, packs.Finding{
					RuleID:   "domain-io",
					Severity: "error",
					Path:     relPath,
					Line:     tok.Line,
					Message:  fmt.Sprintf("Domain layer must perform zero I/O (forbidden call %s())", fn),
				})
			}
		}
	}
	return findings
}

// 11. policy-first
func checkPolicyFirst(sc *repoScanner, cfg Config, _ RunOptions) []packs.Finding {
	modulesDir := strings.Trim(cfg.ModulesDir, "/")
	domainSubdir := strings.Trim(cfg.DomainSubdir, "/")
	contractsSubdir := strings.Trim(cfg.ContractsSubdir, "/")
	if modulesDir == "" || domainSubdir == "" {
		return nil
	}

	files := sc.findFiles([]string{modulesDir}, []string{"php"}, false)
	domainNeedle := "/" + domainSubdir + "/"
	contractsNeedle := "/" + contractsSubdir + "/"
	var findings []packs.Finding

	for _, relPath := range files {
		if !strings.Contains(relPath, domainNeedle) || strings.Contains(relPath, contractsNeedle) {
			continue
		}
		if pathMatchesAnyPrefix(relPath, cfg.Owners.PolicyExemptionDirs) {
			continue
		}
		inspectPolicyFile(sc.tokenize(relPath), relPath, cfg.Policy, &findings)
	}
	return findings
}

func inspectPolicyFile(tokens []Token, relPath string, policy PolicyConfig, findings *[]packs.Finding) {
	currentClass := ""
	braceDepth := 0
	classBraceDepth := -1

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if IsIgnorable(tok) {
			continue
		}

		if tok.Text == "{" || tok.Kind == TokCurlyOpen || tok.Kind == TokDollarOpenCurly {
			braceDepth++
			continue
		}
		if tok.Text == "}" {
			if classBraceDepth >= 0 && braceDepth == classBraceDepth {
				currentClass = ""
				classBraceDepth = -1
			}
			if braceDepth > 0 {
				braceDepth--
			}
			continue
		}

		if tok.Kind == TokClass {
			prevIdx := PrevSignificantIndex(tokens, i)
			if prevIdx >= 0 && (tokens[prevIdx].Kind == TokDoubleColon || tokens[prevIdx].Kind == TokNew) {
				continue
			}
			nameIdx := NextSignificantIndex(tokens, i)
			if nameIdx >= 0 && tokens[nameIdx].Kind == TokIdent {
				currentClass = tokens[nameIdx].Text
				classBraceDepth = braceDepth + 1
			}
			continue
		}

		if currentClass == "" || tok.Kind != TokFunction || braceDepth != classBraceDepth {
			continue
		}

		methodIdx := NextSignificantIndex(tokens, i)
		if methodIdx < 0 || tokens[methodIdx].Kind != TokIdent {
			continue
		}
		methodName := tokens[methodIdx].Text
		if !isPublicMethod(tokens, i) {
			continue
		}

		isServiceClass := endsWithAny(currentClass, policy.ServiceSuffixes)
		mustCheck := strings.EqualFold(methodName, "handle") ||
			(isServiceClass && startsWithAnyFold(methodName, policy.MutatingMethodPrefixes))
		if !mustCheck {
			continue
		}

		parenIdx := NextSignificantIndex(tokens, methodIdx)
		if parenIdx < 0 || tokens[parenIdx].Text != "(" {
			continue
		}
		args, closeIdx, ok := ExtractCallArguments(tokens, parenIdx)
		if !ok {
			continue
		}

		if !firstParamIsActor(args, policy.ActorClass) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "policy-first",
				Severity: "error",
				Path:     relPath,
				Line:     tok.Line,
				Message:  fmt.Sprintf("%s::%s() must accept %s as its first parameter", currentClass, methodName, policy.ActorClass),
			})
			continue
		}

		bodyOpenIdx := findMethodBodyOpen(tokens, closeIdx+1)
		if bodyOpenIdx < 0 {
			continue
		}

		if !firstStatementAuthorizes(tokens, bodyOpenIdx) {
			*findings = append(*findings, packs.Finding{
				RuleID:   "policy-first",
				Severity: "error",
				Path:     relPath,
				Line:     tok.Line,
				Message:  fmt.Sprintf("%s::%s() must call $this->*policy*->authorize*(...) as its first statement", currentClass, methodName),
			})
		}
	}
}

func isPublicMethod(tokens []Token, fnIndex int) bool {
	i := PrevSignificantIndex(tokens, fnIndex)
	for i >= 0 {
		switch tokens[i].Kind {
		case TokPrivate, TokProtected:
			return false
		case TokPublic:
			return true
		case TokStatic, TokFinal, TokAbstract:
			i = PrevSignificantIndex(tokens, i)
			continue
		default:
			return true
		}
	}
	return true
}

func firstParamIsActor(args [][]Token, actorClass string) bool {
	if len(args) == 0 {
		return false
	}
	for _, tok := range args[0] {
		if tok.Kind == TokVariable {
			break
		}
		if tok.Kind == TokIdent || tok.Kind == TokNameQualified || tok.Kind == TokNameFullyQualified {
			trimmed := strings.TrimLeft(tok.Text, "\\")
			parts := strings.Split(trimmed, "\\")
			if parts[len(parts)-1] == actorClass {
				return true
			}
		}
	}
	return false
}

func findMethodBodyOpen(tokens []Token, afterParenIdx int) int {
	for i := afterParenIdx; i < len(tokens); i++ {
		if tokens[i].Text == ";" {
			return -1
		}
		if tokens[i].Text == "{" {
			return i
		}
	}
	return -1
}

func firstStatementAuthorizes(tokens []Token, bodyOpenIdx int) bool {
	var stmt []Token
	for i := bodyOpenIdx + 1; i < len(tokens); i++ {
		tok := tokens[i]
		if IsIgnorable(tok) {
			continue
		}
		if tok.Text == ";" || tok.Text == "}" {
			break
		}
		stmt = append(stmt, tok)
		if len(stmt) >= 12 {
			break
		}
	}
	if len(stmt) < 6 {
		return false
	}
	return stmt[0].Kind == TokVariable &&
		stmt[0].Text == "$this" &&
		stmt[1].Kind == TokObjectOperator &&
		stmt[2].Kind == TokIdent &&
		strings.Contains(strings.ToLower(stmt[2].Text), "policy") &&
		stmt[3].Kind == TokObjectOperator &&
		stmt[4].Kind == TokIdent &&
		strings.HasPrefix(strings.ToLower(stmt[4].Text), "authorize") &&
		stmt[5].Text == "("
}

func endsWithAny(val string, suffixes []string) bool {
	for _, s := range suffixes {
		if s != "" && strings.HasSuffix(val, s) {
			return true
		}
	}
	return false
}

func startsWithAnyFold(val string, prefixes []string) bool {
	low := strings.ToLower(val)
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(low, strings.ToLower(p)) {
			return true
		}
	}
	return false
}
