<?php
declare(strict_types=1);

/**
 * Offline test suite for packs/php-vanilla/bin/guardrails.
 * Verifies passing and failing fixtures for all 21 checks, AST comment/string safety (I2),
 * exception registry parsing/suppression, and CLI flags/exit codes.
 */

$rootDir = dirname(__DIR__, 2);
$guardrailsBin = $rootDir . DIRECTORY_SEPARATOR . 'packs' . DIRECTORY_SEPARATOR . 'php-vanilla' . DIRECTORY_SEPARATOR . 'bin' . DIRECTORY_SEPARATOR . 'guardrails';
$tmpRoot = sys_get_temp_dir() . DIRECTORY_SEPARATOR . 'slophound-php-test-' . bin2hex(random_bytes(6));

if (!mkdir($tmpRoot, 0777, true) && !is_dir($tmpRoot)) {
    fwrite(STDERR, "[FAIL] setup: unable to create temp dir {$tmpRoot}\n");
    exit(1);
}

register_shutdown_function(static function () use ($tmpRoot): void {
    removeDirRecursive($tmpRoot);
});

$passCount = 0;
$failCount = 0;

function removeDirRecursive(string $dir): void
{
    if (!is_dir($dir)) {
        return;
    }
    $items = scandir($dir);
    if ($items === false) {
        return;
    }
    foreach ($items as $item) {
        if ($item === '.' || $item === '..') {
            continue;
        }
        $path = $dir . DIRECTORY_SEPARATOR . $item;
        if (is_dir($path) && !is_link($path)) {
            removeDirRecursive($path);
        } else {
            @chmod($path, 0666);
            @unlink($path);
        }
    }
    @rmdir($dir);
}

function writeFixtureFile(string $baseDir, string $relPath, string $content): void
{
    $fullPath = $baseDir . DIRECTORY_SEPARATOR . str_replace('/', DIRECTORY_SEPARATOR, $relPath);
    $parent = dirname($fullPath);
    if (!is_dir($parent) && !mkdir($parent, 0777, true) && !is_dir($parent)) {
        throw new RuntimeException("Cannot create dir: {$parent}");
    }
    file_put_contents($fullPath, str_replace("\r\n", "\n", $content));
}

/**
 * @param list<string> $args
 * @return array{code: int, stdout: string, stderr: string}
 */
function runGuardrails(string $guardrailsBin, array $args): array
{
    $cmd = array_merge([PHP_BINARY, '-f', $guardrailsBin, '--'], $args);
    $descriptors = [
        0 => ['pipe', 'r'],
        1 => ['pipe', 'w'],
        2 => ['pipe', 'w'],
    ];
    $proc = proc_open($cmd, $descriptors, $pipes);
    if (!is_resource($proc)) {
        throw new RuntimeException('Failed to spawn guardrails process');
    }
    fclose($pipes[0]);
    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    $code = proc_close($proc);

    return [
        'code' => $code,
        'stdout' => $stdout === false ? '' : $stdout,
        'stderr' => $stderr === false ? '' : $stderr,
    ];
}

/**
 * @param list<string> $cmd
 */
function runGit(string $repoDir, array $cmd): string
{
    $fullCmd = array_merge(['git', '-C', $repoDir], $cmd);
    $descriptors = [
        0 => ['pipe', 'r'],
        1 => ['pipe', 'w'],
        2 => ['pipe', 'w'],
    ];
    $proc = proc_open($fullCmd, $descriptors, $pipes);
    if (!is_resource($proc)) {
        throw new RuntimeException('Failed to spawn git');
    }
    fclose($pipes[0]);
    $stdout = stream_get_contents($pipes[1]);
    $stderr = stream_get_contents($pipes[2]);
    fclose($pipes[1]);
    fclose($pipes[2]);
    $code = proc_close($proc);
    if ($code !== 0) {
        throw new RuntimeException('git failed: ' . ($stderr ?: $stdout ?: 'unknown error'));
    }
    return $stdout === false ? '' : $stdout;
}

function recordPass(string $name): void
{
    global $passCount;
    $passCount++;
    fwrite(STDOUT, "[PASS] {$name}\n");
}

function recordFail(string $name, string $detail): void
{
    global $failCount;
    $failCount++;
    fwrite(STDOUT, "[FAIL] {$name}: {$detail}\n");
}

