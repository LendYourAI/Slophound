package upgrade

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/LendYourAI/slophound/internal/config"
)

const (
	defaultRepo            = "LendYourAI/slophound"
	defaultAPIBaseURL      = "https://api.github.com"
	defaultDownloadBaseURL = "https://github.com"
	defaultHTTPTimeout     = 10 * time.Second
	maxMetadataBytes       = 1024 * 1024
)

var validTagRe = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// Options configures `slophound upgrade` behavior and injectable test hooks.
type Options struct {
	CurrentVersion    string
	TargetVersion     string
	IncludePrerelease bool
	CheckOnly         bool
	Sync            bool
	RepoDir         string
	GOOS            string
	GOARCH          string
	ExecPath        string
	HTTPClient      *http.Client
	APIBaseURL      string
	DownloadBaseURL string
	Repo            string
	Stdout          io.Writer
	Stderr          io.Writer
	RunSync         func(repoDir string, updated bool, execPath string) int
}

// Result summarizes the outcome of Run.
type Result struct {
	CurrentVersion string `json:"current_version"`
	TargetVersion  string `json:"target_version"`
	TargetTag      string `json:"target_tag"`
	UpToDate       bool   `json:"up_to_date"`
	Updated        bool   `json:"updated"`
	ExecPath       string `json:"exec_path,omitempty"`
}

