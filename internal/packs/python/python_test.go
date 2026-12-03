package python

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

func TestDetect(t *testing.T) {
	p := New()
	if p.Detect(t.TempDir()) {
		t.Fatalf("expected Detect=false on empty dir")
	}
	for _, marker := range []string{"pyproject.toml", "setup.py", "requirements.txt"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, marker), []byte(""), 0o644); err != nil {
			t.Fatal(err)
		}
		if !p.Detect(dir) {
			t.Fatalf("expected Detect=true for %s", marker)
		}
	}
}

func TestPythonRulesPassFailAndIgnore(t *testing.T) {
	p := New()

	lines := []gitdiff.AddedLine{
		// PY-SHELL-INJECT fail & pass
		{Path: "app/runner.py", Line: 1, Text: "subprocess.run(cmd, shell=True)"},
		{Path: "app/runner.py", Line: 2, Text: "subprocess.run(['ls', '-la'], shell=False)"},
		// PY-UNSAFE-EVAL fail & pass
		{Path: "app/evals.py", Line: 1, Text: "eval(user_expr)"},
		{Path: "app/evals.py", Line: 2, Text: "exec(code_str)"},
		{Path: "app/evals.py", Line: 3, Text: "pickle.loads(raw_bytes)"},
		{Path: "app/evals.py", Line: 4, Text: "yaml.load(stream)"},
		{Path: "app/evals.py", Line: 5, Text: "yaml.load(stream, Loader=yaml.SafeLoader)"},
		{Path: "app/evals.py", Line: 6, Text: "model.eval()"},
		{Path: "app/evals.py", Line: 7, Text: "eval(trusted)  # slophound-ignore: PY-UNSAFE-EVAL internal calculator"},
		// PY-MUTABLE-DEFAULT fail & pass
		{Path: "app/funcs.py", Line: 1, Text: "def add_item(item, bucket=[]):"},
		{Path: "app/funcs.py", Line: 2, Text: "def merge(cfg={}):"},
		{Path: "app/funcs.py", Line: 3, Text: "def safe(bucket=None):"},
		{Path: "app/funcs.py", Line: 4, Text: "    return {}"},
		// PY-WILDCARD-IMPORT fail & pass (__init__.py exempt)
		{Path: "app/views.py", Line: 1, Text: "from app.models import *"},
		{Path: "app/__init__.py", Line: 1, Text: "from app.models import *"},
		// PY-FSTRING-SQL fail & pass
		{Path: "app/repo.py", Line: 1, Text: `cursor.execute(f"SELECT * FROM users WHERE id = {uid}")`},
		{Path: "app/repo.py", Line: 2, Text: `cursor.execute("SELECT * FROM users WHERE id = %s", (uid,))`},
	}

	findings := p.Check(packs.CheckInput{
		Diff: &gitdiff.DiffResult{AddedLines: lines},
	})

	want := []struct {
		rule string
		path string
		line int
	}{
		{"PY-SHELL-INJECT", "app/runner.py", 1},
		{"PY-UNSAFE-EVAL", "app/evals.py", 1},
		{"PY-UNSAFE-EVAL", "app/evals.py", 2},
		{"PY-UNSAFE-EVAL", "app/evals.py", 3},
		{"PY-UNSAFE-EVAL", "app/evals.py", 4},
		{"PY-MUTABLE-DEFAULT", "app/funcs.py", 1},
		{"PY-MUTABLE-DEFAULT", "app/funcs.py", 2},
		{"PY-WILDCARD-IMPORT", "app/views.py", 1},
		{"PY-FSTRING-SQL", "app/repo.py", 1},
	}

	if len(findings) != len(want) {
		t.Fatalf("got %d findings, want %d:\n%+v", len(findings), len(want), findings)
	}
	for i, w := range want {
		if findings[i].RuleID != w.rule || findings[i].Path != w.path || findings[i].Line != w.line {
			t.Fatalf("finding %d = %+v, want %+v", i, findings[i], w)
		}
	}
}

func TestPythonMultilineBalancedCallWindow(t *testing.T) {
	lines := []gitdiff.AddedLine{
		{Path: "app/cmd.py", Line: 1, Text: `subprocess.run(`},
		{Path: "app/cmd.py", Line: 2, Text: `    cmd,`},
		{Path: "app/cmd.py", Line: 3, Text: `    cwd="/tmp",`},
		{Path: "app/cmd.py", Line: 4, Text: `    check=True,`},
		{Path: "app/cmd.py", Line: 5, Text: `    capture_output=True,`},
		{Path: "app/cmd.py", Line: 6, Text: `    text=True,`},
		{Path: "app/cmd.py", Line: 7, Text: `    env=None,`},
		{Path: "app/cmd.py", Line: 8, Text: `    timeout=30,`},
		{Path: "app/cmd.py", Line: 9, Text: `    encoding="utf-8",`},
		{Path: "app/cmd.py", Line: 10, Text: `    shell=True,`},
		{Path: "app/cmd.py", Line: 11, Text: `)`},
		{Path: "app/cmd.py", Line: 12, Text: `yaml.load(`},
		{Path: "app/cmd.py", Line: 13, Text: `    raw_payload,`},
		{Path: "app/cmd.py", Line: 14, Text: `)`},
		{Path: "app/cmd.py", Line: 15, Text: `yaml.load(`},
		{Path: "app/cmd.py", Line: 16, Text: `    raw_payload,`},
		{Path: "app/cmd.py", Line: 17, Text: `    Loader=yaml.SafeLoader,`},
		{Path: "app/cmd.py", Line: 18, Text: `)`},
		// Quoted strings must not mask PY-UNSAFE-EVAL or false-positive PY-SHELL-INJECT.
		{Path: "app/cmd.py", Line: 19, Text: `yaml.load(data, msg="Loader=SafeLoader")`},
		{Path: "app/cmd.py", Line: 20, Text: `subprocess.run(["echo", "shell=True"], check=True)`},
		// Outer-call keyword arguments after closing ) must not mask inner yaml.load.
		{Path: "app/cmd.py", Line: 21, Text: `check(yaml.load(payload), Loader=yaml.SafeLoader)`},
		{Path: "app/cmd.py", Line: 22, Text: `safe_wrap(yaml.load(payload, Loader=yaml.SafeLoader))`},
	}

	findings := New().Check(packs.CheckInput{Diff: &gitdiff.DiffResult{AddedLines: lines}})
	if len(findings) != 4 || findings[0].RuleID != "PY-SHELL-INJECT" || findings[0].Line != 1 ||
		findings[1].RuleID != "PY-UNSAFE-EVAL" || findings[1].Line != 12 ||
		findings[2].RuleID != "PY-UNSAFE-EVAL" || findings[2].Line != 19 ||
		findings[3].RuleID != "PY-UNSAFE-EVAL" || findings[3].Line != 21 {
		t.Fatalf("unexpected multiline python findings: %+v", findings)
	}
}
