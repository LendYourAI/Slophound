package board

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ParseRef parses an issue or PR reference in any of these formats:
//   - "42"
//   - "#42"
//   - "owner/repo#42"
//   - "https://github.com/owner/repo/pull/42"
//   - "https://github.com/owner/repo/issues/42"
//
// If flagRepo is non-empty and conflicts with the repository embedded in raw,
// ParseRef returns an error.
func ParseRef(raw, flagRepo string) (num int, resolvedRepo string, err error) {
	trimmed := strings.TrimSpace(raw)
	flagRepo = strings.TrimSpace(flagRepo)
	if flagRepo != "" {
		flagRepo, err = validateOwnerRepo(flagRepo)
		if err != nil {
			return 0, "", err
		}
	}
	if trimmed == "" {
		return 0, "", errors.New("issue/PR reference is required (expected <N>, #<N>, <owner/repo>#<N>, or GitHub URL)")
	}

	var refRepo string
	switch {
	case strings.Contains(trimmed, "://"):
		refRepo, num, err = parseGitHubRefURL(trimmed)
		if err != nil {
			return 0, "", err
		}
	case strings.Contains(trimmed, "#") && !strings.HasPrefix(trimmed, "#"):
		parts := strings.SplitN(trimmed, "#", 2)
		refRepo, err = validateOwnerRepo(parts[0])
		if err != nil {
			return 0, "", fmt.Errorf("invalid reference %q: %w", trimmed, err)
		}
		num, err = parsePosInt(parts[1])
		if err != nil {
			return 0, "", fmt.Errorf("invalid reference number in %q: must be a positive integer", trimmed)
		}
	default:
		num, err = parsePosInt(strings.TrimPrefix(trimmed, "#"))
		if err != nil {
			return 0, "", fmt.Errorf("invalid issue/PR reference %q: must be a positive integer or GitHub ref", trimmed)
		}
	}

	if refRepo != "" {
		if flagRepo != "" {
			if !strings.EqualFold(refRepo, flagRepo) {
				return 0, "", fmt.Errorf("repository mismatch: ref specifies %q but --repo is %q", refRepo, flagRepo)
			}
			return num, flagRepo, nil
		}
		return num, refRepo, nil
	}
	return num, flagRepo, nil
}

func parseGitHubRefURL(rawURL string) (string, int, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: %w", rawURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: unsupported scheme %q", rawURL, u.Scheme)
	}
	if !strings.EqualFold(u.Hostname(), "github.com") {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: host must be github.com", rawURL)
	}
	if u.Port() != "" {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: unexpected port", rawURL)
	}
	cleanPath := strings.Trim(u.Path, "/")
	parts := strings.Split(cleanPath, "/")
	if len(parts) != 4 || (parts[2] != "pull" && parts[2] != "issues") {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: expected https://github.com/<owner>/<repo>/(pull|issues)/<N>", rawURL)
	}
	repo, err := validateOwnerRepo(parts[0] + "/" + parts[1])
	if err != nil {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: %w", rawURL, err)
	}
	num, err := parsePosInt(parts[3])
	if err != nil {
		return "", 0, fmt.Errorf("invalid GitHub URL %q: number must be a positive integer", rawURL)
	}
	return repo, num, nil
}

func validateOwnerRepo(repo string) (string, error) {
	r := strings.TrimSpace(repo)
	if strings.HasPrefix(r, "-") || strings.ContainsAny(r, " \t\r\n?#") || strings.Count(r, "/") != 1 {
		return "", fmt.Errorf("invalid --repo value (expected owner/repo): %s", repo)
	}
	parts := strings.SplitN(r, "/", 2)
	if parts[0] == "" || parts[1] == "" || parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
		return "", fmt.Errorf("invalid --repo value (expected owner/repo): %s", repo)
	}
	return r, nil
}