/**
 * @param array<string, string> $files
 * @param list<string> $extraArgs
 */
function assertCheckCase(
    string $tmpRoot,
    string $guardrailsBin,
    string $caseName,
    string $checkName,
    array $files,
    int $expectedCode,
    string $expectedNeedle = '',
    array $extraArgs = []
): void {
    $dir = $tmpRoot . DIRECTORY_SEPARATOR . preg_replace('/[^a-zA-Z0-9_-]/', '_', $caseName);
    if (is_dir($dir)) {
        removeDirRecursive($dir);
    }
    mkdir($dir, 0777, true);
    foreach ($files as $relPath => $content) {
        writeFixtureFile($dir, $relPath, $content);
    }

    $args = array_merge(['--repo', $dir, '--check', $checkName], $extraArgs);
    $res = runGuardrails($guardrailsBin, $args);
    $combined = $res['stdout'] . "\n" . $res['stderr'];

    $ok = $res['code'] === $expectedCode;
    if ($ok && $expectedNeedle !== '' && strpos($combined, $expectedNeedle) === false) {
        $ok = false;
    }

    if ($ok) {
        recordPass($caseName);
    } else {
        recordFail($caseName, "expected rc={$expectedCode}" . ($expectedNeedle !== '' ? " needle='{$expectedNeedle}'" : '') . ", got rc={$res['code']} out=" . trim($combined));
    }
}

/**
 * @param array<string, string> $files
 * @param list<int> $expectedLines
 */
function assertViolationLines(
    string $tmpRoot,
    string $guardrailsBin,
    string $caseName,
    string $checkName,
    array $files,
    string $targetPath,
    array $expectedLines
): void {
    $dir = $tmpRoot . DIRECTORY_SEPARATOR . preg_replace('/[^a-zA-Z0-9_-]/', '_', $caseName);
    if (is_dir($dir)) {
        removeDirRecursive($dir);
    }
    mkdir($dir, 0777, true);
    foreach ($files as $relPath => $content) {
        writeFixtureFile($dir, $relPath, $content);
    }

    $res = runGuardrails($guardrailsBin, ['--repo', $dir, '--check', $checkName, '--format', 'json']);
    $decoded = json_decode($res['stdout'], true);
    if ($res['code'] !== 1 || !is_array($decoded) || !isset($decoded['violations']) || !is_array($decoded['violations'])) {
        recordFail($caseName, 'expected rc=1 valid json, got rc=' . $res['code'] . ' out=' . trim($res['stdout'] . $res['stderr']));
        return;
    }

    $seenLines = [];
    foreach ($decoded['violations'] as $v) {
        if (($v['path'] ?? '') === $targetPath && isset($v['line'])) {
            $seenLines[(int) $v['line']] = true;
        }
    }

    $missing = [];
    foreach ($expectedLines as $line) {
        if (!isset($seenLines[$line])) {
            $missing[] = $line;
        }
    }

    if ($missing === []) {
        recordPass($caseName);
    } else {
        recordFail($caseName, 'missing violation lines: ' . implode(',', $missing) . ' (seen: ' . implode(',', array_keys($seenLines)) . ')');
    }
}

// 1. strict-types
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'strict_types_pass',
    'strict-types',
    [
        'src/Good.php' => "<?php\ndeclare(strict_types=1);\n// comment\nfinal class Good {}\n",
        'bin/cli' => "#!/usr/bin/env php\n<?php\ndeclare(strict_types=1);\n",
        'ui/pages/home.php' => "<?php declare(strict_types=1); ?>\n<p>Hello</p>\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'strict_types_fail_and_ignores_comment_string',
    'strict-types',
    [
        'src/Bad.php' => "<?php\n// declare(strict_types=1);\n\$s = 'declare(strict_types=1);';\nfinal class Bad {}\n",
    ],
    1,
    'strict-types src/Bad.php:'
);

// 2. final-class (PHP 8.1+ and 8.2+ readonly class support + I2 comment/string immunity)
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'final_class_pass_including_readonly_abstract_anon_and_i2',
    'final-class',
    [
        'src/Ok.php' => "<?php\ndeclare(strict_types=1);\nfinal class Ok {}\nfinal readonly class OkDto {}\nabstract class BaseError extends Exception {}\n\$a = new class {};\n\$c = Ok::class;\n// class NotAClass {}\n\$txt = 'class AlsoNotAClass {}';\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'final_class_fail_non_final_concrete',
    'final-class',
    [
        'src/NonFinal.php' => "<?php\ndeclare(strict_types=1);\nclass NonFinal {}\n",
    ],
    1,
    'final-class src/NonFinal.php:3'
);