// ValidateVersionSpec checks that a requested version tag is safe and well-formed.
func ValidateVersionSpec(raw string) error {
	v := strings.TrimSpace(raw)
	if v == "" || v == "latest" {
		return nil
	}
	if strings.Contains(v, "/") || strings.Contains(v, `\`) || strings.Contains(v, "..") || !validTagRe.MatchString(v) {
		return fmt.Errorf("invalid version specifier %q", raw)
	}
	if _, err := config.ParseSemver(v); err != nil {
		return fmt.Errorf("invalid version specifier %q: %w", raw, err)
	}
	return nil
}

// CleanupOldBinary removes a regular non-symlink <execPath>.old leftover binary if present.
func CleanupOldBinary(execPath string) {
	p := strings.TrimSpace(execPath)
	if p == "" {
		return
	}
	oldPath := p + ".old"
	info, err := os.Lstat(oldPath)
	if err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
		_ = os.Remove(oldPath)
	}
}

// CleanupSelfOldBinary removes any leftover <exe>.old left behind after a Windows self-upgrade.
func CleanupSelfOldBinary() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	CleanupOldBinary(exe)
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != exe {
		CleanupOldBinary(resolved)
	}
}

// Run resolves the target release, optionally checks/downloads/verifies/replaces the binary,
// and runs sync when requested.
func Run(opts Options) (Result, error) {
	opts = withDefaults(opts)
	if err := ValidateVersionSpec(opts.TargetVersion); err != nil {
		return Result{}, err
	}

	tag, cleanVer, pinned, err := resolveReleaseTag(opts)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		CurrentVersion: opts.CurrentVersion,
		TargetVersion:  cleanVer,
		TargetTag:      tag,
	}

	upToDate := isUpToDate(opts.CurrentVersion, cleanVer, pinned)
	res.UpToDate = upToDate

	if opts.CheckOnly {
		if upToDate {
			fmt.Fprintf(opts.Stdout, "slophound %s is up to date (latest %s)\n", opts.CurrentVersion, cleanVer)
		} else {
			fmt.Fprintf(opts.Stdout, "slophound upgrade available: %s -> %s (%s)\n", opts.CurrentVersion, cleanVer, tag)
		}
		return res, nil
	}

	targetPath, err := resolveExecPath(opts.ExecPath)
	if err != nil {
		return Result{}, err
	}
	res.ExecPath = targetPath

	if upToDate {
		fmt.Fprintf(opts.Stdout, "slophound %s is already up to date (target %s)\n", opts.CurrentVersion, cleanVer)
		if opts.Sync && opts.RunSync != nil {
			if rc := opts.RunSync(opts.RepoDir, false, targetPath); rc != 0 {
				return res, fmt.Errorf("slophound sync failed with exit code %d", rc)
			}
		}
		return res, nil
	}

	assetName, binName, err := platformAssetNames(cleanVer, opts.GOOS, opts.GOARCH)
	if err != nil {
		return Result{}, err
	}

	baseDL := strings.TrimRight(opts.DownloadBaseURL, "/")
	dlPrefix := fmt.Sprintf("%s/%s/releases/download/%s", baseDL, opts.Repo, tag)

	checksumsData, err := httpGetBytes(opts.HTTPClient, dlPrefix+"/checksums.txt", "", maxMetadataBytes)
	if err != nil {
		return Result{}, fmt.Errorf("fetch checksums.txt: %w", err)
	}
	expectedSHA, err := ParseChecksums(checksumsData, assetName)
	if err != nil {
		return Result{}, err
	}

	archiveData, err := httpGetBytes(opts.HTTPClient, dlPrefix+"/"+assetName, "", maxBinaryBytes)
	if err != nil {
		return Result{}, fmt.Errorf("download %s: %w", assetName, err)
	}
	sum := sha256.Sum256(archiveData)
	actualSHA := hex.EncodeToString(sum[:])
	if actualSHA != expectedSHA {
		return Result{}, fmt.Errorf("SHA256 mismatch for %s: expected %s, got %s", assetName, expectedSHA, actualSHA)
	}

	var binBytes []byte
	if strings.HasSuffix(assetName, ".zip") {
		binBytes, err = ExtractBinaryFromZip(archiveData, binName)
	} else {
		binBytes, err = ExtractBinaryFromTarGz(archiveData, binName)
	}
	if err != nil {
		return Result{}, fmt.Errorf("extract %s: %w", assetName, err)
	}

	if err := swapBinaryAtomic(targetPath, binBytes, opts.GOOS); err != nil {
		return Result{}, err
	}
	res.Updated = true
	fmt.Fprintf(opts.Stdout, "Upgraded slophound %s -> %s (%s)\n", opts.CurrentVersion, cleanVer, targetPath)

	if opts.Sync && opts.RunSync != nil {
		if rc := opts.RunSync(opts.RepoDir, true, targetPath); rc != 0 {
			return res, fmt.Errorf("slophound sync failed with exit code %d", rc)
		}
	}
	return res, nil
}

func withDefaults(opts Options) Options {
	if strings.TrimSpace(opts.TargetVersion) == "" {
		opts.TargetVersion = "latest"
	}
	if strings.TrimSpace(opts.RepoDir) == "" {
		opts.RepoDir = "."
	}
	if strings.TrimSpace(opts.GOOS) == "" {
		opts.GOOS = runtime.GOOS
	}
	if strings.TrimSpace(opts.GOARCH) == "" {
		opts.GOARCH = runtime.GOARCH
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	if strings.TrimSpace(opts.APIBaseURL) == "" {
		opts.APIBaseURL = defaultAPIBaseURL
	}
	if strings.TrimSpace(opts.DownloadBaseURL) == "" {
		opts.DownloadBaseURL = defaultDownloadBaseURL
	}
	if strings.TrimSpace(opts.Repo) == "" {
		opts.Repo = defaultRepo
	}
	if opts.Stdout == nil {
		opts.Stdout = io.Discard
	}
	if opts.Stderr == nil {
		opts.Stderr = io.Discard
	}
	return opts
}

func resolveReleaseTag(opts Options) (tag string, cleanVer string, pinned bool, err error) {
	req := strings.TrimSpace(opts.TargetVersion)
	if req != "" && req != "latest" {
		sv, parseErr := config.ParseSemver(req)
		if parseErr != nil {
			return "", "", false, parseErr
		}
		clean := sv.String()
		return "v" + clean, clean, true, nil
	}

	baseAPI := strings.TrimRight(opts.APIBaseURL, "/")
	if opts.IncludePrerelease {
		return resolvePrereleaseTag(opts.HTTPClient, baseAPI, opts.Repo)
	}

	apiURL := fmt.Sprintf("%s/repos/%s/releases/latest", baseAPI, opts.Repo)
	raw, err := httpGetBytes(opts.HTTPClient, apiURL, "application/vnd.github+json", maxMetadataBytes)
	if err != nil {
		return "", "", false, fmt.Errorf("query latest release: %w", err)
	}
	var payload struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", "", false, fmt.Errorf("parse latest release response: %w", err)
	}
	if err := ValidateVersionSpec(payload.TagName); err != nil || strings.TrimSpace(payload.TagName) == "" {
		return "", "", false, fmt.Errorf("invalid tag_name %q in latest release response", payload.TagName)
	}
	sv, err := config.ParseSemver(payload.TagName)
	if err != nil {
		return "", "", false, fmt.Errorf("parse tag_name %q: %w", payload.TagName, err)
	}
	clean := sv.String()
	return payload.TagName, clean, false, nil
}

func resolvePrereleaseTag(client *http.Client, baseAPI, repo string) (tag string, cleanVer string, pinned bool, err error) {
	apiURL := fmt.Sprintf("%s/repos/%s/releases?per_page=20", baseAPI, repo)
	raw, err := httpGetBytes(client, apiURL, "application/vnd.github+json", maxMetadataBytes)
	if err != nil {
		return "", "", false, fmt.Errorf("query releases: %w", err)
	}
	var releases []struct {
		TagName string `json:"tag_name"`
		Draft   bool   `json:"draft"`
	}
	if err := json.Unmarshal(raw, &releases); err != nil {
		return "", "", false, fmt.Errorf("parse releases response: %w", err)
	}

	bestTag := ""
	var bestSV config.Semver
	found := false
	for _, rel := range releases {
		if rel.Draft {
			continue
		}
		candidate := strings.TrimSpace(rel.TagName)
		if candidate == "" || ValidateVersionSpec(candidate) != nil {
			continue
		}
		sv, parseErr := config.ParseSemver(candidate)
		if parseErr != nil {
			continue
		}
		if !found || config.CompareSemver(sv, bestSV) > 0 {
			bestTag = candidate
			bestSV = sv
			found = true
		}
	}
	if !found {
		return "", "", false, fmt.Errorf("no valid non-draft releases found")
	}
	return bestTag, bestSV.String(), false, nil
}

func isUpToDate(current, targetClean string, pinned bool) bool {
	cur := strings.TrimSpace(current)
	if cur == "" || cur == "dev" {
		return false
	}
	curVer, err1 := config.ParseSemver(cur)
	tgtVer, err2 := config.ParseSemver(targetClean)
	if err1 != nil || err2 != nil {
		return strings.TrimPrefix(cur, "v") == targetClean
	}
	cmp := config.CompareSemver(curVer, tgtVer)
	if pinned {
		return cmp == 0
	}
	return cmp >= 0
}

func platformAssetNames(cleanVer, goos, goarch string) (assetName, binName string, err error) {
	switch goos {
	case "linux", "darwin":
		if goarch != "amd64" && goarch != "arm64" {
			return "", "", fmt.Errorf("unsupported architecture %s/%s", goos, goarch)
		}
		return fmt.Sprintf("slophound_%s_%s_%s.tar.gz", cleanVer, goos, goarch), "slophound", nil
	case "windows":
		if goarch != "amd64" && goarch != "arm64" {
			return "", "", fmt.Errorf("unsupported architecture %s/%s", goos, goarch)
		}
		return fmt.Sprintf("slophound_%s_windows_%s.zip", cleanVer, goarch), "slophound.exe", nil
	default:
		return "", "", fmt.Errorf("unsupported operating system %q", goos)
	}
}

func resolveExecPath(explicit string) (string, error) {
	p := strings.TrimSpace(explicit)
	if p == "" {
		exe, err := os.Executable()
		if err != nil {
			return "", fmt.Errorf("locate current executable: %w", err)
		}
		p = exe
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return p, nil
}

func httpGetBytes(client *http.Client, url, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "slophound-upgrade")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d from %s", resp.StatusCode, url)
	}
	return readBounded(resp.Body, limit)
}

func swapBinaryAtomic(targetPath string, binBytes []byte, goos string) error {
	dir := filepath.Dir(targetPath)
	tmpFile, err := os.CreateTemp(dir, ".slophound-upgrade-*")
	if err != nil {
		return fmt.Errorf("create temp binary in %s: %w", dir, err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(binBytes); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp binary: %w", err)
	}
	if goos != "windows" {
		if err := tmpFile.Chmod(0o755); err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("chmod temp binary: %w", err)
		}
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp binary: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp binary: %w", err)
	}

	if goos == "windows" {
		oldPath := targetPath + ".old"
		if _, statErr := os.Stat(targetPath); statErr == nil {
			_ = os.Remove(oldPath)
			if err := os.Rename(targetPath, oldPath); err != nil {
				return fmt.Errorf("rename current binary to .old: %w", err)
			}
			if err := os.Rename(tmpPath, targetPath); err != nil {
				_ = os.Rename(oldPath, targetPath)
				return fmt.Errorf("replace binary: %w", err)
			}
			cleanupTmp = false
			_ = os.Remove(oldPath)
			return nil
		} else if !os.IsNotExist(statErr) {
			return fmt.Errorf("stat target binary: %w", statErr)
		}
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("replace binary: %w", err)
	}
	cleanupTmp = false
	return nil
}
