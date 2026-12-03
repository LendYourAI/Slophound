package rust

import (
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/slop"
)

// Pack implements Rust anti-slop and safety guardrails.
type Pack struct{}

// New returns a new Rust pack instance.
func New() *Pack {
	return &Pack{}
}

// Name returns the canonical pack identifier.
func (p *Pack) Name() string {
	return "rust"
}

// Detect reports whether Cargo.toml exists in repoDir.
func (p *Pack) Detect(repoDir string) bool {
	return packs.FileExists(repoDir, "Cargo.toml")
}

var (
	rsUnwrapRe      = regexp.MustCompile(`\.unwrap\s*\(\s*\)`)
	rsPlaceholderRe = regexp.MustCompile(`\b(?:todo|unimplemented|dbg)!\s*\(`)
	rsUnsafeBlockRe = regexp.MustCompile(`\bunsafe\s*\{`)
	rsUnsafeTailRe  = regexp.MustCompile(`\bunsafe\s*$`)
	rsOpenBraceHead = regexp.MustCompile(`^\s*\{`)
	rsSafetyCommRe  = regexp.MustCompile(`(?i)//\s*SAFETY\s*:`)
	rsCfgTestRe     = regexp.MustCompile(`#\[\s*cfg\s*\(\s*test\s*\)\s*\]`)
	rsTestAttrRe    = regexp.MustCompile(`#\[\s*(?:\w+::)*test\s*\]`)
)

// Check scans newly added Rust lines for unwrap(), placeholder macros, and
// undocumented unsafe blocks.
func (p *Pack) Check(ctx packs.CheckInput) []packs.Finding {
	if ctx.Diff == nil {
		return nil
	}
	var findings []packs.Finding
	lines := ctx.Diff.AddedLines
	testLineCache := make(map[string]map[int]bool)
	diskLinesCache := make(map[string][]string)

	for i, al := range lines {
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) {
			continue
		}
		base := path.Base(norm)
		lowBase := strings.ToLower(base)
		if !strings.HasSuffix(lowBase, ".rs") {
			continue
		}

		isTestFile := packs.HasPathSegment(strings.ToLower(norm), "tests") ||
			strings.HasSuffix(lowBase, "_test.rs")
		inTestBlock := isTestLine(ctx, lines, al, testLineCache, diskLinesCache)

		noComment := slop.StripRustSlashComments(al.Text)
		noStr := slop.StripRustLiterals(noComment)

		// 1. RS-UNWRAP in non-test src/**/*.rs.
		if !isTestFile && !inTestBlock && packs.HasPathSegment(strings.ToLower(norm), "src") {
			if rsUnwrapRe.MatchString(noStr) {
				if !packs.IsSuppressed(ctx, i, "RS-UNWRAP") {
					findings = append(findings, packs.Finding{
						RuleID:   "RS-UNWRAP",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  ".unwrap() in production src/ code panics on None/Err; propagate with ? or expect()",
					})
				}
			}
		}

		// 2. RS-PLACEHOLDER in non-test .rs.
		if !isTestFile && !inTestBlock {
			if rsPlaceholderRe.MatchString(noStr) {
				if !packs.IsSuppressed(ctx, i, "RS-PLACEHOLDER") {
					findings = append(findings, packs.Finding{
						RuleID:   "RS-PLACEHOLDER",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "placeholder macro (todo!/unimplemented!/dbg!) left in non-test Rust code",
					})
				}
			}
		}

		// 3. RS-UNSAFE-SAFETY (applies wherever single-line or multi-line `unsafe {` is added).
		if rsUnsafeBlockRe.MatchString(noStr) || isMultilineUnsafeBlock(ctx, lines, i, noStr, diskLinesCache) {
			if !hasSafetyComment(ctx, lines, i, diskLinesCache) {
				if !packs.IsSuppressed(ctx, i, "RS-UNSAFE-SAFETY") {
					findings = append(findings, packs.Finding{
						RuleID:   "RS-UNSAFE-SAFETY",
						Severity: "error",
						Path:     al.Path,
						Line:     al.Line,
						Message:  "unsafe block missing adjacent '// SAFETY:' invariant comment",
					})
				}
			}
		}
	}

	return findings
}

