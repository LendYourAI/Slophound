package phpvanilla

import (
	"fmt"
	"github.com/LendYourAI/slophound/internal/packs"
	"strings"
)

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
