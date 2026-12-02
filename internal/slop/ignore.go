package slop

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

var (
	ignoreDirectiveRe = regexp.MustCompile(`(?:^|\s)(//|#|/\*\*?|\*|--|<!--)\s*slophound-ignore:\s*([A-Za-z0-9_-]+)(.*)$`)
	ignoreWordRe      = regexp.MustCompile(`[A-Za-z0-9]`)
)

// IsSuppressed reports whether the added line at lines[idx] has a valid
// `slophound-ignore: <RULE_ID> <reason>` directive on the same line or the
// immediately preceding added line. SLOP-CONFLICT is never suppressible.
func IsSuppressed(lines []gitdiff.AddedLine, idx int, ruleID string) bool {
	return IsSuppressedWithRepo("", lines, idx, ruleID)
}

// IsSuppressedWithRepo behaves like IsSuppressed and, when repoDir is non-empty
// and the immediately preceding line is not present in lines, safely checks
// line-1 from disk inside repoDir.
func IsSuppressedWithRepo(repoDir string, lines []gitdiff.AddedLine, idx int, ruleID string) bool {
	if idx < 0 || idx >= len(lines) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(ruleID), "SLOP-CONFLICT") {
		return false
	}

	cur := lines[idx]
	if lineHasValidIgnore(cur.Text, ruleID) {
		return true
	}

	if cur.Line > 1 {
		if idx > 0 {
			prev := lines[idx-1]
			if prev.Path == cur.Path && prev.Line == cur.Line-1 {
				return lineHasValidIgnore(prev.Text, ruleID)
			}
		}
		if strings.TrimSpace(repoDir) != "" {
			if prevText, ok := ReadRepoLine(repoDir, cur.Path, cur.Line-1); ok {
				return lineHasValidIgnore(prevText, ruleID)
			}
		}
	}

	return false
}

func lineHasValidIgnore(text string, ruleID string) bool {
	m := ignoreDirectiveRe.FindStringSubmatch(text)
	if m == nil {
		return false
	}
	prefix := m[1]
	if !strings.EqualFold(strings.TrimSpace(m[2]), strings.TrimSpace(ruleID)) {
		return false
	}
	reason := m[3]
	if strings.HasPrefix(prefix, "/*") || prefix == "*" {
		if idx := strings.Index(reason, "*/"); idx >= 0 {
			reason = reason[:idx]
		}
	} else if prefix == "<!--" {
		if idx := strings.Index(reason, "-->"); idx >= 0 {
			reason = reason[:idx]
		}
	}
	reason = strings.TrimSpace(reason)
	reason = strings.TrimLeft(reason, ":-#/")
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return false
	}
	return ignoreWordRe.MatchString(reason)
}

// ReadRepoLine reads a 1-based line from relPath inside repoDir after verifying
// relPath stays strictly inside repoDir and is a regular non-symlink file.
func ReadRepoLine(repoDir, relPath string, lineNum int) (string, bool) {
	lines, ok := ReadRepoLines(repoDir, relPath)
	if !ok || lineNum < 1 || lineNum > len(lines) {
		return "", false
	}
	return lines[lineNum-1], true
}

// ReadRepoLines reads all lines from relPath inside repoDir with symlink and
// traversal confinement.
func ReadRepoLines(repoDir, relPath string) ([]string, bool) {
	if strings.TrimSpace(repoDir) == "" || strings.TrimSpace(relPath) == "" {
		return nil, false
	}
	cleanRel := filepath.FromSlash(strings.ReplaceAll(relPath, "\\", "/"))
	if filepath.IsAbs(cleanRel) || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return nil, false
	}

	absRoot, err := filepath.Abs(repoDir)
	if err != nil {
		return nil, false
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, false
	}

	target := filepath.Join(realRoot, cleanRel)
	linfo, err := os.Lstat(target)
	if err != nil || linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil, false
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, false
	}
	relCheck, err := filepath.Rel(realRoot, realTarget)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return nil, false
	}

	raw, err := os.ReadFile(realTarget)
	if err != nil {
		return nil, false
	}
	content := strings.ReplaceAll(string(raw), "\r\n", "\n")
	return strings.Split(content, "\n"), true
}
