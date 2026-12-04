package slop

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

var manifestLockfiles = map[string][]string{
	"package.json":   {"package-lock.json", "yarn.lock", "pnpm-lock.yaml", "bun.lockb", "bun.lock"},
	"cargo.toml":     {"cargo.lock"},
	"pyproject.toml": {"poetry.lock", "uv.lock", "pdm.lock", "pipfile.lock"},
	"composer.json":  {"composer.lock"},
	"go.mod":         {"go.sum"},
}

var (
	depGitURLRe     = regexp.MustCompile(`(?i)\bgit(?:\+(?:https?|ssh|file))?://[^\s"'` + "`" + `,\]\)]+`)
	depGitSHAPinRe  = regexp.MustCompile(`#[0-9a-fA-F]{40}(?:[0-9a-fA-F]{24})?(?:[^0-9a-fA-F]|$)`)
	depArchiveURLRe = regexp.MustCompile(`(?i)\bhttps?://[^\s"'` + "`" + `,\]\)]+\.(?:tar\.gz|tgz|zip)(?:[?#][^\s"'` + "`" + `,\]\)]*)?`)
	depHTTPURLRe    = regexp.MustCompile(`(?i)\bhttp://[^\s"'` + "`" + `,\]\)]+`)
	manifestKVKeyRe = regexp.MustCompile(`^\s*["']?(\$?[A-Za-z0-9_.-]+)["']?\s*[:=]`)
)

var harmlessMetadataKeys = map[string]bool{
	"$schema":       true,
	"schema":        true,
	"homepage":      true,
	"documentation": true,
	"docs":          true,
	"readme":        true,
	"license":       true,
	"bugs":          true,
	"description":   true,
	"summary":       true,
	"changelog":     true,
	"authors":       true,
	"author":        true,
	"maintainers":   true,
	"funding":       true,
}

var harmlessSchemaHosts = []string{
	"json-schema.org",
	"www.w3.org",
	"w3.org",
	"spdx.org",
	"purl.org",
	"xmlns.com",
	"schemas.openxmlformats.org",
}

// scanLockfileDrift emits DEP-LOCKFILE-DRIFT when a non-deleted manifest is modified
// while a same-directory tracked lockfile is absent from res.Entries.
func scanLockfileDrift(res *gitdiff.DiffResult, repoDir string) []Finding {
	if res == nil || len(res.Entries) == 0 || len(res.TrackedPaths) == 0 {
		return nil
	}

	// Index tracked lockfiles by directory -> sorted list of tracked lockfile names.
	trackedByDir := make(map[string]map[string]string)
	for i := 0; i < len(res.TrackedPaths); i++ {
		norm := normalizePath(res.TrackedPaths[i])
		if norm == "" || isTestdataPath(norm) || isFixturesPath(norm) {
			continue
		}
		dir := path.Dir(norm)
		base := path.Base(norm)
		lowBase := strings.ToLower(base)
		if trackedByDir[dir] == nil {
			trackedByDir[dir] = make(map[string]string)
		}
		trackedByDir[dir][lowBase] = base
	}

	// Index non-deleted changed files by directory + lowercase basename.
	changedByDir := make(map[string]map[string]bool)
	for i := 0; i < len(res.Entries); i++ {
		e := res.Entries[i]
		if isDeletedStatus(e.Status) {
			continue
		}
		norm := normalizePath(e.Path)
		if norm == "" {
			continue
		}
		dir := path.Dir(norm)
		lowBase := strings.ToLower(path.Base(norm))
		if changedByDir[dir] == nil {
			changedByDir[dir] = make(map[string]bool)
		}
		changedByDir[dir][lowBase] = true
	}

	var findings []Finding
	seenManifest := make(map[string]bool)
	for i := 0; i < len(res.Entries); i++ {
		e := res.Entries[i]
		if isDeletedStatus(e.Status) {
			continue
		}
		norm := normalizePath(e.Path)
		if norm == "" || seenManifest[norm] {
			continue
		}
		if isTestdataPath(norm) || isFixturesPath(norm) || isDocsPath(norm) {
			continue
		}
		seenManifest[norm] = true

		lowBase := strings.ToLower(path.Base(norm))
		expectedLocks, ok := manifestLockfiles[lowBase]
		if !ok {
			continue
		}

		dir := path.Dir(norm)
		trackedMap := trackedByDir[dir]
		if len(trackedMap) == 0 {
			continue
		}

		var trackedLocks []string
		anyLockUpdated := false
		for j := 0; j < len(expectedLocks); j++ {
			lockKey := expectedLocks[j]
			if origName, exists := trackedMap[lockKey]; exists {
				trackedLocks = append(trackedLocks, origName)
				if changedByDir[dir][lockKey] {
					anyLockUpdated = true
				}
			}
		}
		if len(trackedLocks) == 0 || anyLockUpdated {
			continue
		}
		sort.Strings(trackedLocks)

		reportLine, suppressed := findManifestReportAndSuppression(res.AddedLines, norm, e.Path, repoDir)
		if suppressed {
			continue
		}
		findings = append(findings, Finding{
			RuleID:   "DEP-LOCKFILE-DRIFT",
			Severity: "error",
			Path:     e.Path,
			Line:     reportLine,
			Message:  fmt.Sprintf("%s changed without updating tracked lockfile (%s)", path.Base(norm), strings.Join(trackedLocks, ", ")),
		})
	}
	return findings
}