// 3. banned-functions (with allowlist and I2 comment/string immunity)
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'banned_functions_pass_allowlist_and_i2',
    'banned-functions',
    [
        'tools/Git/GitRunner.php' => "<?php\ndeclare(strict_types=1);\nfinal class GitRunner { public function run(): void { proc_open(['git'], [], \$p); } }\n",
        'src/Safe.php' => "<?php\ndeclare(strict_types=1);\nfinal class Safe { public function note(): string { /* eval('x'); exec('ls'); */ return 'shell_exec(\"id\") @foo `ls`'; } }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'banned_functions_fail_eval_exec_suppression_backtick',
    'banned-functions',
    [
        'src/Unsafe.php' => "<?php\ndeclare(strict_types=1);\nfinal class Unsafe {\n    public function run(string \$x): void {\n        eval(\$x);\n        exec('id');\n        \$a = @file_get_contents('x');\n        \$b = `whoami`;\n    }\n}\n",
    ],
    1,
    'banned-functions src/Unsafe.php:'
);

// 4. loose-comparison
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'loose_comparison_pass_strict_and_i2',
    'loose-comparison',
    [
        'src/Strict.php' => "<?php\ndeclare(strict_types=1);\nfinal class Strict {\n    public function check(array \$items, string \$v): bool {\n        // if (\$v == 'a' || empty(\$items)) {}\n        \$s = 'in_array(\$x, \$y)';\n        \$keys = array_keys(\$items);\n        \$filtered = array_keys(\$items, \$v, true);\n        return \$v === 'a' && \$v !== 'b' && in_array(\$v, \$items, true) && array_search(\$v, \$items, true) !== false;\n    }\n}\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'loose_comparison_fail_eq_empty_in_array',
    'loose-comparison',
    [
        'src/Loose.php' => "<?php\ndeclare(strict_types=1);\nfinal class Loose {\n    public function bad(array \$items, mixed \$v): bool {\n        if (\$v == '1' || \$v != '2' || empty(\$items)) {\n            return in_array(\$v, \$items);\n        }\n        return array_keys(\$items, \$v) !== [];\n    }\n}\n",
    ],
    1,
    'loose-comparison src/Loose.php:'
);

// 5. superglobals
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'superglobals_pass_http_owner_and_i2',
    'superglobals',
    [
        'src/Kernel/Http/Request.php' => "<?php\ndeclare(strict_types=1);\nfinal class Request {\n    public function query(): array { return \$_GET; }\n}\n",
        'src/Modules/Auth/Domain/Note.php' => "<?php\ndeclare(strict_types=1);\n// \$_POST and \$_SESSION\nfinal class Note { public string \$s = '\$_GET'; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'superglobals_fail_outside_http_and_any_session',
    'superglobals',
    [
        'src/Modules/Auth/Domain/Bad.php' => "<?php\ndeclare(strict_types=1);\nfinal class Bad { public function f(): mixed { return \$_GET['x']; } }\n",
        'src/Kernel/Http/SessionBad.php' => "<?php\ndeclare(strict_types=1);\nfinal class SessionBad { public function f(): void { session_start(); \$_SESSION['a'] = 1; } }\n",
    ],
    1,
    'superglobals src/'
);

// 6. env-access
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'env_access_pass_owner_and_i2',
    'env-access',
    [
        'src/Kernel/Config/Env.php' => "<?php\ndeclare(strict_types=1);\nfinal class Env { public static function get(string \$k): string { return (string) (getenv(\$k) ?: (\$_ENV[\$k] ?? '')); } }\n",
        'src/Modules/Auth/Domain/Doc.php' => "<?php\ndeclare(strict_types=1);\n// getenv('SECRET')\nfinal class Doc { public string \$x = '\$_ENV'; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'env_access_fail_outside_owner',
    'env-access',
    [
        'src/Modules/Auth/Domain/Leak.php' => "<?php\ndeclare(strict_types=1);\nfinal class Leak { public function f(): string|false { return getenv('APP_KEY'); } }\n",
    ],
    1,
    'env-access src/Modules/Auth/Domain/Leak.php:'
);

