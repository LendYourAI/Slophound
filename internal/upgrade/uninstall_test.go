package upgrade

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanWindowsUserPathAndSelfDeleteArgs(t *testing.T) {
	in := `C:\Windows\System32;C:\Users\Dev\AppData\Local\Programs\Slophound\bin\;D:\Tools`
	got, changed := CleanWindowsUserPath(in, `c:\users\dev\appdata\local\programs\slophound\bin`)
	if !changed {
		t.Fatalf("expected changed=true")
	}
	want := `C:\Windows\System32;D:\Tools`
	if got != want {
		t.Fatalf("CleanWindowsUserPath = %q, want %q", got, want)
	}

	unchanged, ch2 := CleanWindowsUserPath(got, `C:\Other\Bin`)
	if ch2 || unchanged != got {
		t.Fatalf("expected no change for unrelated dir, got (%q, %v)", unchanged, ch2)
	}

	args, err := BuildWindowsSelfDeleteArgs(`C:\Program Files\Slophound\slophound.exe`)
	if err != nil {
		t.Fatalf("BuildWindowsSelfDeleteArgs failed: %v", err)
	}
	if len(args) != 2 || args[0] != "/C" || !strings.Contains(args[1], `ping 127.0.0.1 -n 2 > nul & del /f /q "C:\Program Files\Slophound\slophound.exe"`) {
		t.Fatalf("unexpected self-delete args: %v", args)
	}

	if _, err := BuildWindowsSelfDeleteArgs(`C:\bad"path\slophound.exe`); err == nil {
		t.Fatalf("expected error for unsafe quote in path")
	}
	if _, err := BuildWindowsSelfDeleteArgs(`C:\bad&calc\slophound.exe`); err == nil {
		t.Fatalf("expected error for unsafe ampersand in path")
	}
}

func TestUninstallDryRunConfirmationWindowsAndUnix(t *testing.T) {
	// 1. Non-interactive without --yes fails cleanly without deleting.
	dummy := filepath.Join(t.TempDir(), "slophound")
	if err := os.WriteFile(dummy, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if _, err := Uninstall(UninstallOptions{
		GOOS:          "linux",
		ExecPath:      dummy,
		IsInteractive: func() bool { return false },
		Stdout:        &out,
		Stderr:        &errBuf,
	}); err == nil {
		t.Fatalf("expected error when non-interactive without --yes")
	}
	if !strings.Contains(out.String(), dummy) {
		t.Fatalf("expected exact ExecPath %q in output:\n%s", dummy, out.String())
	}
	if _, err := os.Stat(dummy); err != nil {
		t.Fatalf("binary deleted despite missing --yes: %v", err)
	}

	// 2. --dry-run succeeds without --yes and preserves binary + PATH.
	out.Reset()
	winExe := `C:\Users\Alice\AppData\Local\Programs\Slophound\bin\slophound.exe`
	setCalled := false
	schedCalled := false
	res, err := Uninstall(UninstallOptions{
		DryRun:         true,
		GOOS:           "windows",
		ExecPath:       winExe,
		Stdout:         &out,
		Stderr:         &errBuf,
		GetUserPath:    func() (string, error) { return `C:\Tools;C:\Users\Alice\AppData\Local\Programs\Slophound\bin`, nil },
		SetUserPath:    func(string) error { setCalled = true; return nil },
		ScheduleWinDel: func(string) error { schedCalled = true; return nil },
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if setCalled || schedCalled || res.Deleted || res.Scheduled || !strings.Contains(out.String(), winExe) {
		t.Fatalf("dry-run unexpectedly mutated state: %+v out=%s", res, out.String())
	}

	// 3. Windows uninstall with --yes cleans User PATH and schedules self-delete.
	out.Reset()
	var savedPath, scheduledExe string
	res, err = Uninstall(UninstallOptions{
		Yes:         true,
		GOOS:        "windows",
		ExecPath:    winExe,
		Stdout:      &out,
		Stderr:      &errBuf,
		GetUserPath: func() (string, error) { return `C:\Tools;C:\Users\Alice\AppData\Local\Programs\Slophound\bin;C:\Git\bin`, nil },
		SetUserPath: func(next string) error { savedPath = next; return nil },
		ScheduleWinDel: func(exe string) error {
			scheduledExe = exe
			return nil
		},
	})
	if err != nil {
		t.Fatalf("windows uninstall failed: %v", err)
	}
	if !res.DirRemovedFromPath || !res.Scheduled || savedPath != `C:\Tools;C:\Git\bin` || scheduledExe != winExe {
		t.Fatalf("unexpected windows uninstall result: %+v savedPath=%q scheduledExe=%q", res, savedPath, scheduledExe)
	}

	// 4. Unix uninstall with --yes removes disposable dummy binary directly.
	out.Reset()
	res, err = Uninstall(UninstallOptions{
		Yes:      true,
		GOOS:     "linux",
		ExecPath: dummy,
		Stdout:   &out,
		Stderr:   &errBuf,
	})
	if err != nil {
		t.Fatalf("unix uninstall failed: %v", err)
	}
	if !res.Deleted {
		t.Fatalf("expected Deleted=true: %+v", res)
	}
	if _, err := os.Stat(dummy); !os.IsNotExist(err) {
		t.Fatalf("expected dummy binary removed, err=%v", err)
	}
}