func isDeletedStatus(status string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(status)), "D")
}

func findManifestReportAndSuppression(lines []gitdiff.AddedLine, normPath, rawPath, repoDir string) (int, bool) {
	firstIdx := -1
	for i := 0; i < len(lines); i++ {
		if normalizePath(lines[i].Path) != normPath {
			continue
		}
		if firstIdx < 0 {
			firstIdx = i
		}
		if lineHasValidIgnore(lines[i].Text, "DEP-LOCKFILE-DRIFT") {
			return lines[i].Line, true
		}
	}
	if firstIdx >= 0 {
		if IsSuppressedWithRepo(repoDir, lines, firstIdx, "DEP-LOCKFILE-DRIFT") {
			return lines[firstIdx].Line, true
		}
		return lines[firstIdx].Line, false
	}
	if strings.TrimSpace(repoDir) != "" {
		if line1, ok := ReadRepoLine(repoDir, rawPath, 1); ok {
			if lineHasValidIgnore(line1, "DEP-LOCKFILE-DRIFT") {
				return 1, true
			}
		}
	}
	return 1, false
}

// scanUntrustedDepSources flags insecure http:// dependency URLs, raw archive URLs
// (.tar.gz/.tgz/.zip), and unpinned git+*/git:// URLs in newly added manifest lines.
func scanUntrustedDepSources(lines []gitdiff.AddedLine, repoDir string) []Finding {
	var findings []Finding
	for i := 0; i < len(lines); i++ {
		al := lines[i]
		norm := normalizePath(al.Path)
		if isTestdataPath(norm) || isFixturesPath(norm) || isDocsPath(norm) {
			continue
		}
		lowBase := strings.ToLower(path.Base(norm))
		if !isDepManifestBase(lowBase) {
			continue
		}
		clean := stripManifestLineComments(lowBase, al.Text)
		if strings.TrimSpace(clean) == "" {
			continue
		}
		if msg := matchUntrustedDepLine(clean); msg != "" {
			if !IsSuppressedWithRepo(repoDir, lines, i, "DEP-UNTRUSTED-SOURCE") {
				findings = append(findings, Finding{
					RuleID:   "DEP-UNTRUSTED-SOURCE",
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

func isDepManifestBase(lowBase string) bool {
	if _, ok := manifestLockfiles[lowBase]; ok {
		return true
	}
	return strings.HasPrefix(lowBase, "requirements") && strings.HasSuffix(lowBase, ".txt")
}

func stripManifestLineComments(lowBase, text string) string {
	switch {
	case lowBase == "package.json" || lowBase == "composer.json":
		return stripJSONCComments(text)
	case lowBase == "cargo.toml" || lowBase == "pyproject.toml":
		return StripHashComments(text)
	case lowBase == "go.mod":
		return stripWhitespaceSlashComment(text)
	case strings.HasPrefix(lowBase, "requirements") && strings.HasSuffix(lowBase, ".txt"):
		return stripWhitespaceHashComment(text)
	default:
		return text
	}
}

func stripWhitespaceHashComment(line string) string {
	return stripWhitespacePrefixedComment(line, '#')
}

func stripWhitespaceSlashComment(line string) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		if c == '/' && i+1 < len(line) && line[i+1] == '/' {
			if i == 0 || unicode.IsSpace(rune(line[i-1])) {
				return line[:i]
			}
		}
	}
	return line
}

func stripWhitespacePrefixedComment(line string, marker byte) string {
	var quote byte
	escaped := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if c == '\\' {
				escaped = true
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == marker && (i == 0 || unicode.IsSpace(rune(line[i-1]))) {
			return line[:i]
		}
	}
	return line
}

func matchUntrustedDepLine(clean string) string {
	if m := depGitURLRe.FindString(clean); m != "" {
		if strings.HasPrefix(strings.ToLower(m), "git+http://") {
			return fmt.Sprintf("insecure unencrypted git+http dependency URL %q", m)
		}
		if !depGitSHAPinRe.MatchString(m) {
			return fmt.Sprintf("unpinned git dependency URL %q missing #<40-hex-commit> SHA pin", m)
		}
	}

	isMetaKey := isManifestMetadataKeyLine(clean)
	if !isMetaKey {
		if m := depArchiveURLRe.FindString(clean); m != "" {
			return fmt.Sprintf("raw archive dependency URL %q; prefer registry package or checksum-locked release", m)
		}
		if m := depHTTPURLRe.FindString(clean); m != "" && !isHarmlessSchemaURL(m) {
			return fmt.Sprintf("insecure http:// dependency URL %q; use https://", m)
		}
	}
	return ""
}

func isManifestMetadataKeyLine(clean string) bool {
	m := manifestKVKeyRe.FindStringSubmatch(clean)
	if m == nil {
		return false
	}
	return harmlessMetadataKeys[strings.ToLower(m[1])]
}

func isHarmlessSchemaURL(rawURL string) bool {
	low := strings.ToLower(rawURL)
	rest := strings.TrimPrefix(low, "http://")
	host := rest
	if idx := strings.IndexAny(rest, "/:?#"); idx >= 0 {
		host = rest[:idx]
	}
	for i := 0; i < len(harmlessSchemaHosts); i++ {
		h := harmlessSchemaHosts[i]
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}