// 7. clock
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'clock_pass_owner_fixed_literal_and_i2',
    'clock',
    [
        'src/Kernel/Clock/SystemClock.php' => "<?php\ndeclare(strict_types=1);\nfinal class SystemClock { public function now(): DateTimeImmutable { return new DateTimeImmutable(); } }\n",
        'src/Modules/Auth/Domain/Fixed.php' => "<?php\ndeclare(strict_types=1);\n// time(); new DateTime();\nfinal class Fixed { public function epoch(): DateTimeImmutable { return new DateTimeImmutable('2026-01-01T00:00:00Z'); } }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'clock_fail_wall_clock_outside_owner',
    'clock',
    [
        'src/Modules/Auth/Domain/Wall.php' => "<?php\ndeclare(strict_types=1);\nfinal class Wall { public function f(): int { \$d = new DateTimeImmutable(); return time(); } }\n",
    ],
    1,
    'clock src/Modules/Auth/Domain/Wall.php:'
);

// 8. kernel-imports-module
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'kernel_imports_module_pass_and_i2',
    'kernel-imports-module',
    [
        'src/Kernel/Http/Router.php' => "<?php\ndeclare(strict_types=1);\nnamespace App\\Kernel\\Http;\nuse App\\Kernel\\Config\\Env;\n// use App\\Modules\\Auth\\Domain\\User;\nfinal class Router { public string \$doc = 'App\\Modules\\Billing\\Invoice'; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'kernel_imports_module_fail',
    'kernel-imports-module',
    [
        'src/Kernel/Http/BadRouter.php' => "<?php\ndeclare(strict_types=1);\nnamespace App\\Kernel\\Http;\nuse App\\Modules\\Auth\\Domain\\User;\nfinal class BadRouter {}\n",
    ],
    1,
    'kernel-imports-module src/Kernel/Http/BadRouter.php:'
);

// 9. cross-module
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'cross_module_pass_declared_contract_and_i2',
    'cross-module',
    [
        'src/Modules/Billing/Domain/ChargeHandler.php' => "<?php\ndeclare(strict_types=1);\nnamespace App\\Modules\\Billing\\Domain;\nuse App\\Modules\\Auth\\Domain\\Contracts\\TokenVerifier;\n// use App\\Modules\\Auth\\Data\\PgUserRepository;\nfinal class ChargeHandler { public string \$note = 'App\\Modules\\Auth\\Http\\Api'; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'cross_module_fail_internal_layer_and_undeclared_dep',
    'cross-module',
    [
        'src/Modules/Auth/Domain/BadUseCase.php' => "<?php\ndeclare(strict_types=1);\nnamespace App\\Modules\\Auth\\Domain;\nuse App\\Modules\\Billing\\Domain\\Contracts\\LedgerPort;\nfinal class BadUseCase {}\n",
        'src/Modules/Billing/Domain/BadLayer.php' => "<?php\ndeclare(strict_types=1);\nnamespace App\\Modules\\Billing\\Domain;\nuse App\\Modules\\Auth\\Data\\PgUserRepository;\nfinal class BadLayer {}\n",
    ],
    1,
    'cross-module src/Modules/'
);

// 10. domain-io
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'domain_io_pass_pure_domain_and_i2',
    'domain-io',
    [
        'src/Modules/Auth/Domain/TokenRules.php' => "<?php\ndeclare(strict_types=1);\n// new PDO('pgsql:...'); curl_init();\nfinal class TokenRules { public string \$hint = 'file_get_contents'; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'domain_io_fail_pdo_curl_file',
    'domain-io',
    [
        'src/Modules/Auth/Domain/Dirty.php' => "<?php\ndeclare(strict_types=1);\nfinal class Dirty { public function f(): void { \$c = curl_init(); \$s = file_get_contents('x'); } }\n",
    ],
    1,
    'domain-io src/Modules/Auth/Domain/Dirty.php:'
);

