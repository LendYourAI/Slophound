package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBoardModeValidationAndDefaults(t *testing.T) {
	def := Default()
	if def.BoardMode != BoardModeAuto {
		t.Fatalf("Default().BoardMode = %q, want %q", def.BoardMode, BoardModeAuto)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("Default().Validate() unexpected error: %v", err)
	}

	for _, valid := range []string{"auto", "github", "local", "AUTO", " Local "} {
		dir := t.TempDir()
		raw := `{"version":1,"board_mode":"` + valid + `"}`
		if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load(board_mode=%q) unexpected error: %v", valid, err)
		}
		if cfg.BoardMode != "auto" && cfg.BoardMode != "github" && cfg.BoardMode != "local" {
			t.Fatalf("unexpected normalized BoardMode %q", cfg.BoardMode)
		}
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".slophound.json"), []byte(`{"version":1,"board_mode":"sqlite"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatalf("expected invalid board_mode error, got nil")
	}
}

func TestResolveBoardMode(t *testing.T) {
	t.Run("no_board_json_auto_stays_github", func(t *testing.T) {
		dir := t.TempDir()
		cfg := Default()
		called := false
		mode := ResolveBoardMode(dir, cfg, false, func() bool {
			called = true
			return false
		})
		if mode != BoardModeGitHub {
			t.Fatalf("ResolveBoardMode = %q, want %q", mode, BoardModeGitHub)
		}
		if called {
			t.Fatalf("ghOnline should not be called when .slophound/board.json does not exist")
		}
	})

	t.Run("force_local_overrides_github_config", func(t *testing.T) {
		dir := t.TempDir()
		cfg := Default()
		cfg.BoardMode = BoardModeGitHub
		if mode := ResolveBoardMode(dir, cfg, true, func() bool { return true }); mode != BoardModeLocal {
			t.Fatalf("ResolveBoardMode(forceLocal=true) = %q, want %q", mode, BoardModeLocal)
		}
	})

	t.Run("config_local_forces_local", func(t *testing.T) {
		dir := t.TempDir()
		cfg := Default()
		cfg.BoardMode = BoardModeLocal
		if mode := ResolveBoardMode(dir, cfg, false, func() bool { return true }); mode != BoardModeLocal {
			t.Fatalf("ResolveBoardMode(cfg=local) = %q, want %q", mode, BoardModeLocal)
		}
	})

	t.Run("auto_with_board_json_uses_local_when_gh_offline", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".slophound"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".slophound", "board.json"), []byte(`{"version":1,"next_id":1,"items":[]}`), 0o644); err != nil {
			t.Fatal(err)
		}

		cfg := Default()
		if mode := ResolveBoardMode(dir, cfg, false, func() bool { return false }); mode != BoardModeLocal {
			t.Fatalf("ResolveBoardMode(offline) = %q, want %q", mode, BoardModeLocal)
		}
		if mode := ResolveBoardMode(dir, cfg, false, func() bool { return true }); mode != BoardModeGitHub {
			t.Fatalf("ResolveBoardMode(online) = %q, want %q", mode, BoardModeGitHub)
		}

		cfg.BoardMode = BoardModeGitHub
		if mode := ResolveBoardMode(dir, cfg, false, func() bool { return false }); mode != BoardModeGitHub {
			t.Fatalf("ResolveBoardMode(cfg=github, offline) = %q, want %q", mode, BoardModeGitHub)
		}
	})
}
