package githubactions

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/slop"
)

// Pack enforces security guardrails on GitHub Actions workflow files.
type Pack struct{}

// New returns a new github-actions pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier.
func (p *Pack) Name() string {
	return "github-actions"
}

// Detect reports whether .github/workflows contains any YAML workflow file.
func (p *Pack) Detect(repoDir string) bool {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	wfDir := filepath.Join(repoDir, ".github", "workflows")
	entries, err := os.ReadDir(wfDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		low := strings.ToLower(entry.Name())
		if strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml") {
			return true
		}
	}
	return false
}

var (
	ghaRunKeyRe          = regexp.MustCompile(`^(\s*)(?:-\s*)?run\s*:\s*(.*)$`)
	ghaUntrustedExpRe    = regexp.MustCompile(`\$\{\{\s*(?:github\.event\.(?:issue\.(?:title|body)|pull_request\.(?:title|body|head\.(?:ref|label|repo\.full_name))|comment\.body|review\.body|review_comment\.body|discussion\.(?:title|body)|head_commit\.message|commits\[[^\]]*\]\.(?:message|author\.(?:name|email))|pages\[[^\]]*\]\.page_name|inputs\.[A-Za-z0-9_-]+)|github\.head_ref|inputs\.[A-Za-z0-9_-]+)\s*\}\}`)
	ghaPRTargetRe        = regexp.MustCompile(`(?:^|[\s,\[:])pull_request_target(?:\s*:|\s*$|\s*,|\s*\])`)
	ghaCheckoutRefHeadRe = regexp.MustCompile(`(?i)^\s*(?:-\s*)?ref\s*:.*\b(?:github\.event\.pull_request\.head(?:\.[A-Za-z0-9_]+)?|github\.head_ref)\b`)
	ghaCheckoutUsesRe    = regexp.MustCompile(`uses:\s*["']?actions/checkout@`)
	ghaUsesRe            = regexp.MustCompile(`^\s*(?:-\s*)?uses\s*:\s*["']?([^"'\s#]+)["']?`)
	ghaSHAPinRe          = regexp.MustCompile(`@[0-9a-fA-F]{40}$`)
)