// 11. policy-first
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'policy_first_pass',
    'policy-first',
    [
        'src/Modules/Auth/Domain/CreateTokenUseCase.php' => "<?php\ndeclare(strict_types=1);\nfinal class CreateTokenUseCase {\n    public function __construct(private TokenPolicy \$policy) {}\n    public function handle(Actor \$actor, string \$name): void {\n        \$this->policy->authorizeCreate(\$actor, \$name);\n    }\n}\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'policy_first_fail_missing_actor_or_authorize',
    'policy-first',
    [
        'src/Modules/Auth/Domain/NoActorHandler.php' => "<?php\ndeclare(strict_types=1);\nfinal class NoActorHandler {\n    public function handle(string \$name): void {}\n}\n",
        'src/Modules/Auth/Domain/NoAuthUseCase.php' => "<?php\ndeclare(strict_types=1);\nfinal class NoAuthUseCase {\n    private function helper(string \$y): string { return \"\${y}\"; }\n    public function handle(Actor \$actor, string \$name): void {\n        \$x = 1;\n    }\n}\n",
        'src/Modules/Auth/Domain/BadService.php' => "<?php\ndeclare(strict_types=1);\nfinal class BadService {\n    public function updateProfile(string \$name): void {}\n}\n",
    ],
    1,
    'policy-first src/Modules/Auth/Domain/'
);

// 11b. policy-first: ${var} string interpolation before handle() must not underflow braceDepth.
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'policy_first_dollar_curly_interp_no_underflow',
    'policy-first',
    [
        'src/Modules/Auth/Domain/SafeInterpUseCase.php' => "<?php\ndeclare(strict_types=1);\nfinal class SafeInterpUseCase {\n    public function __construct(private TokenPolicy \$policy) {}\n    private function label(string \$y): string { return \"\${y}\"; }\n    public function handle(Actor \$actor, string \$name): void {\n        \$this->policy->authorizeCreate(\$actor, \$name);\n    }\n}\n",
    ],
    0
);

// 12. sql-outside-data
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'sql_outside_data_pass_in_data_and_comments_prose',
    'sql-outside-data',
    [
        'src/Modules/Auth/Data/PgUserRepository.php' => "<?php\ndeclare(strict_types=1);\nfinal class PgUserRepository { public string \$q = 'SELECT id FROM users WHERE id = :id'; }\n",
        'src/Modules/Auth/Http/Api/UserController.php' => "<?php\ndeclare(strict_types=1);\n// Never run SELECT id FROM users here\nfinal class UserController { public string \$msg = 'Please select an option from the menu.'; }\n",
    ],
    0
);
assertViolationLines(
    $tmpRoot,
    $guardrailsBin,
    'sql_outside_data_fail_in_http',
    'sql-outside-data',
    [
        'src/Modules/Auth/Http/Api/LeakyController.php' => "<?php\ndeclare(strict_types=1);\nfinal class LeakyController {\n    public string \$q1 = 'SELECT id FROM users WHERE email = :email';\n    public string \$q2 = 'SELECT u.id AS uid FROM users u WHERE id = 1';\n    public string \$q3 = 'SELECT *, 1 AS one FROM users';\n    public function q4(string \$id): string { return \"SELECT u.id AS uid FROM users u WHERE id = {\$id}\"; }\n}\n",
    ],
    'src/Modules/Auth/Http/Api/LeakyController.php',
    [4, 5, 6, 7]
);

// 13. sql-interpolation
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'sql_interpolation_pass_bound_params',
    'sql-interpolation',
    [
        'src/Modules/Auth/Data/PgUserRepository.php' => "<?php\ndeclare(strict_types=1);\nfinal class PgUserRepository {\n    public function find(PDO \$pdo, string \$id): void {\n        \$stmt = \$pdo->prepare('SELECT id, email FROM users WHERE id = :id');\n    }\n}\n",
    ],
    0
);
assertViolationLines(
    $tmpRoot,
    $guardrailsBin,
    'sql_interpolation_fail_var_concat_sprintf_implode',
    'sql-interpolation',
    [
        'src/Modules/Auth/Data/BadRepo.php' => "<?php\ndeclare(strict_types=1);\nfinal class BadRepo {\n    public function find(PDO \$pdo, string \$id, string \$table, array \$ids): void {\n        \$a = \"SELECT id FROM users WHERE id = \$id\";\n        \$b = 'SELECT id FROM users WHERE id = ' . \$id;\n        \$c = sprintf('DELETE FROM users WHERE id = %s', \$id);\n        \$d = 'SELECT id FROM users WHERE id IN (' . implode(',', \$ids) . ')';\n        \$e = \"UPDATE {\$table} SET name = 'x'\";\n        \$f = \"DELETE FROM {\$table}\";\n        \$g = \"INSERT INTO {\$table} (id) VALUES (:id)\";\n        \$h = \"SELECT * FROM {\$table}\";\n        \$i = \"SELECT u.id AS uid FROM users u WHERE id = {\$id}\";\n    }\n}\n",
    ],
    'src/Modules/Auth/Data/BadRepo.php',
    [5, 6, 7, 8, 9, 10, 11, 12, 13]
);

