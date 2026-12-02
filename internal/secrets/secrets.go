package secrets

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
)

// Finding represents a detected credential or sensitive file without exposing secret values.
type Finding struct {
	RuleID  string
	Path    string
	Line    int
	Message string
}

type namedPattern struct {
	ruleID string
	re     *regexp.Regexp
}

var secretPatterns = []namedPattern{
	{ruleID: "github-pat", re: regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`)},
	{ruleID: "github-token", re: regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}`)},
	{ruleID: "aws-access-key", re: regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`)},
	{ruleID: "pem-private-key", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----`)},
	{ruleID: "lya-service-token", re: regexp.MustCompile(`\blya_(?:at|rt|dc)_[A-Za-z0-9_-]{16,}`)},
	{ruleID: "slack-token", re: regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`)},
	{ruleID: "provider-api-key", re: regexp.MustCompile(`\bsk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}`)},
}

// RE2 lacks backreferences, so double-quoted and single-quoted assignments are matched explicitly.
var (
	assignDoubleQuoteRe = regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret(?:_key)?|password|passwd|private_key|access_token|auth_token|token)\b\s*[:=]\s*"([A-Za-z0-9+/=_-]{16,})"`)
	assignSingleQuoteRe = regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret(?:_key)?|password|passwd|private_key|access_token|auth_token|token)\b\s*[:=]\s*'([A-Za-z0-9+/=_-]{16,})'`)
	assignEnvUnquotedRe = regexp.MustCompile(`(?:^|\s)(?:export\s+)?[A-Z0-9_]*(?:API_KEY|SECRET(?:_KEY)?|PASSWORD|PASSWD|PRIVATE_KEY|ACCESS_TOKEN|AUTH_TOKEN)\s*=\s*([A-Za-z0-9+/=_-]{20,})(?:\s|$)`)
)

var placeholderWords = []string{
	"example",
	"placeholder",
	"changeme",
	"change_me",
	"redacted",
	"dummy",
	"sample",
	"fake",
	"your_",
	"replace_me",
	"test_only",
	"xxxx",
}

const minSecretEntropy = 3.0

// Scan inspects diff added lines and changed/tracked filenames for credentials and sensitive files.
// Matched secret values are never included in returned findings.
func Scan(res *gitdiff.DiffResult) []Finding {
	if res == nil {
		return nil
	}
	var findings []Finding

	deleted := make(map[string]bool)
	seenFiles := make(map[string]bool)
	for _, e := range res.Entries {
		if strings.HasPrefix(e.Status, "D") {
			deleted[e.Path] = true
			continue
		}
		if IsSensitiveFilename(e.Path) && !seenFiles[e.Path] {
			seenFiles[e.Path] = true
			findings = append(findings, Finding{
				RuleID:  "sensitive-file",
				Path:    e.Path,
				Message: fmt.Sprintf("sensitive file %q must not be committed", path.Base(e.Path)),
			})
		}
	}

	for _, p := range res.TrackedPaths {
		if deleted[p] || seenFiles[p] {
			continue
		}
		if IsSensitiveFilename(p) {
			seenFiles[p] = true
			findings = append(findings, Finding{
				RuleID:  "sensitive-file",
				Path:    p,
				Message: fmt.Sprintf("sensitive file %q must not be tracked", path.Base(p)),
			})
		}
	}

	for _, al := range res.AddedLines {
		if ruleID, ok := MatchLine(al.Text); ok {
			findings = append(findings, Finding{
				RuleID:  ruleID,
				Path:    al.Path,
				Line:    al.Line,
				Message: fmt.Sprintf("potential secret detected (%s)", ruleID),
			})
		}
	}

	return findings
}

// MatchLine checks a single line of text for known secret patterns or high-entropy assignments.
// It returns only the rule ID and never the matched value.
func MatchLine(line string) (string, bool) {
	for _, pat := range secretPatterns {
		if pat.re.MatchString(line) {
			return pat.ruleID, true
		}
	}

	for _, rx := range []*regexp.Regexp{assignDoubleQuoteRe, assignSingleQuoteRe, assignEnvUnquotedRe} {
		matches := rx.FindAllStringSubmatch(line, -1)
		for _, m := range matches {
			if len(m) >= 2 && isHighEntropySecret(m[1]) {
				return "secret-assignment", true
			}
		}
	}
	return "", false
}

// IsSensitiveFilename reports whether p is a forbidden environment or private key file.
func IsSensitiveFilename(p string) bool {
	norm := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	base := path.Base(norm)
	low := strings.ToLower(base)

	if low == ".env" {
		return true
	}
	if strings.HasPrefix(low, ".env.") && low != ".env.example" {
		return true
	}
	if strings.HasSuffix(low, ".pem") || strings.HasSuffix(low, ".key") {
		return true
	}
	if low == "id_rsa" || low == "id_ed25519" {
		return true
	}
	return false
}

// ShannonEntropy calculates Shannon entropy in bits per byte for s.
func ShannonEntropy(s string) float64 {
	if len(s) == 0 {
		return 0
	}
	var counts [256]int
	for i := 0; i < len(s); i++ {
		counts[s[i]]++
	}
	n := float64(len(s))
	var entropy float64
	for _, c := range counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		entropy -= p * math.Log2(p)
	}
	return entropy
}

func isHighEntropySecret(val string) bool {
	if strings.Contains(val, "<") || strings.Contains(val, ">") ||
		strings.Contains(val, "***") || strings.Contains(val, "...") {
		return false
	}
	low := strings.ToLower(val)
	for _, word := range placeholderWords {
		if strings.Contains(low, word) {
			return false
		}
	}

	var seen [256]bool
	distinct := 0
	for i := 0; i < len(val); i++ {
		if !seen[val[i]] {
			seen[val[i]] = true
			distinct++
		}
	}
	if distinct < 5 {
		return false
	}
	return ShannonEntropy(val) >= minSecretEntropy
}
