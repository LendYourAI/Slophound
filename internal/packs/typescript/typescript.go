package typescript

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/slop"
)

// Pack implements TypeScript and JavaScript anti-slop and security guardrails.
type Pack struct{}

// New returns a new TypeScript pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier.
func (p *Pack) Name() string {
	return "typescript"
}

// Detect reports whether the repository contains TypeScript or JS manifest markers.
func (p *Pack) Detect(repoDir string) bool {
	return packs.FileExists(repoDir, "tsconfig.json") || packs.FileExists(repoDir, "package.json")
}

var (
	tsAnyRe            = regexp.MustCompile(`:\s*any\b|\bas\s+any\b`)
	tsEvalRe           = regexp.MustCompile(`(?:^|[^.\w$])eval\s*\(|\bnew\s+Function\s*\(`)
	tsDangerousHTMLRe  = regexp.MustCompile(`\bdangerouslySetInnerHTML\b`)
	tsSanitizerRe      = regexp.MustCompile(`(?i)DOMPurify\.sanitize\s*\(|sanitizeHtml\s*\(|\bsanitize\s*\(`)
	tsPublicSecretRe   = regexp.MustCompile(`\b(?:NEXT_PUBLIC_|VITE_|REACT_APP_)[A-Z0-9_]*(?:SECRET|PRIVATE_KEY|PASSWORD|TOKEN)[A-Z0-9_]*\b`)
	tsPkgDepEntryRe    = regexp.MustCompile(`^\s*"([^"]+)"\s*:\s*"(\*|latest)"\s*,?\s*$`)
	tsPkgSectionOpenRe = regexp.MustCompile(`^\s*"(dependencies|devDependencies|peerDependencies|optionalDependencies)"\s*:\s*\{`)
	tsAnySectionOpenRe = regexp.MustCompile(`^\s*"([^"]+)"\s*:\s*\{`)
)

var nonDepPkgKeys = map[string]bool{
	"name":        true,
	"version":     true,
	"description": true,
	"main":        true,
	"module":      true,
	"types":       true,
	"typings":     true,
	"license":     true,
	"author":      true,
	"private":     true,
	"type":        true,
	"sideEffects": true,
}

// Check scans newly added diff lines for TypeScript/JS guardrail violations.
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	if ctx.Diff == nil {
		return nil
	}
	var findings []packs.Finding
	lines := ctx.Diff.AddedLines
	pkgSectionsCache := make(map[string]map[int]string)

	for i, al := range lines {
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) {
			continue
		}

		base := path.Base(norm)
		lowBase := strings.ToLower(base)

		// 1. TS-UNPINNED-DEP in package.json.
		if lowBase == "package.json" {
			if m := tsPkgDepEntryRe.FindStringSubmatch(al.Text); m != nil {
				if isUnpinnedDepLine(ctx, lines, i, al, m[1], pkgSectionsCache) {
					if !packs.IsSuppressed(ctx, i, "TS-UNPINNED-DEP") {
						findings = append(findings, packs.Finding{
							RuleID:   "TS-UNPINNED-DEP",
							Severity: "error",
							Path:     al.Path,
							Line:     al.Line,
							Message:  fmt.Sprintf("unpinned dependency version %q for %q in package.json", m[2], m[1]),
						})
					}
				}
			}
			continue
		}

		isTS := strings.HasSuffix(lowBase, ".ts") || strings.HasSuffix(lowBase, ".tsx")
		isJS := strings.HasSuffix(lowBase, ".js") || strings.HasSuffix(lowBase, ".jsx")
		isEnv := lowBase == ".env" || strings.HasPrefix(lowBase, ".env.")

		if !isTS && !isJS && !isEnv {
			continue
		}

		var noComment string
		if isEnv {
			noComment = slop.StripHashComments(al.Text)
		} else {
			noComment = slop.StripSlashSlashComments(al.Text)
		}

		// 2. TS-PUBLIC-SECRET across code and .env files.
		if m := tsPublicSecretRe.FindString(noComment); m != "" {
			if !packs.IsSuppressed(ctx, i, "TS-PUBLIC-SECRET") {
				findings = append(findings, packs.Finding{
					RuleID:   "TS-PUBLIC-SECRET",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  fmt.Sprintf("client-exposed env variable %q must not reference a secret", m),
				})
			}
		}

		if !isTS && !isJS {
			continue
		}

		noStr := slop.StripQuotedLiterals(noComment)

		// 3. TS-ANY in non-test .ts/.tsx files.
		if isTS && !strings.HasSuffix(lowBase, ".d.ts") && !isTSTestPath(norm) {
			if tsAnyRe.MatchString(noStr) {
				if !packs.IsSuppressed(ctx, i, "TS-ANY") {
					findings = append(findings, packs.Finding{
						RuleID:   "TS-ANY",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "explicit 'any' type or cast weakens TypeScript type safety",
					})
				}
			}
		}

		// 4. TS-EVAL in .ts/.tsx/.js/.jsx.
		if tsEvalRe.MatchString(noStr) {
			if !packs.IsSuppressed(ctx, i, "TS-EVAL") {
				findings = append(findings, packs.Finding{
					RuleID:   "TS-EVAL",
					Severity: "error",
					Path:     al.Path,
					Line:     al.Line,
					Message:  "dynamic code execution via eval() or new Function() is forbidden",
				})
			}
		}

		// 5. TS-DANGEROUS-HTML without inline sanitizer.
		if tsDangerousHTMLRe.MatchString(noComment) {
			if !hasNearbySanitizer(lines, i) {
				if !packs.IsSuppressed(ctx, i, "TS-DANGEROUS-HTML") {
					findings = append(findings, packs.Finding{
						RuleID:   "TS-DANGEROUS-HTML",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "dangerouslySetInnerHTML used without an inline sanitizer (e.g. DOMPurify.sanitize)",
					})
				}
			}
		}
	}

	return findings
}

