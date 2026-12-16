package gitdiff

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type stackedCandidate struct {
	shortRef string
	isOrigin bool
	dist     int
}

func buildRangeSpec(repoDir, baseRef, headRef string) (string, error) {
	if err := validateRefArg(baseRef, "base"); err != nil {
		return "", err
	}
	if err := validateRefArg(headRef, "head"); err != nil {
		return "", err
	}
	expr := baseRef + ".." + headRef
	if _, err := runGit(repoDir, "merge-base", "--", baseRef, headRef); err == nil {
		expr = baseRef + "..." + headRef
	}
	if err := validateRefArg(expr, "range"); err != nil {
		return "", err
	}
	return expr, nil
}

func resolveAutoDiffSpec(repoDir, headRef string) ([]string, string, string, error) {
	explicitHead := headRef != ""
	headTarget := ""
	if explicitHead {
		if err := validateRefArg(headRef, "--head"); err != nil {
			return nil, "", "", err
		}
		if !gitRefExists(repoDir, headRef+"^{commit}") {
			return nil, "", "", fmt.Errorf("gitdiff: invalid --head ref: %s", headRef)
		}
		headTarget = headRef
	} else if _, ok := gitRevParse(repoDir, "HEAD^{commit}"); ok {
		headTarget = "HEAD"
	}

	// Priority 1: explicit SLOPHOUND_BASE environment override (fail closed if invalid).
	if envBase := strings.TrimSpace(os.Getenv("SLOPHOUND_BASE")); envBase != "" {
		if err := validateRefArg(envBase, "SLOPHOUND_BASE"); err != nil {
			return nil, "", "", err
		}
		if !gitRefExists(repoDir, envBase+"^{commit}") {
			return nil, "", "", fmt.Errorf("gitdiff: invalid SLOPHOUND_BASE ref: %s", envBase)
		}
		if headTarget == "" {
			return nil, "", "", fmt.Errorf("gitdiff: invalid --head ref: HEAD")
		}
		expr, err := buildRangeSpec(repoDir, envBase, headTarget)
		if err != nil {
			return nil, "", "", err
		}
		return []string{expr}, headTarget, "range:" + expr, nil
	}

	if headTarget == "" {
		return []string{"--cached"}, "", "staged", nil
	}

	headSHA, ok := gitRevParse(repoDir, headTarget+"^{commit}")
	if !ok {
		return nil, "", "", fmt.Errorf("gitdiff: invalid --head ref: %s", headTarget)
	}

	curBranch := resolveCurrentBranch(repoDir, headTarget)

	// Priority 2: explicit git branch config or cross-branch upstream parent.
	if curBranch != "" {
		expr, err := resolveExplicitBranchBase(repoDir, curBranch, headTarget)
		if err != nil {
			return nil, "", "", err
		}
		if expr != "" {
			return []string{expr}, headTarget, "range:" + expr, nil
		}
	}

	// Priority 3: automatic nearest-ancestor stacked branch detection.
	trunkRef, trunkSHA, originHeadRef := resolveTrunkRef(repoDir)
	trunkShort := strings.TrimPrefix(trunkRef, "origin/")
	isTrunkBranch := curBranch != "" && (curBranch == "main" || curBranch == "master" ||
		(trunkShort != "" && curBranch == trunkShort) || (trunkRef != "" && curBranch == trunkRef))

	if !isTrunkBranch && (trunkSHA == "" || headSHA != trunkSHA) {
		if expr := resolveNearestStackedBase(repoDir, curBranch, headTarget, headSHA, trunkRef, trunkSHA, trunkShort); expr != "" {
			return []string{expr}, headTarget, "range:" + expr, nil
		}
	}

	// Priority 4: trunk fallback.
	return resolveTrunkFallback(repoDir, headTarget, headSHA, explicitHead, originHeadRef)
}

func resolveCurrentBranch(repoDir, headTarget string) string {
	if headTarget == "HEAD" {
		out, err := runGit(repoDir, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return ""
		}
		b := strings.TrimSpace(string(out))
		if b == "" || b == "HEAD" || validateRefArg(b, "HEAD") != nil {
			return ""
		}
		return b
	}
	trimmed := strings.TrimPrefix(headTarget, "refs/heads/")
	if validateRefArg(trimmed, "--head") == nil && gitRefExists(repoDir, "refs/heads/"+trimmed+"^{commit}") {
		return trimmed
	}
	return ""
}

