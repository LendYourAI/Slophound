package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func repoRootForDistTests(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at %s: %v", root, err)
	}
	return root
}

func readRepoFileForDistTests(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func TestVersionIsLinkerOverridable(t *testing.T) {
	root := repoRootForDistTests(t)
	cliSrc := readRepoFileForDistTests(t, root, "internal/cli/cli.go")
	if !strings.Contains(cliSrc, "var Version = ") {
		t.Fatalf("internal/cli/cli.go must declare `var Version = ...` so -ldflags -X works")
	}

	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	outBin := filepath.Join(t.TempDir(), "slophound"+ext)
	cmd := exec.Command("go", "build", "-ldflags", "-X github.com/LendYourAI/slophound/internal/cli.Version=9.9.9-test", "-o", outBin, "./cmd/slophound")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build with -ldflags failed: %v\n%s", err, string(out))
	}

	verCmd := exec.Command(outBin, "--version")
	out, err := verCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slophound --version failed: %v\n%s", err, string(out))
	}
	want := "slophound 9.9.9-test"
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("--version = %q, want %q", strings.TrimSpace(string(out)), want)
	}
}

func TestWorkflowsAndActionSafetyInvariants(t *testing.T) {
	root := repoRootForDistTests(t)

	shaPinRe := regexp.MustCompile(`@[0-9a-f]{40}(\s|$|#)`)
	exprRe := regexp.MustCompile(`\$\{\{`)
	cronTriggerRe := regexp.MustCompile(`(?m)^\s*(schedule|cron)\s*:`)

	yamlFiles := []string{
		"action.yml",
		".github/workflows/check.yml",
		".github/workflows/release.yml",
	}

	for _, rel := range yamlFiles {
		content := readRepoFileForDistTests(t, root, rel)

		// LF line endings invariant.
		if strings.Contains(content, "\r") {
			t.Errorf("%s contains CR (\\r) characters; must use LF line endings", rel)
		}

		// I2: Zero cron/schedule triggers.
		if cronTriggerRe.MatchString(content) {
			t.Errorf("%s must not define schedule/cron triggers (I2)", rel)
		}

		lines := strings.Split(content, "\n")
		inRunBlock := false
		runIndent := 0
		for idx, rawLine := range lines {
			lineNum := idx + 1
			trimmed := strings.TrimSpace(rawLine)
			indent := len(rawLine) - len(strings.TrimLeft(rawLine, " "))

			if inRunBlock {
				if trimmed != "" && indent <= runIndent {
					inRunBlock = false
				} else if exprRe.MatchString(rawLine) {
					t.Errorf("%s:%d: expression ${{ ... }} found inside run: block (I1)", rel, lineNum)
				}
			}

			// Strip leading YAML list marker "- " to inspect mapping key.
			keyPart := strings.TrimPrefix(trimmed, "- ")
			if strings.HasPrefix(keyPart, "run:") {
				after := strings.TrimSpace(strings.TrimPrefix(keyPart, "run:"))
				if after == "|" || after == "|-" || after == "|+" || after == ">" || after == ">-" {
					inRunBlock = true
					runIndent = indent
				} else if exprRe.MatchString(after) {
					t.Errorf("%s:%d: expression ${{ ... }} found in inline run: value (I1)", rel, lineNum)
				}
			}

			// I2: Every uses: must be pinned to a 40-char hex SHA (local ./ paths excluded if any).
			if strings.HasPrefix(keyPart, "uses:") {
				usesVal := strings.TrimSpace(strings.TrimPrefix(keyPart, "uses:"))
				if !strings.HasPrefix(usesVal, "./") && !shaPinRe.MatchString(usesVal) {
					t.Errorf("%s:%d: action %q is not pinned to a 40-char commit SHA (I2)", rel, lineNum, usesVal)
				}
			}
		}
	}

	// Validate action.yml contract.
	actionYML := readRepoFileForDistTests(t, root, "action.yml")
	for _, required := range []string{
		"using: 'composite'",
		"args:",
		"base:",
		"head:",
		"pack:",
		"format:",
		"version:",
		"exit-code:",
		"SLOPHOUND_VERSION:",
		"ACTION_PATH:",
		"INPUT_ARGS:",
		"INPUT_BASE:",
		"INPUT_HEAD:",
		"INPUT_PACK:",
		"INPUT_FORMAT:",
		"checksums.txt",
		"sha256sum",
		"shasum -a 256",
		"actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff",
	} {
		if !strings.Contains(actionYML, required) {
			t.Errorf("action.yml missing required element %q", required)
		}
	}
	if regexp.MustCompile(`\beval\b`).MatchString(actionYML) {
		t.Errorf("action.yml must not use eval")
	}
	if strings.Contains(actionYML, "'$archive_path'") || strings.Contains(actionYML, "'$extract_dir'") {
		t.Errorf("action.yml must pass ARCHIVE_PATH/EXTRACT_DIR via env rather than inline PowerShell string interpolation")
	}
	for _, requiredEnv := range []string{"ARCHIVE_PATH=", "EXTRACT_DIR=", "$env:ARCHIVE_PATH", "$env:EXTRACT_DIR"} {
		if !strings.Contains(actionYML, requiredEnv) {
			t.Errorf("action.yml missing env-bound Expand-Archive parameter %q", requiredEnv)
		}
	}
	assertNoGNUSedExtensions(t, "action.yml", actionYML)

	// Validate release.yml contract.
	releaseYML := readRepoFileForDistTests(t, root, ".github/workflows/release.yml")
	for _, required := range []string{
		"tags:",
		"'v*.*.*'",
		"contents: write",
		"RELEASE_TAG: ${{ github.ref_name }}",
		"^[A-Za-z0-9._+-]+$",
		"go test -race ./...",
		"CGO_ENABLED=0",
		"github.com/LendYourAI/slophound/internal/cli.Version",
		"linux",
		"darwin",
		"windows",
		"amd64",
		"arm64",
		"checksums.txt",
		"sha256sum",
		"dist/slophound.rb",
		"dist/slophound.json",
		"darwin_arm64",
		"darwin_amd64",
		"linux_arm64",
		"linux_amd64",
		"windows_amd64",
		"windows_arm64",
		"prerelease: ${{ contains(github.ref_name, '-rc') || contains(github.ref_name, '-beta') }}",
		"actions/checkout@11d5960a326750d5838078e36cf38b85af677262",
		"actions/setup-go@40f1582b2485089dde7abd97c1529aa768e1baff",
		"softprops/action-gh-release@3bb12739c298aeb8a4eeaf626c5b8d85266b0e65",
	} {
		if !strings.Contains(releaseYML, required) {
			t.Errorf(".github/workflows/release.yml missing required element %q", required)
		}
	}
	if strings.Contains(releaseYML, "- 'v*'") {
		t.Errorf(".github/workflows/release.yml must narrow tag trigger from 'v*' to 'v*.*.*'")
	}
	if strings.Contains(releaseYML, "pull_request_target") {
		t.Errorf(".github/workflows/release.yml must not use pull_request_target")
	}
}

