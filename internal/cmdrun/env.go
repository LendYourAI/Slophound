package cmdrun

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/LendYourAI/slophound/internal/secrets"
)

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)

var sensitiveEnvSubstrings = []string{
	"TOKEN",
	"SECRET",
	"PASSWORD",
	"PASSWD",
	"API_KEY",
	"PRIVATE_KEY",
	"CREDENTIAL",
	"AUTH_KEY",
	"ACCESS_KEY",
	"DATABASE_URL",
}

var sensitiveEnvPrefixes = []string{
	"AWS_",
	"ANTHROPIC_",
	"OPENAI_",
	"GEMINI_",
	"GOOGLE_API_",
	"LYA_",
	"GH_",
	"GITHUB_TOKEN",
	"SLACK_",
	"STRIPE_",
}

// ScrubEnviron removes sensitive environment variables by key pattern or secret value match.
func ScrubEnviron(env []string) []string {
	cleaned := make([]string, 0, len(env))
	for _, entry := range env {
		eq := strings.IndexByte(entry, '=')
		if eq <= 0 {
			continue
		}
		key := entry[:eq]
		val := entry[eq+1:]
		if isSensitiveEnvKey(key) {
			continue
		}
		if _, isSecret := secrets.MatchLine(entry); isSecret {
			continue
		}
		if _, isSecret := secrets.MatchLine(val); isSecret {
			continue
		}
		cleaned = append(cleaned, entry)
	}
	return cleaned
}

func isSensitiveEnvKey(key string) bool {
	up := strings.ToUpper(strings.TrimSpace(key))
	for _, sub := range sensitiveEnvSubstrings {
		if strings.Contains(up, sub) {
			return true
		}
	}
	for _, pref := range sensitiveEnvPrefixes {
		if strings.HasPrefix(up, pref) {
			return true
		}
	}
	return false
}

// RedactSecrets replaces any line triggering Slophound's secret scanner without leaking the secret.
func RedactSecrets(raw string) string {
	norm := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for i, ln := range lines {
		if ruleID, ok := secrets.MatchLine(ln); ok {
			lines[i] = fmt.Sprintf("[REDACTED: potential secret (%s)]", ruleID)
		}
	}
	return strings.Join(lines, "\n")
}

// StripANSI removes terminal ANSI color/cursor escape codes and normalizes CRLF to LF.
func StripANSI(raw string) string {
	noCR := strings.ReplaceAll(raw, "\r\n", "\n")
	noCR = strings.ReplaceAll(noCR, "\r", "\n")
	return ansiEscapeRe.ReplaceAllString(noCR, "")
}
