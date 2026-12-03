package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
)

type manifestVersionHeader struct {
	SlophoundVersion string `json:"slophound_version"`
}

func checkMinVersionFinding(version string, cfg config.Config) *Finding {
	if strings.TrimSpace(cfg.MinVersion) == "" {
		return nil
	}
	if err := config.CheckMinVersion(version, cfg.MinVersion); err != nil {
		return &Finding{
			RuleID:   "min-version",
			Severity: "error",
			Path:     ".slophound.json",
			Message:  fmt.Sprintf("%v; run `slophound upgrade`", err),
		}
	}
	return nil
}

func evaluateDoctorMinVersion(version string, cfg config.Config) (DoctorCheck, bool, bool) {
	if strings.TrimSpace(cfg.MinVersion) == "" {
		return DoctorCheck{}, false, false
	}
	if strings.TrimSpace(version) == "dev" {
		return DoctorCheck{
			Name:   "min_version",
			Status: "ok",
			Detail: fmt.Sprintf("dev build bypasses min_version=%s", cfg.MinVersion),
		}, true, false
	}
	if err := config.CheckMinVersion(version, cfg.MinVersion); err != nil {
		return DoctorCheck{
			Name:   "min_version",
			Status: "fail",
			Detail: err.Error(),
			Hint:   fmt.Sprintf("Run `slophound upgrade` to update to at least %s", cfg.MinVersion),
		}, true, true
	}
	return DoctorCheck{
		Name:   "min_version",
		Status: "ok",
		Detail: fmt.Sprintf("slophound %s satisfies min_version=%s", version, cfg.MinVersion),
	}, true, false
}

func evaluateDoctorManifestDrift(repoDir, version string) (DoctorCheck, bool) {
	agentsDir := filepath.Join(repoDir, ".agents")
	agentsInfo, err := os.Lstat(agentsDir)
	if os.IsNotExist(err) {
		return DoctorCheck{}, false
	}
	if err != nil {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: fmt.Sprintf("inspect .agents: %v", err),
			Hint:   "Ensure .agents is a regular directory and run `slophound sync`",
		}, true
	}
	if agentsInfo.Mode()&os.ModeSymlink != 0 || !agentsInfo.IsDir() {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: ".agents is not a regular directory; skipping manifest check",
			Hint:   "Replace .agents with a regular directory and run `slophound sync`",
		}, true
	}

	manPath := filepath.Join(agentsDir, ".slophound-manifest.json")
	info, err := os.Lstat(manPath)
	if os.IsNotExist(err) {
		return DoctorCheck{}, false
	}
	if err != nil {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: fmt.Sprintf("inspect .agents/.slophound-manifest.json: %v", err),
			Hint:   "Run `slophound sync` to regenerate .agents/.slophound-manifest.json",
		}, true
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: ".agents/.slophound-manifest.json is not a regular file",
			Hint:   "Run `slophound sync` to regenerate .agents/.slophound-manifest.json",
		}, true
	}

	raw, err := os.ReadFile(manPath)
	if err != nil {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: fmt.Sprintf("read .agents/.slophound-manifest.json: %v", err),
			Hint:   "Run `slophound sync` to regenerate .agents/.slophound-manifest.json",
		}, true
	}
	var man manifestVersionHeader
	if err := json.Unmarshal(raw, &man); err != nil {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: fmt.Sprintf("invalid .agents/.slophound-manifest.json: %v", err),
			Hint:   "Run `slophound sync` to repair .agents/.slophound-manifest.json",
		}, true
	}

	if strings.TrimSpace(version) == "dev" {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "ok",
			Detail: fmt.Sprintf("dev build (manifest slophound_version=%s)", strings.TrimSpace(man.SlophoundVersion)),
		}, true
	}

	manVer := strings.TrimPrefix(strings.TrimSpace(man.SlophoundVersion), "v")
	curVer := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if manVer == "" || manVer != curVer {
		return DoctorCheck{
			Name:   "manifest_drift",
			Status: "warn",
			Detail: fmt.Sprintf(".agents/.slophound-manifest.json slophound_version=%q mismatches current slophound %s", man.SlophoundVersion, version),
			Hint:   "Run `slophound sync` to update managed skills and templates",
		}, true
	}

	return DoctorCheck{
		Name:   "manifest_drift",
		Status: "ok",
		Detail: fmt.Sprintf(".agents/.slophound-manifest.json matches slophound %s", version),
	}, true
}