func resolveExplicitBranchBase(repoDir, curBranch, headTarget string) (string, error) {
	for _, key := range []string{"slophound-base", "gh-merge-base"} {
		cfgKey := "branch." + curBranch + "." + key
		out, err := runGit(repoDir, "config", "--get", "--", cfgKey)
		if err != nil {
			continue
		}
		val := strings.TrimSpace(string(out))
		if val == "" {
			continue
		}
		if err := validateRefArg(val, cfgKey); err != nil {
			return "", err
		}
		if cand := resolveMergeBaseCandidate(repoDir, val, headTarget); cand != "" {
			expr, bErr := buildRangeSpec(repoDir, cand, headTarget)
			if bErr != nil {
				return "", bErr
			}
			return expr, nil
		}
	}

	upQuery := "@{upstream}"
	if headTarget != "HEAD" {
		upQuery = curBranch + "@{upstream}"
	}
	if err := validateRefArg(upQuery, "upstream-query"); err != nil {
		return "", err
	}
	out, err := runGit(repoDir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", upQuery)
	if err != nil {
		return "", nil
	}
	up := strings.TrimSpace(string(out))
	if up == "" {
		return "", nil
	}
	if err := validateRefArg(up, "@{upstream}"); err != nil {
		return "", err
	}
	if stripUpstreamRemote(repoDir, curBranch, up) == curBranch {
		return "", nil
	}
	if cand := resolveMergeBaseCandidate(repoDir, up, headTarget); cand != "" {
		expr, bErr := buildRangeSpec(repoDir, cand, headTarget)
		if bErr != nil {
			return "", bErr
		}
		return expr, nil
	}
	return "", nil
}

func stripUpstreamRemote(repoDir, curBranch, upstream string) string {
	remoteOut, err := runGit(repoDir, "config", "--get", "--", "branch."+curBranch+".remote")
	remoteName := ""
	if err == nil {
		remoteName = strings.TrimSpace(string(remoteOut))
	}
	if remoteName == "." {
		return upstream
	}
	if remoteName != "" && strings.HasPrefix(upstream, remoteName+"/") {
		return strings.TrimPrefix(upstream, remoteName+"/")
	}
	if idx := strings.IndexByte(upstream, '/'); idx >= 0 {
		return upstream[idx+1:]
	}
	return upstream
}

func resolveMergeBaseCandidate(repoDir, raw, headTarget string) string {
	if gitRefExists(repoDir, raw+"^{commit}") {
		if _, err := runGit(repoDir, "merge-base", "--", raw, headTarget); err == nil {
			return raw
		}
	}
	if !strings.Contains(raw, "/") {
		originCand := "origin/" + raw
		if gitRefExists(repoDir, originCand+"^{commit}") {
			if _, err := runGit(repoDir, "merge-base", "--", originCand, headTarget); err == nil {
				return originCand
			}
		}
	}
	return ""
}

func resolveTrunkRef(repoDir string) (trunkRef, trunkSHA, originHeadRef string) {
	if out, err := runGit(repoDir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		sym := strings.TrimSpace(string(out))
		if sym != "" && validateRefArg(sym, "origin/HEAD") == nil {
			if sha, ok := gitRevParse(repoDir, sym+"^{commit}"); ok {
				originHeadRef = sym
				return sym, sha, sym
			}
		}
	}
	for _, cand := range []string{"origin/main", "main", "origin/master", "master"} {
		if sha, ok := gitRevParse(repoDir, cand+"^{commit}"); ok {
			return cand, sha, originHeadRef
		}
	}
	return "", "", originHeadRef
}

func resolveNearestStackedBase(repoDir, curBranch, headTarget, headSHA, trunkRef, trunkSHA, trunkShort string) string {
	if !isHexSHA(headSHA) {
		return ""
	}
	out, err := runGit(repoDir, "for-each-ref", "--merged="+headTarget, "--format=%(refname)", "refs/remotes/origin", "refs/heads")
	if err != nil {
		return ""
	}

	var best stackedCandidate
	hasBest := false

	for _, rawLine := range strings.Split(string(out), "\n") {
		fullRef := strings.TrimSpace(rawLine)
		shortRef, isOrigin, ok := parseStackedRefName(fullRef)
		if !ok || shouldSkipStackedRef(shortRef, curBranch, headTarget, trunkRef, trunkShort) {
			continue
		}
		candSHA, exists := gitRevParse(repoDir, fullRef+"^{commit}")
		if !exists || !isHexSHA(candSHA) || candSHA == headSHA || (trunkSHA != "" && candSHA == trunkSHA) {
			continue
		}
		if trunkSHA != "" {
			// Skip branches already merged into trunk (handles advancing main without dropping unmerged parent stacks).
			if _, ancErr := runGit(repoDir, "merge-base", "--is-ancestor", "--", candSHA, trunkSHA); ancErr == nil {
				continue
			}
		}
		distOut, distErr := runGit(repoDir, "rev-list", "--count", candSHA+".."+headSHA, "--")
		if distErr != nil {
			continue
		}
		dist, convErr := strconv.Atoi(strings.TrimSpace(string(distOut)))
		if convErr != nil || dist <= 0 {
			continue
		}

		cand := stackedCandidate{shortRef: shortRef, isOrigin: isOrigin, dist: dist}
		if !hasBest || isBetterStackedCandidate(cand, best) {
			best = cand
			hasBest = true
		}
	}

	if !hasBest {
		return ""
	}
	expr, err := buildRangeSpec(repoDir, best.shortRef, headTarget)
	if err != nil {
		return ""
	}
	return expr
}

func parseStackedRefName(fullRef string) (shortRef string, isOrigin bool, ok bool) {
	if fullRef == "" || fullRef == "refs/remotes/origin" || fullRef == "refs/remotes/origin/HEAD" {
		return "", false, false
	}
	if validateRefArg(fullRef, "stacked-ref") != nil {
		return "", false, false
	}
	if strings.HasPrefix(fullRef, "refs/remotes/origin/") {
		short := "origin/" + strings.TrimPrefix(fullRef, "refs/remotes/origin/")
		if validateRefArg(short, "stacked-base") != nil {
			return "", false, false
		}
		return short, true, true
	}
	if strings.HasPrefix(fullRef, "refs/heads/") {
		short := strings.TrimPrefix(fullRef, "refs/heads/")
		if validateRefArg(short, "stacked-base") != nil {
			return "", false, false
		}
		return short, false, true
	}
	return "", false, false
}

func shouldSkipStackedRef(shortRef, curBranch, headTarget, trunkRef, trunkShort string) bool {
	if shortRef == "" || shortRef == "origin" || shortRef == "origin/HEAD" || shortRef == headTarget {
		return true
	}
	if curBranch != "" && (shortRef == curBranch || shortRef == "origin/"+curBranch) {
		return true
	}
	if trunkRef != "" && shortRef == trunkRef {
		return true
	}
	if trunkShort != "" && (shortRef == trunkShort || shortRef == "origin/"+trunkShort) {
		return true
	}
	return false
}

func isBetterStackedCandidate(a, b stackedCandidate) bool {
	if a.dist != b.dist {
		return a.dist < b.dist
	}
	if a.isOrigin != b.isOrigin {
		return a.isOrigin
	}
	return a.shortRef < b.shortRef
}

func resolveTrunkFallback(repoDir, headTarget, headSHA string, explicitHead bool, originHeadRef string) ([]string, string, string, error) {
	rawCandidates := make([]string, 0, 5)
	if originHeadRef != "" && validateRefArg(originHeadRef, "origin/HEAD") == nil {
		rawCandidates = append(rawCandidates, originHeadRef)
	}
	rawCandidates = append(rawCandidates, "origin/main", "main", "origin/master", "master")

	seen := make(map[string]bool, len(rawCandidates))
	candidates := make([]string, 0, len(rawCandidates))
	for _, c := range rawCandidates {
		if !seen[c] {
			seen[c] = true
			candidates = append(candidates, c)
		}
	}

	for _, cand := range candidates {
		baseSHA, exists := gitRevParse(repoDir, cand+"^{commit}")
		if !exists {
			continue
		}
		if !explicitHead && baseSHA == headSHA {
			continue
		}
		if _, mbErr := runGit(repoDir, "merge-base", "--", cand, headTarget); mbErr == nil {
			expr, err := buildRangeSpec(repoDir, cand, headTarget)
			if err != nil {
				return nil, "", "", err
			}
			return []string{expr}, headTarget, "range:" + expr, nil
		}
		if explicitHead {
			expr, err := buildRangeSpec(repoDir, cand, headTarget)
			if err != nil {
				return nil, "", "", err
			}
			return []string{expr}, headTarget, "range:" + expr, nil
		}
	}

	if explicitHead {
		return nil, "", "", fmt.Errorf("gitdiff: unable to infer --base ref (no origin/main or main)")
	}
	return []string{"HEAD"}, "", "worktree:HEAD", nil
}

func isHexSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