func isTSTestPath(norm string) bool {
	low := strings.ToLower(norm)
	for _, seg := range []string{"tests", "test", "__tests__"} {
		if packs.HasPathSegment(low, seg) {
			return true
		}
	}
	base := path.Base(low)
	return strings.HasSuffix(base, ".test.ts") ||
		strings.HasSuffix(base, ".spec.ts") ||
		strings.HasSuffix(base, ".test.tsx") ||
		strings.HasSuffix(base, ".spec.tsx")
}

func hasNearbySanitizer(lines []gitdiff.AddedLine, idx int) bool {
	cur := lines[idx]
	curNoComment := slop.StripSlashSlashComments(cur.Text)
	if tsSanitizerRe.MatchString(curNoComment) {
		return true
	}

	// Only inspect subsequent lines if the dangerouslySetInnerHTML={{ ... }}
	// expression remains open past the current line.
	pos := strings.Index(curNoComment, "dangerouslySetInnerHTML")
	if pos < 0 {
		return false
	}
	tail := curNoComment[pos:]
	depth := strings.Count(tail, "{") - strings.Count(tail, "}")
	if depth <= 0 && strings.Contains(tail, "}") {
		return false
	}

	for j := idx + 1; j < len(lines) && j <= idx+3; j++ {
		if lines[j].Path != cur.Path || lines[j].Line != lines[j-1].Line+1 {
			break
		}
		part := slop.StripSlashSlashComments(lines[j].Text)
		if tsSanitizerRe.MatchString(part) {
			return true
		}
		depth += strings.Count(part, "{") - strings.Count(part, "}")
		if depth <= 0 {
			break
		}
	}
	return false
}

func isUnpinnedDepLine(ctx packs.CheckInput, lines []gitdiff.AddedLine, idx int, al gitdiff.AddedLine, pkgKey string, cache map[string]map[int]string) bool {
	sections, ok := cache[al.Path]
	if !ok && strings.TrimSpace(ctx.RepoDir) != "" {
		if fileLines, loaded := slop.ReadRepoLines(ctx.RepoDir, al.Path); loaded {
			sections = indexPackageSections(fileLines)
			cache[al.Path] = sections
			ok = true
		}
	}
	if ok {
		sec := sections[al.Line]
		return isDepSection(sec)
	}

	// Fallback when disk file is unavailable (synthetic AddedLines): inspect preceding AddedLines.
	sawAnySection := false
	currentSec := ""
	depth := 0
	for j := 0; j <= idx; j++ {
		if lines[j].Path != al.Path {
			continue
		}
		txt := lines[j].Text
		if m := tsPkgSectionOpenRe.FindStringSubmatch(txt); m != nil {
			sawAnySection = true
			currentSec = m[1]
			depth = 1
			continue
		}
		if m := tsAnySectionOpenRe.FindStringSubmatch(txt); m != nil && currentSec == "" {
			sawAnySection = true
			currentSec = m[1]
			depth = 1
			continue
		}
		if currentSec != "" {
			depth += strings.Count(txt, "{") - strings.Count(txt, "}")
			if depth <= 0 {
				currentSec = ""
				depth = 0
			}
		}
	}
	if sawAnySection {
		return isDepSection(currentSec)
	}
	return !nonDepPkgKeys[pkgKey]
}

func indexPackageSections(fileLines []string) map[int]string {
	res := make(map[int]string, len(fileLines))
	currentSec := ""
	depth := 0
	for i, ln := range fileLines {
		lineNum := i + 1
		if currentSec == "" {
			if m := tsAnySectionOpenRe.FindStringSubmatch(ln); m != nil {
				if !strings.Contains(ln, "}") {
					currentSec = m[1]
					depth = 1
				}
			}
			continue
		}
		res[lineNum] = currentSec
		depth += strings.Count(ln, "{") - strings.Count(ln, "}")
		if depth <= 0 {
			currentSec = ""
			depth = 0
		}
	}
	return res
}

func isDepSection(sec string) bool {
	switch sec {
	case "dependencies", "devDependencies", "peerDependencies", "optionalDependencies":
		return true
	default:
		return false
	}
}
