package slop

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

// CustomRuleSpec configures a repo-defined regex guardrail passed from config.
type CustomRuleSpec struct {
	ID       string
	Message  string
	Glob     string
	Pattern  string
	Severity string
}

var (
	tsconfigWeakenRe    = regexp.MustCompile(`"(strict|noImplicitAny|strictNullChecks|checkJs)"\s*:\s*false\b`)
	pkgScriptEntryRe    = regexp.MustCompile(`"((?:test|lint|typecheck|type-check|check|ci)(?::[A-Za-z0-9_.-]+)?)"\s*:\s*"([^"]*)"`)
	pkgNoopCommandRe    = regexp.MustCompile(`(?i)^\s*(?:echo(?:\s+.*)?|true|:|exit\s+0)\s*$|\|\|\s*(?:true|exit\s+0)\s*$`)
	biomeWeakenRe       = regexp.MustCompile(`"(enabled|recommended)"\s*:\s*false\b|"(?:noExplicitAny)"\s*:\s*"off"`)
	eslintCriticalOffRe = regexp.MustCompile(`(?:"?(?:@typescript-eslint/[A-Za-z0-9_-]+|no-explicit-any|no-unused-vars|no-undef|no-eval|security/[A-Za-z0-9_-]+)"?\s*:\s*(?:"off"|'off'|0|\[\s*(?:"off"|'off'|0)\b)|"(?:ignorePatterns)"\s*:\s*\[\s*"\*\*"|\bignores\s*:\s*\[\s*["']\*\*["'])`)
	pyRuffIgnoreRe      = regexp.MustCompile(`(?i)\b(?:ignore|extend-ignore)\s*=\s*\[[^\]]*["'](?:ALL|E|F|S|B)["']|\bselect\s*=\s*\[\s*\]`)
	pyMypyWeakenRe      = regexp.MustCompile(`(?i)\b(?:ignore_errors\s*=\s*true|disallow_untyped_defs\s*=\s*false|strict\s*=\s*false|check_untyped_defs\s*=\s*false)\b`)
	cargoLintAllowRe    = regexp.MustCompile(`\b(?:warnings|unsafe_code|unwrap_used)\s*=\s*(?:"allow"|'allow'|\{[^}]*level\s*=\s*["']allow["'])`)
)

func scanConfigTamper(lines []gitdiff.AddedLine, repoDir string) []Finding {
	var findings []Finding
	for i, al := range lines {
		norm := normalizePath(al.Path)
		if isTestdataPath(norm) || isFixturesPath(norm) || isDocsPath(norm) {
			continue
		}
		if msg := matchConfigTamperLine(norm, al.Text); msg != "" {
			if !IsSuppressedWithRepo(repoDir, lines, i, "SLOP-CONFIG-WEAKEN") {
				findings = append(findings, Finding{
					RuleID:   "SLOP-CONFIG-WEAKEN",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  msg,
				})
			}
		}
	}
	return findings
}

