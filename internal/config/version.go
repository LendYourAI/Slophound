package config

import (
	"fmt"
	"strconv"
	"strings"
)

// Semver represents a parsed Semantic Versioning 2.0.0 tuple (without build metadata).
type Semver struct {
	Major int
	Minor int
	Patch int
	Pre   string
}

// String formats Semver canonically without a leading 'v' prefix.
func (s Semver) String() string {
	base := fmt.Sprintf("%d.%d.%d", s.Major, s.Minor, s.Patch)
	if s.Pre != "" {
		return base + "-" + s.Pre
	}
	return base
}

// ParseSemver parses a semver string (with optional leading 'v') into a Semver.
func ParseSemver(raw string) (Semver, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return Semver{}, fmt.Errorf("empty semver string")
	}

	if before, build, hasBuild := strings.Cut(s, "+"); hasBuild {
		if build == "" || !isValidDotIdentList(build, false) {
			return Semver{}, fmt.Errorf("invalid semver build metadata in %q", raw)
		}
		s = before
	}

	core := s
	pre := ""
	if before, after, hasPre := strings.Cut(s, "-"); hasPre {
		if after == "" || !isValidDotIdentList(after, true) {
			return Semver{}, fmt.Errorf("invalid semver prerelease in %q", raw)
		}
		core = before
		pre = after
	}

	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Semver{}, fmt.Errorf("semver %q must have MAJOR.MINOR.PATCH", raw)
	}

	nums := make([]int, 3)
	for i, p := range parts {
		n, err := parseSemverNum(p)
		if err != nil {
			return Semver{}, fmt.Errorf("invalid semver %q: %w", raw, err)
		}
		nums[i] = n
	}

	return Semver{
		Major: nums[0],
		Minor: nums[1],
		Patch: nums[2],
		Pre:   pre,
	}, nil
}

// CompareSemver returns -1 if a < b, 0 if a == b, and 1 if a > b per SemVer 2.0.0.
func CompareSemver(a, b Semver) int {
	if c := cmpInt(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmpInt(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := cmpInt(a.Patch, b.Patch); c != 0 {
		return c
	}

	if a.Pre == "" && b.Pre == "" {
		return 0
	}
	if a.Pre == "" {
		return 1
	}
	if b.Pre == "" {
		return -1
	}

	ap := strings.Split(a.Pre, ".")
	bp := strings.Split(b.Pre, ".")
	limit := len(ap)
	if len(bp) < limit {
		limit = len(bp)
	}
	for i := 0; i < limit; i++ {
		ai, bi := ap[i], bp[i]
		if ai == bi {
			continue
		}
		aNum := isDigitsOnly(ai)
		bNum := isDigitsOnly(bi)
		switch {
		case aNum && bNum:
			an, _ := strconv.Atoi(ai)
			bn, _ := strconv.Atoi(bi)
			if c := cmpInt(an, bn); c != 0 {
				return c
			}
		case aNum && !bNum:
			return -1
		case !aNum && bNum:
			return 1
		default:
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return cmpInt(len(ap), len(bp))
}

// CheckMinVersion verifies that current satisfies minVersion unless minVersion is empty
// or current is "dev".
func CheckMinVersion(current, minVersion string) error {
	minTrim := strings.TrimSpace(minVersion)
	if minTrim == "" {
		return nil
	}
	curTrim := strings.TrimSpace(current)
	if curTrim == "dev" {
		return nil
	}
	minVer, err := ParseSemver(minTrim)
	if err != nil {
		return fmt.Errorf("invalid min_version %q: %w", minVersion, err)
	}
	curVer, err := ParseSemver(curTrim)
	if err != nil {
		return fmt.Errorf("slophound version %q is invalid semver (requires min_version %s): %w", current, minVer.String(), err)
	}
	if CompareSemver(curVer, minVer) < 0 {
		return fmt.Errorf("slophound version %s is below required min_version %s", curVer.String(), minVer.String())
	}
	return nil
}

func parseSemverNum(part string) (int, error) {
	if !isDigitsOnly(part) {
		return 0, fmt.Errorf("non-numeric version segment %q", part)
	}
	if len(part) > 1 && part[0] == '0' {
		return 0, fmt.Errorf("leading zero in version segment %q", part)
	}
	n, err := strconv.Atoi(part)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid version number %q", part)
	}
	return n, nil
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidDotIdentList(s string, checkNumericLeadingZero bool) bool {
	parts := strings.Split(s, ".")
	for _, p := range parts {
		if p == "" {
			return false
		}
		for i := 0; i < len(p); i++ {
			c := p[i]
			isAlphaNum := (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-'
			if !isAlphaNum {
				return false
			}
		}
		if checkNumericLeadingZero && isDigitsOnly(p) && len(p) > 1 && p[0] == '0' {
			return false
		}
	}
	return true
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}