func isMultilineUnsafeBlock(ctx packs.CheckInput, lines []gitdiff.AddedLine, idx int, noStr string, diskCache map[string][]string) bool {
	if !rsUnsafeTailRe.MatchString(noStr) {
		return false
	}
	cur := lines[idx]
	// Ignore `unsafe fn` / `unsafe trait` / `unsafe impl` on the next line; only `{` opens an unsafe block.
	for j := idx + 1; j < len(lines) && j <= idx+4; j++ {
		next := lines[j]
		if next.Path != cur.Path || next.Line != lines[j-1].Line+1 {
			break
		}
		nextClean := strings.TrimSpace(slop.StripRustLiterals(slop.StripRustSlashComments(next.Text)))
		if nextClean == "" {
			continue
		}
		return rsOpenBraceHead.MatchString(nextClean)
	}
	if fileLines, ok := getDiskLines(ctx.RepoDir, cur.Path, diskCache); ok {
		limit := cur.Line + 3
		if limit > len(fileLines) {
			limit = len(fileLines)
		}
		for ln := cur.Line; ln < limit; ln++ {
			nextClean := strings.TrimSpace(slop.StripRustLiterals(slop.StripRustSlashComments(fileLines[ln])))
			if nextClean == "" {
				continue
			}
			return rsOpenBraceHead.MatchString(nextClean)
		}
	}
	return false
}

func hasSafetyComment(ctx packs.CheckInput, lines []gitdiff.AddedLine, idx int, diskCache map[string][]string) bool {
	cur := lines[idx]
	if rsSafetyCommRe.MatchString(cur.Text) {
		return true
	}

	for j := idx - 1; j >= 0; j-- {
		if lines[j].Path != cur.Path {
			break
		}
		if cur.Line-lines[j].Line > 2 {
			break
		}
		if rsSafetyCommRe.MatchString(lines[j].Text) {
			return true
		}
	}

	if fileLines, ok := getDiskLines(ctx.RepoDir, cur.Path, diskCache); ok {
		start := cur.Line - 3
		if start < 0 {
			start = 0
		}
		end := cur.Line - 1
		if end > len(fileLines) {
			end = len(fileLines)
		}
		for ln := start; ln < end; ln++ {
			if rsSafetyCommRe.MatchString(fileLines[ln]) {
				return true
			}
		}
	}

	return false
}

func isTestLine(ctx packs.CheckInput, lines []gitdiff.AddedLine, al gitdiff.AddedLine, testCache map[string]map[int]bool, diskCache map[string][]string) bool {
	if cached, ok := testCache[al.Path]; ok {
		return cached[al.Line]
	}

	var numberedLines []gitdiff.AddedLine
	if fileLines, ok := getDiskLines(ctx.RepoDir, al.Path, diskCache); ok {
		numberedLines = make([]gitdiff.AddedLine, len(fileLines))
		for i, txt := range fileLines {
			numberedLines[i] = gitdiff.AddedLine{Path: al.Path, Line: i + 1, Text: txt}
		}
	} else {
		for _, item := range lines {
			if item.Path == al.Path {
				numberedLines = append(numberedLines, item)
			}
		}
	}

	marked := indexRustTestLines(numberedLines)
	testCache[al.Path] = marked
	return marked[al.Line]
}

func indexRustTestLines(fileLines []gitdiff.AddedLine) map[int]bool {
	res := make(map[int]bool)
	pendingTestAttr := false
	inTestScope := false
	seenOpenBrace := false
	depth := 0
	attrSigNest := 0

	for _, item := range fileLines {
		noComment := slop.StripRustSlashComments(item.Text)
		noStr := slop.StripRustLiterals(noComment)
		opens := strings.Count(noStr, "{")
		closes := strings.Count(noStr, "}")

		if inTestScope {
			res[item.Line] = true
			if opens > 0 {
				seenOpenBrace = true
			}
			depth += opens - closes
			if seenOpenBrace && depth <= 0 {
				inTestScope = false
				seenOpenBrace = false
				depth = 0
				pendingTestAttr = false
				attrSigNest = 0
			}
			continue
		}

		if rsCfgTestRe.MatchString(noStr) || rsTestAttrRe.MatchString(noStr) {
			pendingTestAttr = true
			attrSigNest = 0
		}

		if pendingTestAttr {
			res[item.Line] = true
			if opens > 0 {
				inTestScope = true
				seenOpenBrace = true
				depth = opens - closes
				pendingTestAttr = false
				attrSigNest = 0
				if depth <= 0 {
					inTestScope = false
					seenOpenBrace = false
					depth = 0
				}
				continue
			}

			topLevelSemi := false
			for i := 0; i < len(noStr); i++ {
				switch noStr[i] {
				case '(', '[':
					attrSigNest++
				case ')', ']':
					if attrSigNest > 0 {
						attrSigNest--
					}
				case ';':
					if attrSigNest == 0 {
						topLevelSemi = true
					}
				}
			}
			if topLevelSemi {
				pendingTestAttr = false
				attrSigNest = 0
			}
		}
	}
	return res
}

func getDiskLines(repoDir, relPath string, cache map[string][]string) ([]string, bool) {
	if strings.TrimSpace(repoDir) == "" {
		return nil, false
	}
	if lines, ok := cache[relPath]; ok {
		return lines, lines != nil
	}
	lines, ok := slop.ReadRepoLines(repoDir, relPath)
	if !ok {
		cache[relPath] = nil
		return nil, false
	}
	cache[relPath] = lines
	return lines, true
}