// 14. select-star-offset
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'select_star_offset_pass_explicit_keyset_and_count_star',
    'select-star-offset',
    [
        'src/Modules/Auth/Data/KeysetRepo.php' => "<?php\ndeclare(strict_types=1);\n// SELECT * FROM users OFFSET 10\nfinal class KeysetRepo {\n    public string \$q = 'SELECT id, email FROM users WHERE (created_at, id) < (:ts, :id) ORDER BY created_at DESC, id DESC LIMIT :lim';\n    public string \$c = 'SELECT COUNT(*) AS total FROM users';\n}\n",
    ],
    0
);
assertViolationLines(
    $tmpRoot,
    $guardrailsBin,
    'select_star_offset_fail_star_alias_star_and_offset',
    'select-star-offset',
    [
        'src/Modules/Auth/Data/BadSelectRepo.php' => "<?php\ndeclare(strict_types=1);\nfinal class BadSelectRepo {\n    public string \$q1 = 'SELECT * FROM users';\n    public string \$q2 = 'SELECT u.* FROM users u ORDER BY u.id LIMIT 10 OFFSET 20';\n    public string \$q3 = 'SELECT u.id AS uid FROM users u ORDER BY u.id LIMIT 10 OFFSET 20';\n    public string \$q4 = 'SELECT *, 1 AS one FROM users';\n    public function q5(string \$table): string { return \"SELECT * FROM {\$table}\"; }\n}\n",
    ],
    'src/Modules/Auth/Data/BadSelectRepo.php',
    [4, 5, 6, 7, 8]
);

// 15. migration-immutable (filename check + git base immutability)
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'migration_immutable_pass_valid_filename',
    'migration-immutable',
    [
        'database/migrations/20260101120000_create_users.sql' => "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY);\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'migration_immutable_fail_bad_filename',
    'migration-immutable',
    [
        'database/migrations/001_create_users.sql' => "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\n",
    ],
    1,
    'migration-immutable database/migrations/001_create_users.sql:'
);

// 15b. migration-immutable git base modification check
$migGitDir = $tmpRoot . DIRECTORY_SEPARATOR . 'mig_git_repo';
mkdir($migGitDir, 0777, true);
writeFixtureFile($migGitDir, 'database/migrations/20260101120000_create_users.sql', "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY);\n");
runGit($migGitDir, ['init', '-q']);
runGit($migGitDir, ['config', 'user.name', 'Test']);
runGit($migGitDir, ['config', 'user.email', 'test@example.com']);
runGit($migGitDir, ['checkout', '-q', '-b', 'main']);
runGit($migGitDir, ['add', '-A']);
runGit($migGitDir, ['commit', '-q', '-m', 'base migration']);
runGit($migGitDir, ['checkout', '-q', '-b', 'feat/edit-mig']);
writeFixtureFile($migGitDir, 'database/migrations/20260101120000_create_users.sql', "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY, extra text);\n");
runGit($migGitDir, ['add', '-A']);
runGit($migGitDir, ['commit', '-q', '-m', 'modify existing migration']);
$migGitRes = runGuardrails($guardrailsBin, ['--repo', $migGitDir, '--check', 'migration-immutable', '--base', 'main', '--head', 'HEAD']);
if ($migGitRes['code'] === 1 && strpos($migGitRes['stdout'] . $migGitRes['stderr'], 'migration-immutable') !== false) {
    recordPass('migration_immutable_fail_modified_on_branch');
} else {
    recordFail('migration_immutable_fail_modified_on_branch', 'rc=' . $migGitRes['code'] . ' out=' . trim($migGitRes['stdout'] . $migGitRes['stderr']));
}

