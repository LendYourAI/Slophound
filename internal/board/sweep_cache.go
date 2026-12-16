package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/contract"
	"github.com/LendYourAI/slophound/internal/fspath"
)

const (
	// SweepCacheVersion is the schema version for .slophound/last-sweep.json.
	SweepCacheVersion = 1
	// LastSweepRelPath is the repository-relative path for sweep cooldown state.
	LastSweepRelPath = ".slophound/last-sweep.json"
	// DefaultPreClaimSweepCooldown is the default cooldown between automatic pre-claim sweeps.
	DefaultPreClaimSweepCooldown = 5 * time.Minute
)

// SweepCache records the timestamp of the last completed sweep for rate-limit-safe cooldowns.
type SweepCache struct {
	Version     int    `json:"version"`
	Repo        string `json:"repo,omitempty"`
	LastSweepAt string `json:"last_sweep_at"`
}

// LoadSweepCache reads <repoDir>/.slophound/last-sweep.json with symlink confinement.
func LoadSweepCache(repoDir string) (SweepCache, bool, error) {
	_, filePath, err := resolveSweepCachePaths(repoDir, false)
	if err != nil {
		if os.IsNotExist(err) {
			return SweepCache{}, false, nil
		}
		return SweepCache{}, false, err
	}
	if _, statErr := os.Lstat(filePath); statErr != nil {
		if os.IsNotExist(statErr) {
			return SweepCache{}, false, nil
		}
		return SweepCache{}, false, statErr
	}

	raw, err := os.ReadFile(filePath)
	if err != nil {
		return SweepCache{}, false, fmt.Errorf("read %s: %w", LastSweepRelPath, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return SweepCache{}, false, nil
	}
	var cache SweepCache
	if err := json.Unmarshal(raw, &cache); err != nil {
		return SweepCache{}, false, fmt.Errorf("invalid %s: %w", LastSweepRelPath, err)
	}
	return cache, true, nil
}

// SaveSweepCache atomically writes the latest sweep timestamp to <repoDir>/.slophound/last-sweep.json.
func SaveSweepCache(repoDir, repo string, now time.Time) error {
	_, filePath, err := resolveSweepCachePaths(repoDir, true)
	if err != nil {
		return err
	}
	payload := SweepCache{
		Version:     SweepCacheVersion,
		Repo:        strings.TrimSpace(repo),
		LastSweepAt: now.UTC().Format(time.RFC3339),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", LastSweepRelPath, err)
	}
	data = append(data, '\n')
	return contract.WriteFileAtomic(filePath, data, 0o644)
}

// ShouldSkipSweepCooldown returns true when now is within cooldown of the cached last sweep for repo.
func ShouldSkipSweepCooldown(repoDir, repo string, now time.Time, cooldown time.Duration) (bool, error) {
	if cooldown <= 0 {
		return false, nil
	}
	cache, found, err := LoadSweepCache(repoDir)
	if err != nil {
		return false, err
	}
	if !found {
		return false, nil
	}
	if repo != "" && cache.Repo != "" && !strings.EqualFold(cache.Repo, repo) {
		return false, nil
	}
	lastAt, ok := parseISO8601(cache.LastSweepAt)
	if !ok {
		return false, nil
	}
	if !now.Before(lastAt) && now.Sub(lastAt) < cooldown {
		return true, nil
	}
	return false, nil
}

func resolveSweepCachePaths(repoDir string, createDir bool) (string, string, error) {
	dir := strings.TrimSpace(repoDir)
	if dir == "" {
		dir = "."
	}
	rootInfo, err := os.Lstat(dir)
	if err != nil {
		return "", "", fmt.Errorf("stat repo dir %s: %w", dir, err)
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink repo directory: %s", dir)
	}
	if !rootInfo.IsDir() {
		return "", "", fmt.Errorf("repo path is not a directory: %s", dir)
	}
	rootReal, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", "", fmt.Errorf("resolve repo dir %s: %w", dir, err)
	}

	slopDir := filepath.Join(dir, ".slophound")
	info, err := os.Lstat(slopDir)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", "", fmt.Errorf("stat %s: %w", slopDir, err)
		}
		if !createDir {
			return "", "", err
		}
		if mkErr := os.MkdirAll(slopDir, 0o755); mkErr != nil {
			return "", "", fmt.Errorf("create %s: %w", slopDir, mkErr)
		}
		info, err = os.Lstat(slopDir)
		if err != nil {
			return "", "", fmt.Errorf("stat %s: %w", slopDir, err)
		}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", "", fmt.Errorf("refusing symlink directory: %s", slopDir)
	}
	if !info.IsDir() {
		return "", "", fmt.Errorf("%s is not a directory", slopDir)
	}
	slopReal, err := filepath.EvalSymlinks(slopDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve %s: %w", slopDir, err)
	}
	if !fspath.IsWithinRoot(rootReal, slopReal) {
		return "", "", fmt.Errorf("%s resolves outside repository root", slopDir)
	}

	filePath := filepath.Join(slopDir, "last-sweep.json")
	if fInfo, fErr := os.Lstat(filePath); fErr == nil {
		if fInfo.Mode()&os.ModeSymlink != 0 {
			return "", "", fmt.Errorf("refusing symlink file: %s", LastSweepRelPath)
		}
		if fInfo.IsDir() {
			return "", "", fmt.Errorf("%s is a directory", LastSweepRelPath)
		}
		fileReal, evalErr := filepath.EvalSymlinks(filePath)
		if evalErr != nil {
			return "", "", fmt.Errorf("resolve %s: %w", LastSweepRelPath, evalErr)
		}
		if !fspath.IsWithinRoot(rootReal, fileReal) {
			return "", "", fmt.Errorf("%s resolves outside repository root", LastSweepRelPath)
		}
	} else if !os.IsNotExist(fErr) {
		return "", "", fmt.Errorf("stat %s: %w", LastSweepRelPath, fErr)
	}
	return slopDir, filePath, nil
}

// filterStaleIssuesByComments evaluates comment heartbeats first and returns only active issue numbers
// whose latest heartbeat comment is missing or older than their TTL (avoiding branch API calls for fresh claims).
func filterStaleIssuesByComments(
	now time.Time,
	inProgTTL, pausedTTL int,
	inProg, paused []Issue,
) map[int]bool {
	type candidate struct {
		ttlHours int
		issue    Issue
	}
	byNum := make(map[int]candidate)
	for _, iss := range inProg {
		if iss.Number > 0 {
			byNum[iss.Number] = candidate{ttlHours: inProgTTL, issue: iss}
		}
	}
	for _, iss := range paused {
		if iss.Number > 0 {
			if _, exists := byNum[iss.Number]; !exists {
				byNum[iss.Number] = candidate{ttlHours: pausedTTL, issue: iss}
			}
		}
	}

	stale := make(map[int]bool)
	for num, entry := range byNum {
		var latest *time.Time
		for _, c := range entry.issue.Comments {
			if !isHeartbeatComment(c.Body) {
				continue
			}
			dt, ok := parseISO8601(c.CreatedAt)
			if !ok {
				continue
			}
			if latest == nil || dt.After(*latest) {
				dtCopy := dt
				latest = &dtCopy
			}
		}
		if latest == nil || now.Sub(*latest) > time.Duration(entry.ttlHours)*time.Hour {
			stale[num] = true
		}
	}
	return stale
}