func assertNoGNUSedExtensions(t *testing.T, rel, content string) {
	t.Helper()
	gnuSedRe := regexp.MustCompile(`sed\s+[^\n]*(\\\?|\\\+|\\\|)`)
	if match := gnuSedRe.FindString(content); match != "" {
		t.Errorf("%s uses GNU-only sed BRE extension (%q) which fails on macOS BSD sed", rel, match)
	}
}

func TestInstallersSafetyInvariants(t *testing.T) {
	root := repoRootForDistTests(t)

	installSH := readRepoFileForDistTests(t, root, "install.sh")
	if strings.Contains(installSH, "\r") {
		t.Errorf("install.sh contains CR (\\r) characters; must use LF line endings")
	}
	if regexp.MustCompile(`\beval\b`).MatchString(installSH) {
		t.Errorf("install.sh must not use eval")
	}
	assertNoGNUSedExtensions(t, "install.sh", installSH)
	if !strings.Contains(installSH, `cd -- "$SLOPHOUND_INSTALL_DIR" && pwd`) {
		t.Errorf("install.sh must resolve SLOPHOUND_INSTALL_DIR to an absolute path before setting GOBIN")
	}
	if strings.Contains(installSH, `-- "$src_url" -o`) {
		t.Errorf("install.sh must place curl -o \"$dest_path\" before -- \"$src_url\" so curl parses -o as an option")
	}
	if !strings.Contains(installSH, `-o "$dest_path" -- "$src_url"`) {
		t.Errorf("install.sh missing curl -o \"$dest_path\" -- \"$src_url\" argument order")
	}
	for _, required := range []string{
		"SLOPHOUND_VERSION",
		"SLOPHOUND_INSTALL_DIR",
		"--version",
		"--dir",
		"--uninstall",
		"--help",
		"checksums.txt",
		"sha256sum",
		"shasum -a 256",
		"go install github.com/LendYourAI/slophound/cmd/slophound@",
	} {
		if !strings.Contains(installSH, required) {
			t.Errorf("install.sh missing required element %q", required)
		}
	}

	if shBin, err := exec.LookPath("sh"); err == nil {
		shPath := filepath.Join(root, "install.sh")
		if out, err := exec.Command(shBin, "-n", shPath).CombinedOutput(); err != nil {
			t.Errorf("sh -n install.sh failed: %v\n%s", err, string(out))
		}
		var stdout, stderr bytes.Buffer
		helpCmd := exec.Command(shBin, shPath, "--help")
		helpCmd.Stdout = &stdout
		helpCmd.Stderr = &stderr
		if err := helpCmd.Run(); err != nil {
			t.Errorf("sh install.sh --help failed: %v\n%s", err, stderr.String())
		} else if !strings.Contains(stdout.String(), "--version") {
			t.Errorf("install.sh --help missing --version flag in output: %q", stdout.String())
		}

		// Reject path traversal in --version before any network call.
		badCmd := exec.Command(shBin, shPath, "--version", "../evil")
		if out, err := badCmd.CombinedOutput(); err == nil {
			t.Errorf("install.sh --version ../evil unexpectedly succeeded: %s", string(out))
		}

		// Test install.sh --uninstall removes binary cleanly without network calls.
		unDir := t.TempDir()
		dummySHBin := filepath.Join(unDir, "slophound")
		if err := os.WriteFile(dummySHBin, []byte("dummy"), 0o755); err != nil {
			t.Fatal(err)
		}
		unCmd := exec.Command(shBin, shPath, "--uninstall", "--dir", filepath.ToSlash(unDir))
		if out, err := unCmd.CombinedOutput(); err != nil {
			t.Errorf("install.sh --uninstall failed: %v\n%s", err, string(out))
		}
		if _, err := os.Stat(dummySHBin); !os.IsNotExist(err) {
			t.Errorf("install.sh --uninstall did not remove %s", dummySHBin)
		}
		// Running --uninstall when binary is already absent also exits 0.
		if out, err := exec.Command(shBin, shPath, "--uninstall", "--dir", filepath.ToSlash(unDir)).CombinedOutput(); err != nil {
			t.Errorf("install.sh --uninstall on missing binary failed: %v\n%s", err, string(out))
		}

		// Verify POSIX checksums.txt parsing handles two-space and '*' binary markers cleanly.
		checksumScript := `
set -eu
parse_line() {
  line=$1
  sha="${line%%[[:space:]]*}"
  rest="${line#"$sha"}"
  file=$(printf '%s' "$rest" | sed 's/^[[:space:]]*//; s/^\*//')
  printf '%s|%s\n' "$sha" "$file"
}
parse_line "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa  slophound_0.4.1_linux_amd64.tar.gz"
parse_line "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb *slophound_0.4.1_darwin_arm64.tar.gz"
`
		out, err := exec.Command(shBin, "-c", checksumScript).CombinedOutput()
		if err != nil {
			t.Errorf("POSIX checksum parser check failed: %v\n%s", err, string(out))
		} else {
			want := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa|slophound_0.4.1_linux_amd64.tar.gz\n" +
				"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb|slophound_0.4.1_darwin_arm64.tar.gz\n"
			if strings.ReplaceAll(string(out), "\r\n", "\n") != want {
				t.Errorf("checksum parser output = %q, want %q", string(out), want)
			}
		}
	}

	installPS1 := readRepoFileForDistTests(t, root, "install.ps1")
	if regexp.MustCompile(`(?i)\b(Invoke-Expression|iex)\b`).MatchString(installPS1) {
		t.Errorf("install.ps1 must not use Invoke-Expression / iex")
	}
	if strings.Contains(installPS1, "[System.IO.Path]::GetFullPath") {
		t.Errorf("install.ps1 must use PowerShell $PWD-aware path resolution rather than [System.IO.Path]::GetFullPath")
	}
	if !strings.Contains(installPS1, "$ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($destDir)") {
		t.Errorf("install.ps1 must resolve destDir via GetUnresolvedProviderPathFromPSPath before setting GOBIN")
	}
	if !strings.Contains(installPS1, "$ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($dir)") {
		t.Errorf("install.ps1 must resolve dir via GetUnresolvedProviderPathFromPSPath before modifying User PATH")
	}
	for _, required := range []string{
		"$Version",
		"$InstallDir",
		"$NoPath",
		"$Uninstall",
		"Remove-FromUserPath",
		"checksums.txt",
		"Get-FileHash",
		"SHA256",
		"go install github.com/LendYourAI/slophound/cmd/slophound@",
	} {
		if !strings.Contains(installPS1, required) {
			t.Errorf("install.ps1 missing required element %q", required)
		}
	}

	if runtime.GOOS == "windows" {
		if psBin, err := exec.LookPath("powershell"); err == nil {
			psPath := filepath.Join(root, "install.ps1")
			parseScript := `$e = $null; $null = [System.Management.Automation.Language.Parser]::ParseFile($env:SLOPHOUND_PS1_PATH, [ref]$null, [ref]$e); if ($e -and $e.Count -gt 0) { $e | ForEach-Object { Write-Error $_ }; exit 1 }`
			psCmd := exec.Command(psBin, "-NoProfile", "-NonInteractive", "-Command", parseScript)
			psCmd.Env = append(os.Environ(), "SLOPHOUND_PS1_PATH="+psPath)
			if out, err := psCmd.CombinedOutput(); err != nil {
				t.Errorf("PowerShell syntax check failed for install.ps1: %v\n%s", err, string(out))
			}

			// Test install.ps1 -Uninstall -NoPath removes dummy binary cleanly.
			psUnDir := t.TempDir()
			dummyPSExe := filepath.Join(psUnDir, "slophound.exe")
			if err := os.WriteFile(dummyPSExe, []byte("exe"), 0o644); err != nil {
				t.Fatal(err)
			}
			psUnCmd := exec.Command(psBin, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", psPath, "-Uninstall", "-NoPath", "-InstallDir", psUnDir)
			if out, err := psUnCmd.CombinedOutput(); err != nil {
				t.Errorf("install.ps1 -Uninstall failed: %v\n%s", err, string(out))
			}
			if _, err := os.Stat(dummyPSExe); !os.IsNotExist(err) {
				t.Errorf("install.ps1 -Uninstall did not remove %s", dummyPSExe)
			}
		}
	}
}

func TestReleaseWorkflowGeneratesValidManifests(t *testing.T) {
	root := repoRootForDistTests(t)
	releaseYML := readRepoFileForDistTests(t, root, ".github/workflows/release.yml")

	for _, want := range []string{
		"- 'v*.*.*'",
		"linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64",
		"prerelease: ${{ contains(github.ref_name, '-rc') || contains(github.ref_name, '-beta') }}",
	} {
		if !strings.Contains(releaseYML, want) {
			t.Fatalf("release.yml missing %q", want)
		}
	}

	marker := "          (cd -- \"$dist_abs\" && sha256sum slophound_* > checksums.txt)"
	startIdx := strings.Index(releaseYML, marker)
	if startIdx < 0 {
		t.Fatalf("release.yml missing checksums generation anchor")
	}
	endMarker := "      - name: Publish GitHub Release"
	endIdx := strings.Index(releaseYML[startIdx:], endMarker)
	if endIdx < 0 {
		t.Fatalf("release.yml missing Publish GitHub Release step")
	}
	block := releaseYML[startIdx+len(marker) : startIdx+endIdx]

	// Strip 10-space YAML run-block indentation.
	var scriptLines []string
	for _, line := range strings.Split(block, "\n") {
		if strings.TrimSpace(line) == "" {
			scriptLines = append(scriptLines, "")
			continue
		}
		if !strings.HasPrefix(line, "          ") {
			t.Fatalf("release.yml run block line has insufficient YAML indentation: %q", line)
		}
		scriptLines = append(scriptLines, strings.TrimPrefix(line, "          "))
	}
	manifestScript := strings.Join(scriptLines, "\n")

	if shBin, err := exec.LookPath("sh"); err == nil {
		tmpDir := t.TempDir()
		distAbs := filepath.ToSlash(tmpDir)
		checksums := strings.Join([]string{
			"1111111111111111111111111111111111111111111111111111111111111111  slophound_0.5.0-alpha_darwin_arm64.tar.gz",
			"2222222222222222222222222222222222222222222222222222222222222222  slophound_0.5.0-alpha_darwin_amd64.tar.gz",
			"3333333333333333333333333333333333333333333333333333333333333333  slophound_0.5.0-alpha_linux_arm64.tar.gz",
			"4444444444444444444444444444444444444444444444444444444444444444  slophound_0.5.0-alpha_linux_amd64.tar.gz",
			"5555555555555555555555555555555555555555555555555555555555555555 *slophound_0.5.0-alpha_windows_amd64.zip",
			"6666666666666666666666666666666666666666666666666666666666666666 *slophound_0.5.0-alpha_windows_arm64.zip",
		}, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(tmpDir, "checksums.txt"), []byte(checksums), 0o644); err != nil {
			t.Fatal(err)
		}

		fullScript := "set -eu\nversion=0.5.0-alpha\ndist_abs=" + distAbs + "\n" + manifestScript
		scriptPath := filepath.Join(tmpDir, "gen.sh")
		if err := os.WriteFile(scriptPath, []byte(fullScript), 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(shBin, "-n", scriptPath).CombinedOutput(); err != nil {
			t.Fatalf("sh -n on release.yml manifest generator failed: %v\n%s", err, string(out))
		}
		if out, err := exec.Command(shBin, scriptPath).CombinedOutput(); err != nil {
			t.Fatalf("running release.yml manifest generator failed: %v\n%s", err, string(out))
		}

		rbData := readRepoFileForDistTests(t, tmpDir, "slophound.rb")
		for _, want := range []string{
			`class Slophound < Formula`,
			`version "0.5.0-alpha"`,
			`sha256 "1111111111111111111111111111111111111111111111111111111111111111"`,
			`sha256 "2222222222222222222222222222222222222222222222222222222222222222"`,
			`sha256 "3333333333333333333333333333333333333333333333333333333333333333"`,
			`sha256 "4444444444444444444444444444444444444444444444444444444444444444"`,
			`bin.install "slophound"`,
		} {
			if !strings.Contains(rbData, want) {
				t.Fatalf("generated slophound.rb missing %q:\n%s", want, rbData)
			}
		}

		jsonData := readRepoFileForDistTests(t, tmpDir, "slophound.json")
		if !strings.Contains(jsonData, `"$baseurl/checksums.txt"`) {
			t.Fatalf("generated slophound.json autoupdate url was unexpectedly expanded:\n%s", jsonData)
		}
		if !bytes.HasPrefix(bytes.TrimSpace([]byte(jsonData)), []byte("{")) {
			t.Fatalf("unexpected slophound.json: %s", jsonData)
		}
		// Verify valid JSON syntax and 64bit + arm64 Scoop entries via encoding/json.
		var scoop struct {
			Architecture map[string]struct {
				URL  string `json:"url"`
				Hash string `json:"hash"`
			} `json:"architecture"`
			Autoupdate struct {
				Architecture map[string]struct {
					URL string `json:"url"`
				} `json:"architecture"`
				Hash struct {
					URL string `json:"url"`
				} `json:"hash"`
			} `json:"autoupdate"`
		}
		if err := json.Unmarshal([]byte(jsonData), &scoop); err != nil {
			t.Fatalf("generated slophound.json is invalid JSON: %v\n%s", err, jsonData)
		}
		if scoop.Architecture["64bit"].Hash != "5555555555555555555555555555555555555555555555555555555555555555" ||
			!strings.HasSuffix(scoop.Architecture["64bit"].URL, "slophound_0.5.0-alpha_windows_amd64.zip") {
			t.Fatalf("unexpected 64bit scoop architecture: %+v", scoop.Architecture["64bit"])
		}
		if scoop.Architecture["arm64"].Hash != "6666666666666666666666666666666666666666666666666666666666666666" ||
			!strings.HasSuffix(scoop.Architecture["arm64"].URL, "slophound_0.5.0-alpha_windows_arm64.zip") {
			t.Fatalf("unexpected arm64 scoop architecture: %+v", scoop.Architecture["arm64"])
		}
		if !strings.HasSuffix(scoop.Autoupdate.Architecture["64bit"].URL, "slophound_$version_windows_amd64.zip") ||
			!strings.HasSuffix(scoop.Autoupdate.Architecture["arm64"].URL, "slophound_$version_windows_arm64.zip") {
			t.Fatalf("unexpected autoupdate architecture: %+v", scoop.Autoupdate.Architecture)
		}
	}
}