// 16. migration-safety
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'migration_safety_pass_timeouts_and_concurrent_index',
    'migration-safety',
    [
        'database/migrations/20260101120000_create_users.sql' => "SET lock_timeout = '3s';\nSET statement_timeout = '15min';\nCREATE TABLE users (id uuid PRIMARY KEY, email text NOT NULL);\n",
        'database/migrations/20260101120500_add_users_email_idx.sql' => "-- migrate:no-transaction\nCREATE INDEX CONCURRENTLY users_email_idx ON users (email);\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'migration_safety_fail_unsafe_ddl_dml_and_missing_timeouts',
    'migration-safety',
    [
        'database/migrations/20260101120000_bad_migration.sql' => "CREATE TABLE bad (id serial PRIMARY KEY, price money, ratio float);\nCREATE TYPE mood AS ENUM ('sad', 'ok');\nALTER TABLE users RENAME COLUMN a TO b;\nALTER TABLE users ALTER COLUMN b TYPE bigint;\nCREATE INDEX idx_users_b ON users (b);\nINSERT INTO users (id) VALUES ('00000000-0000-0000-0000-000000000000');\nVACUUM FULL users;\n",
    ],
    1,
    'migration-safety database/migrations/20260101120000_bad_migration.sql:'
);

// 17. raw-output
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'raw_output_pass_escaped_helpers',
    'raw-output',
    [
        'ui/pages/home.php' => "<?php declare(strict_types=1); ?>\n<h1><?= e(\$title); ?></h1>\n<a href=\"<?= url('/about') ?>\"><?= component('badge', ['label' => 'ok']) ?></a>\n<?php // echo \$raw; ?>\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'raw_output_fail_unescaped_echo_and_print',
    'raw-output',
    [
        'ui/pages/unsafe.php' => "<?php declare(strict_types=1); ?>\n<p><?= \$unsafe ?></p>\n<?php echo \$alsoUnsafe; ?>\n",
    ],
    1,
    'raw-output ui/pages/unsafe.php:'
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'raw_output_fail_concat_after_escaped_helper',
    'raw-output',
    [
        'ui/pages/concat.php' => "<?php declare(strict_types=1); ?>\n<p><?= e(\$safe) . \$_GET['xss'] ?></p>\n",
    ],
    1,
    'raw-output ui/pages/concat.php:2'
);

// 18. inline-script-style
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'inline_script_style_pass_external_script_and_classes',
    'inline-script-style',
    [
        'ui/layouts/app.php' => "<?php declare(strict_types=1); ?>\n<script type=\"module\" src=\"<?= asset('js/app.js') ?>\"></script>\n<button type=\"button\" data-action=\"save\">Save</button>\n",
        'public/assets/js/app.js' => "export function mount(root) { root.hidden = false; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'inline_script_style_fail_inline_script_onclick_style_and_js_style',
    'inline-script-style',
    [
        'ui/pages/bad.php' => "<?php declare(strict_types=1); ?>\n<script>console.log(1);</script>\n<style>.x{}</style>\n<div style=\"color:red\" onclick=\"run()\">Bad</div>\n",
        'public/assets/js/bad.js' => "export function mount(root) { root.style.color = 'red'; root.style['display'] = 'none'; }\n",
    ],
    1,
    'inline-script-style '
);

// 19. js-sinks
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'js_sinks_pass_template_clone_and_comment_string_immunity',
    'js-sinks',
    [
        'public/assets/js/safe.js' => "// Never use innerHTML or eval(x)\nconst hint = 'document.write';\nexport function render(el, txt) { el.textContent = txt; }\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'js_sinks_fail_innerhtml_document_write_eval_new_function',
    'js-sinks',
    [
        'public/assets/js/unsafe.js' => "export function bad(el, html) {\n  el.innerHTML = html;\n  el.insertAdjacentHTML('beforeend', html);\n  document.write(html);\n  eval(html);\n  return new Function('return 1');\n}\n",
    ],
    1,
    'js-sinks public/assets/js/unsafe.js:'
);

// 20. no-node
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'no_node_pass_clean_php_repo',
    'no-node',
    [
        'src/App.php' => "<?php\ndeclare(strict_types=1);\nfinal class App {}\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'no_node_fail_package_json_and_node_modules',
    'no-node',
    [
        'package.json' => "{\"name\":\"slop\"}\n",
        'node_modules/pkg/index.js' => "module.exports = {};\n",
        'vite.config.js' => "export default {};\n",
    ],
    1,
    'no-node package.json:'
);

