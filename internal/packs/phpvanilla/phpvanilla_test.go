package phpvanilla

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
}

func readFixtureText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read testdata/%s: %v", name, err)
	}
	return string(b)
}

func runCheckCase(t *testing.T, checkName string, files map[string]string, opts RunOptions) []packs.Finding {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, files)
	opts.SelectedChecks = []string{checkName}
	findings, err := Run(dir, opts)
	if err != nil {
		t.Fatalf("Run(%s) unexpected error: %v", checkName, err)
	}
	return findings
}

func assertHasLines(t *testing.T, findings []packs.Finding, path string, wantLines ...int) {
	t.Helper()
	seen := make(map[int]bool)
	for _, f := range findings {
		if f.Path == path {
			seen[f.Line] = true
		}
	}
	for _, wl := range wantLines {
		if !seen[wl] {
			t.Fatalf("missing finding at %s:%d (got findings: %+v)", path, wl, findings)
		}
	}
}

func TestAll21ChecksPassAndFail(t *testing.T) {
	t.Run("1_strict_types", func(t *testing.T) {
		ok := runCheckCase(t, "strict-types", map[string]string{
			"src/Good.php":     "<?php\ndeclare(strict_types=1);\n// comment\nfinal class Good {}\n",
			"bin/cli":          "#!/usr/bin/env php\n<?php\ndeclare(strict_types=1);\n",
			"ui/pages/home.php": "<?php declare(strict_types=1); ?>\n<p>Hello</p>\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "strict-types", map[string]string{
			"src/Bad.php": "<?php\n// declare(strict_types=1);\n$s = 'declare(strict_types=1);';\nfinal class Bad {}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Bad.php", 1)
	})

	t.Run("2_final_class", func(t *testing.T) {
		ok := runCheckCase(t, "final-class", map[string]string{
			"src/Ok.php": "<?php\ndeclare(strict_types=1);\nfinal class Ok {}\nfinal readonly class OkDto {}\nabstract class BaseError extends Exception {}\n$a = new class {};\n$c = Ok::class;\n// class NotAClass {}\n$txt = 'class AlsoNotAClass {}';\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "final-class", map[string]string{
			"src/NonFinal.php": "<?php\ndeclare(strict_types=1);\nclass NonFinal {}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/NonFinal.php", 3)
	})

	t.Run("3_banned_functions", func(t *testing.T) {
		ok := runCheckCase(t, "banned-functions", map[string]string{
			"tools/Git/GitRunner.php": "<?php\ndeclare(strict_types=1);\nfinal class GitRunner { public function run(): void { proc_open(['git'], [], $p); } }\n",
			"src/Safe.php":            "<?php\ndeclare(strict_types=1);\nfinal class Safe { public function note(): string { /* eval('x'); exec('ls'); */ return 'shell_exec(\"id\") @foo `ls`'; } }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "banned-functions", map[string]string{
			"src/Unsafe.php": "<?php\ndeclare(strict_types=1);\nfinal class Unsafe {\n    public function run(string $x): void {\n        eval($x);\n        exec('id');\n        $a = @file_get_contents('x');\n        $b = `whoami`;\n    }\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Unsafe.php", 5, 6, 7, 8)
	})

	t.Run("4_loose_comparison", func(t *testing.T) {
		ok := runCheckCase(t, "loose-comparison", map[string]string{
			"src/Strict.php": "<?php\ndeclare(strict_types=1);\nfinal class Strict {\n    public function check(array $items, string $v): bool {\n        // if ($v == 'a' || empty($items)) {}\n        $s = 'in_array($x, $y)';\n        $keys = array_keys($items);\n        $filtered = array_keys($items, $v, true);\n        return $v === 'a' && $v !== 'b' && in_array($v, $items, true) && array_search($v, $items, strict: true) !== false;\n    }\n}\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "loose-comparison", map[string]string{
			"src/Loose.php": "<?php\ndeclare(strict_types=1);\nfinal class Loose {\n    public function bad(array $items, mixed $v): bool {\n        if ($v == '1' || $v != '2' || $v <> '3' || empty($items)) {\n            return in_array($v, $items);\n        }\n        return array_keys($items, $v) !== [];\n    }\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Loose.php", 5, 6, 8)
	})

	t.Run("5_superglobals", func(t *testing.T) {
		ok := runCheckCase(t, "superglobals", map[string]string{
			"src/Kernel/Http/Request.php":    "<?php\ndeclare(strict_types=1);\nfinal class Request { public function query(): array { return $_GET; } }\n",
			"src/Modules/Auth/Domain/Note.php": "<?php\ndeclare(strict_types=1);\n// $_POST and $_SESSION\nfinal class Note { public string $s = '$_GET'; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "superglobals", map[string]string{
			"src/Modules/Auth/Domain/Bad.php":      "<?php\ndeclare(strict_types=1);\nfinal class Bad { public function f(): mixed { return $_GET['x']; } }\n",
			"src/Kernel/Http/SessionBad.php":       "<?php\ndeclare(strict_types=1);\nfinal class SessionBad { public function f(): void { session_start(); $_SESSION['a'] = 1; } }\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Domain/Bad.php", 3)
		assertHasLines(t, bad, "src/Kernel/Http/SessionBad.php", 3)
	})

	t.Run("6_env_access", func(t *testing.T) {
		ok := runCheckCase(t, "env-access", map[string]string{
			"src/Kernel/Config/Env.php":     "<?php\ndeclare(strict_types=1);\nfinal class Env { public static function get(string $k): string { return (string) (getenv($k) ?: ($_ENV[$k] ?? '')); } }\n",
			"src/Modules/Auth/Domain/Doc.php": "<?php\ndeclare(strict_types=1);\n// getenv('SECRET')\nfinal class Doc { public string $x = '$_ENV'; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "env-access", map[string]string{
			"src/Modules/Auth/Domain/Leak.php": "<?php\ndeclare(strict_types=1);\nfinal class Leak { public function f(): string|false { putenv('A=1'); return getenv('APP_KEY'); } }\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Domain/Leak.php", 3)
	})

	t.Run("7_clock", func(t *testing.T) {
		ok := runCheckCase(t, "clock", map[string]string{
			"src/Kernel/Clock/SystemClock.php":  "<?php\ndeclare(strict_types=1);\nfinal class SystemClock { public function now(): DateTimeImmutable { return new DateTimeImmutable(); } }\n",
			"src/Modules/Auth/Domain/Fixed.php": "<?php\ndeclare(strict_types=1);\n// time(); new DateTime();\nfinal class Fixed { public function epoch(): DateTimeImmutable { return new DateTimeImmutable('2026-01-01T00:00:00Z'); } }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "clock", map[string]string{
			"src/Modules/Auth/Domain/Wall.php": "<?php\ndeclare(strict_types=1);\nfinal class Wall {\n    public function f(): int {\n        $a = new DateTimeImmutable();\n        $b = new DateTimeImmutable('now');\n        $c = new DateTime('2026-01-01');\n        return time();\n    }\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Domain/Wall.php", 5, 6, 7, 8)
	})

	t.Run("8_kernel_imports_module", func(t *testing.T) {
		ok := runCheckCase(t, "kernel-imports-module", map[string]string{
			"src/Kernel/Http/Router.php": "<?php\ndeclare(strict_types=1);\nnamespace App\\Kernel\\Http;\nuse App\\Kernel\\Config\\Env;\n// use App\\Modules\\Auth\\Domain\\User;\nfinal class Router { public string $doc = 'App\\Modules\\Billing\\Invoice'; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "kernel-imports-module", map[string]string{
			"src/Kernel/Http/BadRouter.php": "<?php\ndeclare(strict_types=1);\nnamespace App\\Kernel\\Http;\nuse App\\Modules\\Auth\\Domain\\User;\nfinal class BadRouter {}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Kernel/Http/BadRouter.php", 4)
	})

	t.Run("9_cross_module", func(t *testing.T) {
		cfgPHP := "<?php\nreturn ['dependsOn' => ['Billing' => ['Auth'], 'Auth' => []]];\n"
		ok := runCheckCase(t, "cross-module", map[string]string{
			"guardrails.config.php":                        cfgPHP,
			"src/Modules/Billing/Domain/ChargeHandler.php": "<?php\ndeclare(strict_types=1);\nnamespace App\\Modules\\Billing\\Domain;\nuse App\\Modules\\Auth\\Domain\\Contracts\\TokenVerifier;\n// use App\\Modules\\Auth\\Data\\PgUserRepository;\nfinal class ChargeHandler { public string $note = 'App\\Modules\\Auth\\Http\\Api'; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "cross-module", map[string]string{
			"guardrails.config.php":                     cfgPHP,
			"src/Modules/Auth/Domain/BadUseCase.php":    "<?php\ndeclare(strict_types=1);\nnamespace App\\Modules\\Auth\\Domain;\nuse App\\Modules\\Billing\\Domain\\Contracts\\LedgerPort;\nfinal class BadUseCase {}\n",
			"src/Modules/Billing/Domain/BadLayer.php":   "<?php\ndeclare(strict_types=1);\nnamespace App\\Modules\\Billing\\Domain;\nuse App\\Modules\\Auth\\Data\\PgUserRepository;\nfinal class BadLayer {}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Domain/BadUseCase.php", 4)
		assertHasLines(t, bad, "src/Modules/Billing/Domain/BadLayer.php", 4)
	})

	t.Run("10_domain_io", func(t *testing.T) {
		ok := runCheckCase(t, "domain-io", map[string]string{
			"src/Modules/Auth/Domain/TokenRules.php": "<?php\ndeclare(strict_types=1);\n// new PDO('pgsql:...'); curl_init();\nfinal class TokenRules { public string $hint = 'file_get_contents'; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "domain-io", map[string]string{
			"src/Modules/Auth/Domain/Dirty.php": "<?php\ndeclare(strict_types=1);\nfinal class Dirty { public function f(\\PDO $p): void { $c = curl_init(); $s = file_get_contents('x'); } }\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Domain/Dirty.php", 3)
	})

	t.Run("11_policy_first", func(t *testing.T) {
		ok := runCheckCase(t, "policy-first", map[string]string{
			"src/Modules/Auth/Domain/CreateTokenUseCase.php": "<?php\ndeclare(strict_types=1);\nfinal class CreateTokenUseCase {\n    public function __construct(private TokenPolicy $policy) {}\n    public function handle(Actor $actor, string $name): void {\n        $this->policy->authorizeCreate($actor, $name);\n    }\n}\n",
			"src/Modules/Auth/Domain/SafeInterpUseCase.php": readFixtureText(t, "policy_safe_interp.txt"),
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "policy-first", map[string]string{
			"src/Modules/Auth/Domain/NoActorHandler.php": "<?php\ndeclare(strict_types=1);\nfinal class NoActorHandler {\n    public function handle(string $name): void {}\n}\n",
			"src/Modules/Auth/Domain/NoAuthUseCase.php":  "<?php\ndeclare(strict_types=1);\nfinal class NoAuthUseCase {\n    private function helper(string $y): string { return \"${y}\"; }\n    public function handle(Actor $actor, string $name): void {\n        $x = 1;\n    }\n}\n",
			"src/Modules/Auth/Domain/BadService.php":     "<?php\ndeclare(strict_types=1);\nfinal class BadService {\n    public function updateProfile(string $name): void {}\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Domain/NoActorHandler.php", 4)
		assertHasLines(t, bad, "src/Modules/Auth/Domain/NoAuthUseCase.php", 5)
		assertHasLines(t, bad, "src/Modules/Auth/Domain/BadService.php", 4)
	})

	t.Run("12_sql_outside_data", func(t *testing.T) {
		ok := runCheckCase(t, "sql-outside-data", map[string]string{
			"src/Modules/Auth/Data/PgUserRepository.php":     "<?php\ndeclare(strict_types=1);\nfinal class PgUserRepository { public string $q = 'SELECT id FROM users WHERE id = :id'; }\n",
			"src/Modules/Auth/Http/Api/UserController.php":   "<?php\ndeclare(strict_types=1);\n// Never run SELECT id FROM users here\nfinal class UserController { public string $msg = 'Please select an option from the menu.'; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "sql-outside-data", map[string]string{
			"src/Modules/Auth/Http/Api/LeakyController.php": "<?php\ndeclare(strict_types=1);\nfinal class LeakyController {\n    public string $q1 = 'SELECT id FROM users WHERE email = :email';\n    public string $q2 = 'SELECT u.id AS uid FROM users u WHERE id = 1';\n    public string $q3 = 'SELECT *, 1 AS one FROM users';\n    public function q4(string $id): string { return \"SELECT u.id AS uid FROM users u WHERE id = {$id}\"; }\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Http/Api/LeakyController.php", 4, 5, 6, 7)
	})

	t.Run("13_sql_interpolation", func(t *testing.T) {
		ok := runCheckCase(t, "sql-interpolation", map[string]string{
			"src/Modules/Auth/Data/PgUserRepository.php": "<?php\ndeclare(strict_types=1);\nfinal class PgUserRepository {\n    public function find(PDO $pdo, string $id): void {\n        $stmt = $pdo->prepare('SELECT id, email FROM users WHERE id = :id');\n    }\n}\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "sql-interpolation", map[string]string{
			"src/Modules/Auth/Data/BadRepo.php": readFixtureText(t, "sql_cases.txt"),
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Data/BadRepo.php", 5, 6, 7, 8, 9, 10, 11, 12, 13)
	})

	t.Run("14_select_star_offset", func(t *testing.T) {
		ok := runCheckCase(t, "select-star-offset", map[string]string{
			"src/Modules/Auth/Data/KeysetRepo.php": "<?php\ndeclare(strict_types=1);\n// SELECT * FROM users OFFSET 10\nfinal class KeysetRepo {\n    public string $q = 'SELECT id, email FROM users WHERE (created_at, id) < (:ts, :id) ORDER BY created_at DESC, id DESC LIMIT :lim';\n    public string $c = 'SELECT COUNT(*) AS total FROM users';\n}\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "select-star-offset", map[string]string{
			"src/Modules/Auth/Data/BadSelectRepo.php": "<?php\ndeclare(strict_types=1);\nfinal class BadSelectRepo {\n    public string $q1 = 'SELECT * FROM users';\n    public string $q2 = 'SELECT u.* FROM users u ORDER BY u.id LIMIT 10 OFFSET 20';\n    public string $q3 = 'SELECT u.id AS uid FROM users u ORDER BY u.id LIMIT 10 OFFSET 20';\n    public string $q4 = 'SELECT *, 1 AS one FROM users';\n    public function q5(string $table): string { return \"SELECT * FROM {$table}\"; }\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "src/Modules/Auth/Data/BadSelectRepo.php", 4, 5, 6, 7, 8)
	})

	t.Run("15_migration_immutable", func(t *testing.T) {
		ok := runCheckCase(t, "migration-immutable", map[string]string{
			"database/migrations/20260101120000_create_users.sql": "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY);\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		badName := runCheckCase(t, "migration-immutable", map[string]string{
			"database/migrations/001_create_users.sql": "SET lock_timeout = '3s';\n",
		}, RunOptions{})
		assertHasLines(t, badName, "database/migrations/001_create_users.sql", 1)

		// Git branch modification check via merge-base
		gitRepo := t.TempDir()
		writeFiles(t, gitRepo, map[string]string{
			"database/migrations/20260101120000_create_users.sql": "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY);\n",
		})
		runGitTest(t, gitRepo, "init", "-q")
		runGitTest(t, gitRepo, "config", "user.name", "Test")
		runGitTest(t, gitRepo, "config", "user.email", "test@example.com")
		runGitTest(t, gitRepo, "checkout", "-B", "main", "-q")
		runGitTest(t, gitRepo, "add", "-A")
		runGitTest(t, gitRepo, "commit", "-q", "-m", "base migration")
		runGitTest(t, gitRepo, "checkout", "-q", "-b", "feat/edit-mig")
		writeFiles(t, gitRepo, map[string]string{
			"database/migrations/20260101120000_create_users.sql": "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY, extra text);\n",
		})
		runGitTest(t, gitRepo, "add", "-A")
		runGitTest(t, gitRepo, "commit", "-q", "-m", "modify existing migration")

		findings, err := Run(gitRepo, RunOptions{
			SelectedChecks: []string{"migration-immutable"},
			BaseRef:        "main",
			HeadRef:        "HEAD",
		})
		if err != nil {
			t.Fatalf("Run migration-immutable git failed: %v", err)
		}
		assertHasLines(t, findings, "database/migrations/20260101120000_create_users.sql", 1)

		// Also verify via gitdiff.DiffResult path
		diffRes, err := gitdiff.Inspect(gitdiff.Options{RepoDir: gitRepo, BaseRef: "main", HeadRef: "HEAD"})
		if err != nil {
			t.Fatalf("gitdiff.Inspect failed: %v", err)
		}
		findings2, err := Run(gitRepo, RunOptions{
			SelectedChecks: []string{"migration-immutable"},
			Diff:           diffRes,
		})
		if err != nil {
			t.Fatalf("Run with Diff failed: %v", err)
		}
		assertHasLines(t, findings2, "database/migrations/20260101120000_create_users.sql", 1)
	})

	t.Run("16_migration_safety", func(t *testing.T) {
		ok := runCheckCase(t, "migration-safety", map[string]string{
			"database/migrations/20260101120000_create_users.sql":      "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY, email text NOT NULL);\n",
			"database/migrations/20260101120500_add_users_email_idx.sql": "-- migrate:no-transaction\nCREATE INDEX CONCURRENTLY users_email_idx ON users (email);\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "migration-safety", map[string]string{
			"database/migrations/20260101120000_bad_migration.sql": readFixtureText(t, "migration_unsafe.txt"),
		}, RunOptions{})
		assertHasLines(t, bad, "database/migrations/20260101120000_bad_migration.sql", 1, 2, 3, 4, 5, 6, 7)
	})

	t.Run("17_raw_output", func(t *testing.T) {
		ok := runCheckCase(t, "raw-output", map[string]string{
			"ui/pages/home.php": "<?php declare(strict_types=1); ?>\n<h1><?= e($title); ?></h1>\n<a href=\"<?= url('/about') ?>\"><?= component('badge', ['label' => 'ok']) ?></a>\n<?php // echo $raw; ?>\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "raw-output", map[string]string{
			"ui/pages/unsafe.php": "<?php declare(strict_types=1); ?>\n<p><?= $unsafe ?></p>\n<?php echo $alsoUnsafe; ?>\n",
			"ui/pages/concat.php": readFixtureText(t, "raw_output_concat.txt"),
		}, RunOptions{})
		assertHasLines(t, bad, "ui/pages/unsafe.php", 2, 3)
		assertHasLines(t, bad, "ui/pages/concat.php", 2)
	})

	t.Run("18_inline_script_style", func(t *testing.T) {
		ok := runCheckCase(t, "inline-script-style", map[string]string{
			"ui/layouts/app.php":    "<?php declare(strict_types=1); ?>\n<script type=\"module\" src=\"<?= asset('js/app.js') ?>\"></script>\n<button type=\"button\" data-action=\"save\">Save</button>\n",
			"public/assets/js/app.js": "export function mount(root) { root.hidden = false; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "inline-script-style", map[string]string{
			"ui/pages/bad.php":        "<?php declare(strict_types=1); ?>\n<script>console.log(1);</script>\n<style>.x{}</style>\n<div style=\"color:red\" onclick=\"run()\">Bad</div>\n",
			"public/assets/js/bad.js": "export function mount(root) { root.style.color = 'red'; root.style['display'] = 'none'; }\n",
		}, RunOptions{})
		assertHasLines(t, bad, "ui/pages/bad.php", 2, 3, 4)
		assertHasLines(t, bad, "public/assets/js/bad.js", 1)
	})

	t.Run("19_js_sinks", func(t *testing.T) {
		ok := runCheckCase(t, "js-sinks", map[string]string{
			"public/assets/js/safe.js": "// Never use innerHTML or eval(x)\nconst hint = 'document.write';\nexport function render(el, txt) { el.textContent = txt; }\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "js-sinks", map[string]string{
			"public/assets/js/unsafe.js": "export function bad(el, html) {\n  el.innerHTML = html;\n  el.insertAdjacentHTML('beforeend', html);\n  document.write(html);\n  eval(html);\n  return new Function('return 1');\n}\n",
		}, RunOptions{})
		assertHasLines(t, bad, "public/assets/js/unsafe.js", 2, 3, 4, 5, 6)
	})

	t.Run("20_no_node", func(t *testing.T) {
		ok := runCheckCase(t, "no-node", map[string]string{
			"src/App.php": "<?php\ndeclare(strict_types=1);\nfinal class App {}\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "no-node", map[string]string{
			"package.json":            "{\"name\":\"slop\"}\n",
			"node_modules/pkg/index.js": "module.exports = {};\n",
			"vite.config.js":          "export default {};\n",
		}, RunOptions{})
		assertHasLines(t, bad, "package.json", 1)
		assertHasLines(t, bad, "node_modules", 1)
		assertHasLines(t, bad, "vite.config.js", 1)
	})

	t.Run("21_css_architecture", func(t *testing.T) {
		ok := runCheckCase(t, "css-architecture", map[string]string{
			"public/assets/css/tokens.css":            "@layer tokens, reset, base, layout, components, utilities;\n@layer tokens {\n  :root { --color-text: #f5f2eb; --space-4: 1rem; }\n}\n",
			"public/assets/css/components/button.css": "@layer components {\n  .c-button {\n    color: var(--color-text);\n    padding-inline: var(--space-4);\n    @media (min-width: 48rem) {\n      gap: var(--space-4);\n    }\n  }\n}\n",
		}, RunOptions{})
		if len(ok) != 0 {
			t.Fatalf("expected 0 findings, got %+v", ok)
		}

		bad := runCheckCase(t, "css-architecture", map[string]string{
			"public/assets/css/components/bad.css":    ".c-bad { color: #ff0000 !important; padding: 12px; }\n#main-box { margin: 2rem; }\n",
			"public/assets/css/components/nested.css": readFixtureText(t, "css_nested_media.txt"),
		}, RunOptions{})
		assertHasLines(t, bad, "public/assets/css/components/bad.css", 1, 2)
		assertHasLines(t, bad, "public/assets/css/components/nested.css", 4, 5)
	})
}

func TestZeroProprietaryNamespacesInPackage(t *testing.T) {
	proprietaryRe := regexp.MustCompile(`(?i)LendYourAi\\+Modules`)
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if proprietaryRe.Match(b) {
			t.Errorf("proprietary namespace found in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir failed: %v", err)
	}
}

func TestPathBoundaryNormalizationRegression(t *testing.T) {
	if pathMatchesAnyPrefix("src/DataExtra/Foo.php", []string{"src/Data"}) {
		t.Fatalf("pathMatchesAnyPrefix must enforce slash boundary on src/DataExtra/Foo.php")
	}
	if !pathMatchesAnyPrefix("/./src/Data/Repo.php", []string{"/src/Data/"}) {
		t.Fatalf("pathMatchesAnyPrefix should match /./src/Data/Repo.php for /src/Data/")
	}
	if isInsideDataLayer("/./src/DataExtra/Foo.php", []string{"src/Data", "Data"}) {
		t.Fatalf("isInsideDataLayer must not treat /./src/DataExtra/Foo.php as inside src/Data")
	}
	if !isInsideDataLayer("/./src/Modules/Auth/Data/PgUser.php", []string{"Data"}) {
		t.Fatalf("isInsideDataLayer should match segment Data inside Modules")
	}
	if got := normalizeRelPath("/./src/Data/Repo.php"); got != "src/Data/Repo.php" {
		t.Fatalf("normalizeRelPath(/./src/Data/Repo.php) = %q, want src/Data/Repo.php", got)
	}

	// End-to-end Run() verification: src/DataExtra/Foo.php must not be treated as src/Data for sql-interpolation.
	badSQL := "<?php\ndeclare(strict_types=1);\nfinal class Repo { public function q(PDO $db, string $id): void { $db->query(\"SELECT id FROM users WHERE id = $id\"); } }\n"
	findings := runCheckCase(t, "sql-interpolation", map[string]string{
		"src/Data/Repo.php":      badSQL,
		"src/DataExtra/Foo.php":  badSQL,
	}, RunOptions{})
	if len(findings) != 1 || findings[0].Path != "src/Data/Repo.php" {
		t.Fatalf("expected finding only in src/Data/Repo.php, got %+v", findings)
	}
}

func runGitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-C", dir}, args...)
	cmd := exec.Command("git", full...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, string(out))
	}
}