func matchConfigTamperLine(normPath, text string) string {
	lowBase := strings.ToLower(path.Base(normPath))
	cleanJSONC := stripJSONCComments(text)

	switch {
	case lowBase == "tsconfig.json" || (strings.HasPrefix(lowBase, "tsconfig.") && strings.HasSuffix(lowBase, ".json")):
		if strings.TrimSpace(cleanJSONC) == "" {
			return ""
		}
		if m := tsconfigWeakenRe.FindStringSubmatch(cleanJSONC); m != nil {
			return fmt.Sprintf("weakening TypeScript compiler check (%q: false) in %s", m[1], path.Base(normPath))
		}

	case lowBase == "package.json":
		if m := pkgScriptEntryRe.FindStringSubmatch(text); m != nil {
			if pkgNoopCommandRe.MatchString(m[2]) {
				return fmt.Sprintf("script %q weakened to no-op/always-pass command in package.json", m[1])
			}
		}

	case lowBase == "biome.json" || lowBase == "biome.jsonc":
		if strings.TrimSpace(cleanJSONC) == "" {
			return ""
		}
		if biomeWeakenRe.MatchString(cleanJSONC) {
			return fmt.Sprintf("weakening linter/recommended rules in %s", path.Base(normPath))
		}

	case strings.HasPrefix(lowBase, ".eslintrc") || strings.HasPrefix(lowBase, "eslint.config."):
		if strings.TrimSpace(cleanJSONC) == "" {
			return ""
		}
		if eslintCriticalOffRe.MatchString(cleanJSONC) {
			return fmt.Sprintf("disabling lint/type/security rule or ignoring all files in %s", path.Base(normPath))
		}

	case lowBase == "pyproject.toml" || lowBase == "ruff.toml" || lowBase == ".ruff.toml" ||
		lowBase == "mypy.ini" || lowBase == ".mypy.ini" || lowBase == "setup.cfg":
		noHash := StripHashComments(text)
		if pyRuffIgnoreRe.MatchString(noHash) {
			return fmt.Sprintf("weakening Ruff lint selection or ignoring rule family in %s", path.Base(normPath))
		}
		if pyMypyWeakenRe.MatchString(noHash) {
			return fmt.Sprintf("weakening Mypy type-checking strictness in %s", path.Base(normPath))
		}

	case lowBase == "cargo.toml":
		noHash := StripHashComments(text)
		if cargoLintAllowRe.MatchString(noHash) {
			return "weakening Cargo lints (warnings/unsafe_code/unwrap_used = allow) in Cargo.toml"
		}
	}

	return ""
}

// stripJSONCComments removes inline C-style block comments and trailing // line
// comments outside string literals while keeping quoted keys and string values intact.
func stripJSONCComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inDouble := false
	inSingle := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inDouble || inSingle {
			b.WriteByte(ch)
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if inDouble && ch == '"' {
				inDouble = false
			} else if inSingle && ch == '\'' {
				inSingle = false
			}
			continue
		}

		if ch == '"' {
			inDouble = true
			b.WriteByte(ch)
			continue
		}
		if ch == '\'' {
			inSingle = true
			b.WriteByte(ch)
			continue
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '/' {
			break
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				break
			}
			b.WriteByte(' ')
			i += 2 + end + 1
			continue
		}
		b.WriteByte(ch)
	}

	trimmed := strings.TrimSpace(b.String())
	if strings.HasPrefix(trimmed, "*") {
		return ""
	}
	return b.String()
}

func scanCustomRules(lines []gitdiff.AddedLine, opts Options) []Finding {
	if len(opts.CustomRules) == 0 {
		return nil
	}
	type compiledRule struct {
		spec CustomRuleSpec
		re   *regexp.Regexp
		sev  string
	}
	var rules []compiledRule
	for _, cr := range opts.CustomRules {
		re, err := regexp.Compile(cr.Pattern)
		if err != nil {
			continue
		}
		sev := strings.ToLower(strings.TrimSpace(cr.Severity))
		if sev == "" {
			sev = "error"
		}
		rules = append(rules, compiledRule{spec: cr, re: re, sev: sev})
	}
	if len(rules) == 0 {
		return nil
	}

	var findings []Finding
	for i, al := range lines {
		norm := normalizePath(al.Path)
		if isTestdataPath(norm) || isFixturesPath(norm) {
			continue
		}
		for _, r := range rules {
			if r.spec.Glob != "" && opts.GlobMatcher != nil && !opts.GlobMatcher(r.spec.Glob, norm) {
				continue
			}
			if r.re.MatchString(al.Text) {
				if !IsSuppressedWithRepo(opts.RepoDir, lines, i, r.spec.ID) {
					findings = append(findings, Finding{
						RuleID:   r.spec.ID,
						Severity: r.sev,
						Path:     al.Path,
						Line:     al.Line,
						Message:  r.spec.Message,
					})
				}
			}
		}
	}
	return findings
}