// 21. css-architecture
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'css_architecture_pass_layered_tokens_and_breakpoints',
    'css-architecture',
    [
        'public/assets/css/tokens.css' => "@layer tokens, reset, base, layout, components, utilities;\n@layer tokens {\n  :root { --color-text: #f5f2eb; --space-4: 1rem; }\n}\n",
        'public/assets/css/components/button.css' => "@layer components {\n  .c-button {\n    color: var(--color-text);\n    padding-inline: var(--space-4);\n    @media (min-width: 48rem) {\n      gap: var(--space-4);\n    }\n  }\n}\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'css_architecture_fail_important_id_unlayered_and_raw_values',
    'css-architecture',
    [
        'public/assets/css/components/bad.css' => ".c-bad { color: #ff0000 !important; padding: 12px; }\n#main-box { margin: 2rem; }\n",
    ],
    1,
    'css-architecture public/assets/css/components/bad.css:'
);
assertViolationLines(
    $tmpRoot,
    $guardrailsBin,
    'css_architecture_fail_raw_values_inside_nested_media_in_selector',
    'css-architecture',
    [
        'public/assets/css/components/nested.css' => "@layer components {\n  .c-button {\n    @media (min-width: 48rem) {\n      color: #ff0000;\n      padding: 16px;\n    }\n  }\n}\n",
    ],
    'public/assets/css/components/nested.css',
    [4, 5]
);

// 22. Exception registry: valid suppression passes, malformed line exits 2.
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'exceptions_valid_suppression_passes',
    'final-class',
    [
        'src/Legacy.php' => "<?php\ndeclare(strict_types=1);\nclass Legacy {}\n",
        'guardrails.exceptions' => "# Approved legacy exception\n./src/Legacy.php:1-5 final-class #12: legacy adapter kept non-final temporarily\n",
    ],
    0
);
assertCheckCase(
    $tmpRoot,
    $guardrailsBin,
    'exceptions_malformed_line_exits_2',
    'final-class',
    [
        'src/Ok.php' => "<?php\ndeclare(strict_types=1);\nfinal class Ok {}\n",
        'guardrails.exceptions' => "src/Ok.php bad syntax missing line range and issue ref\n",
    ],
    2,
    'guardrails.exceptions'
);

// 23. JSON output format & custom config override.
$jsonDir = $tmpRoot . DIRECTORY_SEPARATOR . 'json_format_case';
mkdir($jsonDir, 0777, true);
writeFixtureFile($jsonDir, 'src/NonFinal.php', "<?php\ndeclare(strict_types=1);\nclass NonFinal {}\n");
$jsonRes = runGuardrails($guardrailsBin, ['--repo', $jsonDir, '--check', 'final-class', '--format', 'json']);
$decoded = json_decode($jsonRes['stdout'], true);
if ($jsonRes['code'] === 1 && is_array($decoded) && ($decoded['ok'] ?? null) === false && !empty($decoded['violations'])) {
    recordPass('cli_json_format_outputs_valid_json');
} else {
    recordFail('cli_json_format_outputs_valid_json', 'rc=' . $jsonRes['code'] . ' stdout=' . trim($jsonRes['stdout']) . ' stderr=' . trim($jsonRes['stderr']));
}

// 24. Zero LendYourAi\Modules\* in packs/php-vanilla/
$packDir = $rootDir . DIRECTORY_SEPARATOR . 'packs' . DIRECTORY_SEPARATOR . 'php-vanilla';
$foundProprietary = false;
if (is_dir($packDir)) {
    $it = new RecursiveIteratorIterator(new RecursiveDirectoryIterator($packDir, FilesystemIterator::SKIP_DOTS));
    foreach ($it as $file) {
        if ($file->isFile()) {
            $txt = file_get_contents($file->getPathname());
            if ($txt !== false && preg_match('/LendYourAi\\\\Modules/i', $txt) === 1) {
                $foundProprietary = true;
            }
        }
    }
}
if (!$foundProprietary) {
    recordPass('i1_zero_proprietary_namespaces_in_pack');
} else {
    recordFail('i1_zero_proprietary_namespaces_in_pack', 'Found LendYourAi\\Modules in packs/php-vanilla');
}

fwrite(STDOUT, "php-vanilla tests: {$passCount} passed, {$failCount} failed\n");
exit($failCount > 0 ? 1 : 0);