// Check scans added lines in .github/workflows/*.yml|yaml for script injection,
// dangerous pull_request_target checkouts, and optional unpinned actions.
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	if ctx.Diff == nil {
		return nil
	}
	var findings []packs.Finding
	lines := ctx.Diff.AddedLines

	fileTextCache := make(map[string][]string)
	inRun := false
	runIndent := 0
	runPath := ""
	runPrevLine := 0

	// Track per-file added ref lines so GHA-PR-TARGET reports once on the offending checkout ref (or trigger if ref pre-existed).
	prTargetRefAdded := make(map[string]bool)
	for _, al := range lines {
		norm := packs.NormalizePath(al.Path)
		if !packs.IsTestdata(norm) && isWorkflowYAML(norm) && ghaCheckoutRefHeadRe.MatchString(stripYAMLComment(al.Text)) {
			prTargetRefAdded[norm] = true
		}
	}
	prTargetEmitted := make(map[string]bool)

	for i, al := range lines {
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) || !isWorkflowYAML(norm) {
			inRun = false
			continue
		}

		noComment := stripYAMLComment(al.Text)
		wasInRun := inRun
		if strings.TrimSpace(al.Text) == "" {
			if inRun && al.Path == runPath && al.Line == runPrevLine+1 {
				runPrevLine = al.Line
			}
			continue
		}

		if al.Path != runPath || al.Line != runPrevLine+1 {
			inRun = false
			wasInRun = false
		}
		if inRun {
			curIndent := leadingSpaces(al.Text)
			if curIndent <= runIndent {
				inRun = false
				wasInRun = false
			}
		}

		// Inside an active run: scalar/block, evaluate raw shell line (GitHub evaluates ${{ }} even inside # bash comments or ${#VAR}).
		if m := ghaRunKeyRe.FindStringSubmatch(noComment); m != nil {
			runIndent = len(m[1])
			rhs := strings.TrimSpace(m[2])
			rhsRaw := rhs
			if idx := strings.Index(al.Text, "run:"); idx >= 0 {
				rhsRaw = strings.TrimSpace(al.Text[idx+4:])
			}
			if rhs == "" || rhs == "|" || rhs == "|-" || rhs == "|+" || rhs == ">" || rhs == ">-" || rhs == ">+" {
				inRun = true
				runPath = al.Path
				runPrevLine = al.Line
			} else {
				inRun = false
				if ghaUntrustedExpRe.MatchString(rhsRaw) {
					if !packs.IsSuppressed(ctx, i, "GHA-SCRIPT-INJECT") {
						findings = append(findings, packs.Finding{
							RuleID:   "GHA-SCRIPT-INJECT",
							Severity: "error",
							Path:     al.Path,
							Line:     al.Line,
							Message:  "untrusted GitHub context interpolated directly inside run:; bind via env: first",
						})
					}
				}
			}
		} else if wasInRun {
			runPrevLine = al.Line
			if ghaUntrustedExpRe.MatchString(al.Text) {
				if !packs.IsSuppressed(ctx, i, "GHA-SCRIPT-INJECT") {
					findings = append(findings, packs.Finding{
						RuleID:   "GHA-SCRIPT-INJECT",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "untrusted GitHub context interpolated directly inside run:; bind via env: first",
					})
				}
			}
		}

		// 2. GHA-PR-TARGET (requires both pull_request_target and checking out PR head).
		if workflowHasDangerousPRTarget(ctx, norm, lines, fileTextCache) {
			emit := ghaCheckoutRefHeadRe.MatchString(noComment) || (!prTargetRefAdded[norm] && !prTargetEmitted[norm] && ghaPRTargetRe.MatchString(noComment))
			if emit {
				prTargetEmitted[norm] = true
				if !packs.IsSuppressed(ctx, i, "GHA-PR-TARGET") {
					findings = append(findings, packs.Finding{
						RuleID:   "GHA-PR-TARGET",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "pull_request_target checks out untrusted PR head ref, risking repository pwn request",
					})
				}
			}
		}

		// 3. GHA-UNPINNED-ACTION (when require_sha_pins enabled in config).
		if ctx.RequireSHAPins {
			if m := ghaUsesRe.FindStringSubmatch(noComment); m != nil {
				ref := m[1]
				if !strings.HasPrefix(ref, "./") && !strings.HasPrefix(ref, "docker://") && !ghaSHAPinRe.MatchString(ref) {
					if !packs.IsSuppressed(ctx, i, "GHA-UNPINNED-ACTION") {
						findings = append(findings, packs.Finding{
							RuleID:   "GHA-UNPINNED-ACTION",
							Severity: "error",
							Path:     al.Path,
							Line:     al.Line,
							Message:  fmt.Sprintf("action %q is not pinned to a full 40-char commit SHA", ref),
						})
					}
				}
			}
		}
	}

	return findings
}

func workflowHasDangerousPRTarget(ctx packs.CheckInput, norm string, lines []gitdiff.AddedLine, cache map[string][]string) bool {
	wfLines, ok := cache[norm]
	if !ok {
		if strings.TrimSpace(ctx.RepoDir) != "" {
			if linesOnDisk, okDisk := slop.ReadRepoLines(ctx.RepoDir, norm); okDisk {
				wfLines = linesOnDisk
			}
		}
		if len(wfLines) == 0 {
			for _, l := range lines {
				if packs.NormalizePath(l.Path) == norm {
					wfLines = append(wfLines, l.Text)
				}
			}
		}
		cache[norm] = wfLines
	}

	hasTrigger := false
	hasCheckout := false
	hasHeadRef := false
	for _, raw := range wfLines {
		nc := stripYAMLComment(raw)
		if strings.TrimSpace(nc) == "" {
			continue
		}
		if ghaPRTargetRe.MatchString(nc) {
			hasTrigger = true
		}
		if ghaCheckoutUsesRe.MatchString(nc) {
			hasCheckout = true
		}
		if ghaCheckoutRefHeadRe.MatchString(nc) {
			hasHeadRef = true
		}
	}
	return hasTrigger && hasCheckout && hasHeadRef
}

func isWorkflowYAML(norm string) bool {
	low := strings.ToLower(norm)
	return strings.HasPrefix(low, ".github/workflows/") && (strings.HasSuffix(low, ".yml") || strings.HasSuffix(low, ".yaml"))
}

func stripYAMLComment(s string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle && (i == 0 || s[i-1] != '\\') {
			inDouble = !inDouble
			continue
		}
		if ch == '#' && !inSingle && !inDouble {
			return s[:i]
		}
	}
	return s
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}
