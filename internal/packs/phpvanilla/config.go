package phpvanilla

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/LendYourAI/slophound/internal/config"
)

// Config holds all configuration for the 21 php-vanilla checks.
type Config struct {
	Paths                      PathsConfig
	TokensCSSPath              string
	Namespaces                 NamespacesConfig
	KernelDir                  string
	ModulesDir                 string
	DataDirs                   []string
	DatabaseDir                string
	DomainSubdir               string
	ContractsSubdir            string
	DependsOn                  map[string][]string
	ModuleAllowedKernelImports []string
	Owners                     OwnersConfig
	Policy                     PolicyConfig
	FinalClass                 FinalClassConfig
	Templates                  TemplatesConfig
	CSS                        CSSConfig
	AllowedExternalHosts       []string
	Migration                  MigrationConfig
	SelectedChecks             []string
	ExceptionsPath             string
	Enabled                    *bool
}

// PathsConfig specifies directory prefixes scanned by check category.
type PathsConfig struct {
	PHP        []string
	Source     []string
	Templates  []string
	Migrations []string
	CSS        []string
	JS         []string
	HTML       []string
	Bin        []string
}

// NamespacesConfig specifies generic PSR-4 namespace prefixes.
type NamespacesConfig struct {
	Root    string
	Kernel  string
	Modules string
}

// OwnersConfig specifies architectural owner allowlists.
type OwnersConfig struct {
	HTTPRequest         []string
	Env                 []string
	Clock               []string
	ProcessAllowlist    []string
	RawOutputAllowlist  []string
	PolicyExemptionDirs []string
}

// PolicyConfig specifies authorization enforcement rules for Domain handlers and services.
type PolicyConfig struct {
	ActorClass             string
	HandlerSuffixes        []string
	ServiceSuffixes        []string
	MutatingMethodPrefixes []string
}

// FinalClassConfig specifies exemptions for non-final classes.
type FinalClassConfig struct {
	AbstractExceptionBases []string
}

// TemplatesConfig specifies allowed escaping helpers in PHP templates.
type TemplatesConfig struct {
	AllowedEchoHelpers []string
}

// CSSConfig specifies CSS architecture layers, breakpoints, and keyword allowlists.
type CSSConfig struct {
	AllowedLayers      []string
	AllowedBreakpoints []string
	AllowedKeywords    []string
}

// MigrationConfig specifies SQL migration filename and safety settings.
type MigrationConfig struct {
	FilenamePattern     string
	RequireTimeouts     bool
	NoTransactionMarker string
}

// DefaultConfig returns generic App\Kernel / App\Modules defaults without product-specific namespaces.
func DefaultConfig() Config {
	return Config{
		Paths: PathsConfig{
			PHP:        []string{"src", "bin", "tests"},
			Source:     []string{"src", "bin", "tools"},
			Templates:  []string{"ui"},
			Migrations: []string{"database/migrations"},
			CSS:        []string{"public/assets/css"},
			JS:         []string{"public/assets/js"},
			HTML:       []string{"ui", "public"},
			Bin:        []string{"bin"},
		},
		TokensCSSPath: "public/assets/css/tokens.css",
		Namespaces: NamespacesConfig{
			Root:    `App\`,
			Kernel:  `App\Kernel\`,
			Modules: `App\Modules\`,
		},
		KernelDir:                  "src/Kernel",
		ModulesDir:                 "src/Modules",
		DataDirs:                   []string{"Data", "src/Kernel/Database"},
		DatabaseDir:                "src/Kernel/Database",
		DomainSubdir:               "Domain",
		ContractsSubdir:            "Domain/Contracts",
		DependsOn:                  map[string][]string{},
		ModuleAllowedKernelImports: []string{`App\Kernel\`},
		Owners: OwnersConfig{
			HTTPRequest:         []string{"src/Kernel/Http/"},
			Env:                 []string{"src/Kernel/Config/Env.php"},
			Clock:               []string{"src/Kernel/Clock/"},
			ProcessAllowlist:    []string{"tools/Git/GitRunner.php"},
			RawOutputAllowlist:  []string{"ui/copy.php"},
			PolicyExemptionDirs: []string{},
		},
		Policy: PolicyConfig{
			ActorClass:             "Actor",
			HandlerSuffixes:        []string{"Handler", "UseCase"},
			ServiceSuffixes:        []string{"Service"},
			MutatingMethodPrefixes: []string{"create", "update", "delete", "save", "store", "revoke", "grant", "assign", "release", "submit", "approve", "reject", "cancel"},
		},
		FinalClass: FinalClassConfig{
			AbstractExceptionBases: []string{"ProblemException", "DomainException", "RuntimeException", "LogicException"},
		},
		Templates: TemplatesConfig{
			AllowedEchoHelpers: []string{"e", "url", "asset", "component", "slot", "asset_tags"},
		},
		CSS: CSSConfig{
			AllowedLayers:      []string{"tokens", "reset", "base", "layout", "components", "utilities"},
			AllowedBreakpoints: []string{"30rem", "48rem", "64rem", "80rem"},
			AllowedKeywords:    []string{"0", "100%", "auto", "none", "inherit", "initial", "unset", "currentColor", "transparent"},
		},
		AllowedExternalHosts: []string{"https://avatars.githubusercontent.com"},
		Migration: MigrationConfig{
			FilenamePattern:     `^\d{14}_[a-z0-9_]+\.sql$`,
			RequireTimeouts:     true,
			NoTransactionMarker: "-- migrate:no-transaction",
		},
	}
}

// LoadConfig loads defaults, legacy guardrails.config.php (if present), and .slophound.json php_vanilla overrides.
func LoadConfig(repoDir string) (Config, error) {
	if strings.TrimSpace(repoDir) == "" {
		repoDir = "."
	}
	cfg := DefaultConfig()

	baseCfg, err := config.Load(repoDir)
	if err != nil {
		return Config{}, err
	}

	var explicitPHPConfig string
	if baseCfg.PHPVanilla != nil {
		cfg.Enabled = baseCfg.PHPVanilla.Enabled
		explicitPHPConfig = baseCfg.PHPVanilla.ConfigPath
		cfg.ExceptionsPath = baseCfg.PHPVanilla.ExceptionsPath
		cfg.SelectedChecks = append([]string(nil), baseCfg.PHPVanilla.Checks...)
	}

	// Load legacy guardrails.config.php if explicitly configured or present at repo root.
	var phpConfigAbs string
	if explicitPHPConfig != "" {
		resolved, err := confineRepoFile(repoDir, explicitPHPConfig)
		if err != nil {
			return Config{}, fmt.Errorf("php-vanilla config_path: %w", err)
		}
		phpConfigAbs = resolved
	} else {
		candidate := filepath.Join(repoDir, "guardrails.config.php")
		if info, statErr := os.Lstat(candidate); statErr == nil && !info.IsDir() {
			resolved, err := confineRepoFile(repoDir, "guardrails.config.php")
			if err != nil {
				return Config{}, fmt.Errorf("guardrails.config.php: %w", err)
			}
			phpConfigAbs = resolved
		}
	}

	if phpConfigAbs != "" {
		rawPHP, err := os.ReadFile(phpConfigAbs)
		if err != nil {
			return Config{}, fmt.Errorf("read %s: %w", phpConfigAbs, err)
		}
		phpMap, err := ParsePHPConfigArray(string(rawPHP))
		if err != nil {
			return Config{}, fmt.Errorf("parse %s: %w", phpConfigAbs, err)
		}
		applyMapOverrides(&cfg, phpMap)
	}

	// Apply any inline overrides inside .slophound.json "php_vanilla": { ... }.
	slopPath := filepath.Join(repoDir, ".slophound.json")
	if rawJSON, readErr := os.ReadFile(slopPath); readErr == nil {
		var envelope struct {
			PHPVanilla map[string]any `json:"php_vanilla"`
		}
		if json.Unmarshal(rawJSON, &envelope) == nil && envelope.PHPVanilla != nil {
			applyMapOverrides(&cfg, envelope.PHPVanilla)
		}
	}

	// Validate selected checks against known rule IDs.
	for _, id := range cfg.SelectedChecks {
		if !IsKnownCheckID(id) {
			return Config{}, fmt.Errorf("unknown php-vanilla check %q", id)
		}
	}

	// Validate migration filename regex early so malformed patterns fail as config errors.
	if _, err := compileMigrationPattern(cfg.Migration.FilenamePattern); err != nil {
		return Config{}, fmt.Errorf("invalid migration.filenamePattern %q: %w", cfg.Migration.FilenamePattern, err)
	}

	return cfg, nil
}

// confineRepoFile ensures relPath resolves inside repoDir without symlink escape.
func confineRepoFile(repoDir, relPath string) (string, error) {
	if err := config.ValidateRelativePath(relPath, "path"); err != nil {
		return "", err
	}
	rootReal, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		return "", err
	}
	joined := filepath.Join(rootReal, filepath.FromSlash(relPath))
	linfo, err := os.Lstat(joined)
	if err != nil {
		return "", err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("symlink path forbidden: %s", relPath)
	}
	if linfo.IsDir() {
		return "", fmt.Errorf("expected file, got directory: %s", relPath)
	}
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootReal, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository root: %s", relPath)
	}
	return resolved, nil
}

// ParsePHPConfigArray parses a PHP `return [ ... ];` or `return array( ... );` config file without executing PHP.
func ParsePHPConfigArray(src string) (map[string]any, error) {
	tokens := Tokenize(src)
	p := &phpConfigParser{tokens: tokens}
	p.skipIgnored()

	// Expect <?php
	if p.peek().Kind == TokOpenTag {
		p.pos++
		p.skipIgnored()
	}

	// Skip optional declare(...); and use ...; statements before return.
	for !p.eof() {
		tok := p.peek()
		if tok.Kind == TokDeclare || tok.Kind == TokUse {
			p.skipUntilSemicolon()
			p.skipIgnored()
			continue
		}
		if tok.Kind == TokIdent && strings.EqualFold(tok.Text, "return") {
			p.pos++
			p.skipIgnored()
			val, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			m, ok := val.(map[string]any)
			if !ok {
				return nil, errors.New("config file must return an associative array")
			}
			return m, nil
		}
		return nil, fmt.Errorf("unexpected token %q on line %d in PHP config", tok.Text, tok.Line)
	}

	return nil, errors.New("missing return statement in PHP config")
}

type phpConfigParser struct {
	tokens []Token
	pos    int
}

func (p *phpConfigParser) eof() bool {
	return p.pos >= len(p.tokens)
}

func (p *phpConfigParser) peek() Token {
	if p.eof() {
		return Token{}
	}
	return p.tokens[p.pos]
}

func (p *phpConfigParser) skipIgnored() {
	for !p.eof() {
		t := p.tokens[p.pos]
		if IsIgnorable(t) || t.Kind == TokCloseTag {
			p.pos++
			continue
		}
		break
	}
}

func (p *phpConfigParser) skipUntilSemicolon() {
	for !p.eof() {
		t := p.tokens[p.pos]
		p.pos++
		if t.Text == ";" {
			return
		}
	}
}

func (p *phpConfigParser) parseExpr() (any, error) {
	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	for {
		p.skipIgnored()
		if p.eof() || p.peek().Text != "." {
			break
		}
		p.pos++
		p.skipIgnored()
		right, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		ls, ok1 := left.(string)
		rs, ok2 := right.(string)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("string concatenation requires string operands near line %d", p.peek().Line)
		}
		left = ls + rs
	}
	return left, nil
}

func (p *phpConfigParser) parsePrimary() (any, error) {
	p.skipIgnored()
	if p.eof() {
		return nil, errors.New("unexpected end of PHP config")
	}
	tok := p.peek()

	if tok.Text == "[" {
		return p.parseArrayLiteral("]")
	}
	if tok.Kind == TokIdent && strings.EqualFold(tok.Text, "array") {
		p.pos++
		p.skipIgnored()
		if p.eof() || p.peek().Text != "(" {
			return nil, fmt.Errorf("expected '(' after array on line %d", tok.Line)
		}
		return p.parseArrayLiteral(")")
	}
	if tok.Kind == TokConstantString {
		p.pos++
		return unescapePHPString(tok.Text), nil
	}
	if tok.Text == "-" {
		p.pos++
		p.skipIgnored()
		if p.eof() || p.peek().Kind != TokNumber {
			return nil, fmt.Errorf("expected integer after '-' on line %d", tok.Line)
		}
		numTok := p.peek()
		p.pos++
		v, err := strconv.Atoi("-" + strings.ReplaceAll(numTok.Text, "_", ""))
		if err != nil {
			return nil, fmt.Errorf("invalid integer -%s on line %d: %w", numTok.Text, numTok.Line, err)
		}
		return v, nil
	}
	if tok.Kind == TokNumber {
		p.pos++
		clean := strings.ReplaceAll(tok.Text, "_", "")
		if v, err := strconv.Atoi(clean); err == nil {
			return v, nil
		}
		if f, err := strconv.ParseFloat(clean, 64); err == nil {
			return f, nil
		}
		return nil, fmt.Errorf("invalid number %q on line %d", tok.Text, tok.Line)
	}
	if tok.Kind == TokIdent {
		low := strings.ToLower(tok.Text)
		switch low {
		case "true":
			p.pos++
			return true, nil
		case "false":
			p.pos++
			return false, nil
		case "null":
			p.pos++
			return nil, nil
		}
	}

	return nil, fmt.Errorf("unsupported PHP config token %q on line %d", tok.Text, tok.Line)
}

func (p *phpConfigParser) parseArrayLiteral(closeDelim string) (any, error) {
	p.pos++ // consume '[' or '('
	var listItems []any
	assocItems := make(map[string]any)
	hasKeys := false
	hasListOnly := false

	for {
		p.skipIgnored()
		if p.eof() {
			return nil, fmt.Errorf("unclosed PHP array (expected %q)", closeDelim)
		}
		if p.peek().Text == closeDelim {
			p.pos++
			break
		}

		first, err := p.parseExpr()
		if err != nil {
			return nil, err
		}

		p.skipIgnored()
		if !p.eof() && p.peek().Text == "=>" {
			hasKeys = true
			p.pos++
			val, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			keyStr := fmt.Sprintf("%v", first)
			assocItems[keyStr] = val
		} else {
			hasListOnly = true
			listItems = append(listItems, first)
		}

		p.skipIgnored()
		if !p.eof() && p.peek().Text == "," {
			p.pos++
			continue
		}
		if !p.eof() && p.peek().Text == closeDelim {
			p.pos++
			break
		}
		return nil, fmt.Errorf("expected ',' or %q on line %d, got %q", closeDelim, p.peek().Line, p.peek().Text)
	}

	if hasKeys && !hasListOnly {
		return assocItems, nil
	}
	if !hasKeys && !hasListOnly {
		// Empty [] could be either list or map; return []any{} (and callers handle empty slice/map cleanly).
		return []any{}, nil
	}
	if hasKeys && hasListOnly {
		return assocItems, nil
	}
	return listItems, nil
}

func unescapePHPString(raw string) string {
	if len(raw) < 2 {
		return raw
	}
	quote := raw[0]
	inner := raw[1 : len(raw)-1]
	if quote == '\'' {
		var b strings.Builder
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' && i+1 < len(inner) && (inner[i+1] == '\'' || inner[i+1] == '\\') {
				b.WriteByte(inner[i+1])
				i++
				continue
			}
			b.WriteByte(inner[i])
		}
		return b.String()
	}
	if quote == '"' {
		var b strings.Builder
		for i := 0; i < len(inner); i++ {
			if inner[i] == '\\' && i+1 < len(inner) {
				switch inner[i+1] {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '\\', '"', '$':
					b.WriteByte(inner[i+1])
				default:
					b.WriteByte('\\')
					b.WriteByte(inner[i+1])
				}
				i++
				continue
			}
			b.WriteByte(inner[i])
		}
		return b.String()
	}
	return raw
}

func applyMapOverrides(cfg *Config, m map[string]any) {
	if m == nil {
		return
	}

	if sub := getMap(m, "paths"); sub != nil {
		if v, ok := getPathList(sub, "php"); ok {
			cfg.Paths.PHP = v
		}
		if v, ok := getPathList(sub, "source"); ok {
			cfg.Paths.Source = v
		}
		if v, ok := getPathList(sub, "templates"); ok {
			cfg.Paths.Templates = v
		}
		if v, ok := getPathList(sub, "migrations"); ok {
			cfg.Paths.Migrations = v
		}
		if v, ok := getPathList(sub, "css"); ok {
			cfg.Paths.CSS = v
		}
		if v, ok := getPathList(sub, "js"); ok {
			cfg.Paths.JS = v
		}
		if v, ok := getPathList(sub, "html"); ok {
			cfg.Paths.HTML = v
		}
		if v, ok := getPathList(sub, "bin"); ok {
			cfg.Paths.Bin = v
		}
	}

	if v, ok := getString(m, "tokensCssPath", "tokens_css_path"); ok {
		cfg.TokensCSSPath = normalizeSlash(v)
	}
	if sub := getMap(m, "namespaces"); sub != nil {
		if v, ok := getString(sub, "root"); ok {
			cfg.Namespaces.Root = v
		}
		if v, ok := getString(sub, "kernel"); ok {
			cfg.Namespaces.Kernel = v
		}
		if v, ok := getString(sub, "modules"); ok {
			cfg.Namespaces.Modules = v
		}
	}

	if v, ok := getString(m, "kernelDir", "kernel_dir"); ok {
		cfg.KernelDir = normalizeSlash(v)
	}
	if v, ok := getString(m, "modulesDir", "modules_dir"); ok {
		cfg.ModulesDir = normalizeSlash(v)
	}
	if v, ok := getPathList(m, "dataDirs", "data_dirs"); ok {
		cfg.DataDirs = v
	}
	if v, ok := getString(m, "databaseDir", "database_dir"); ok {
		cfg.DatabaseDir = normalizeSlash(v)
	}
	if v, ok := getString(m, "domainSubdir", "domain_subdir"); ok {
		cfg.DomainSubdir = normalizeSlash(v)
	}
	if v, ok := getString(m, "contractsSubdir", "contracts_subdir"); ok {
		cfg.ContractsSubdir = normalizeSlash(v)
	}

	if depMap := getMap(m, "dependsOn", "depends_on"); depMap != nil {
		out := make(map[string][]string, len(depMap))
		for mod, rawDeps := range depMap {
			if list, ok := toStringSlice(rawDeps, false); ok {
				out[mod] = list
			}
		}
		cfg.DependsOn = out
	}

	if v, ok := getRawStringList(m, "moduleAllowedKernelImports", "module_allowed_kernel_imports"); ok {
		cfg.ModuleAllowedKernelImports = v
	}

	if sub := getMap(m, "owners"); sub != nil {
		if v, ok := getPathList(sub, "httpRequest", "http_request"); ok {
			cfg.Owners.HTTPRequest = v
		}
		if v, ok := getPathList(sub, "env"); ok {
			cfg.Owners.Env = v
		}
		if v, ok := getPathList(sub, "clock"); ok {
			cfg.Owners.Clock = v
		}
		if v, ok := getPathList(sub, "processAllowlist", "process_allowlist"); ok {
			cfg.Owners.ProcessAllowlist = v
		}
		if v, ok := getPathList(sub, "rawOutputAllowlist", "raw_output_allowlist"); ok {
			cfg.Owners.RawOutputAllowlist = v
		}
		if v, ok := getPathList(sub, "policyExemptionDirs", "policy_exemption_dirs"); ok {
			cfg.Owners.PolicyExemptionDirs = v
		}
	}

	if sub := getMap(m, "policy"); sub != nil {
		if v, ok := getString(sub, "actorClass", "actor_class"); ok {
			cfg.Policy.ActorClass = v
		}
		if v, ok := getRawStringList(sub, "handlerSuffixes", "handler_suffixes"); ok {
			cfg.Policy.HandlerSuffixes = v
		}
		if v, ok := getRawStringList(sub, "serviceSuffixes", "service_suffixes"); ok {
			cfg.Policy.ServiceSuffixes = v
		}
		if v, ok := getRawStringList(sub, "mutatingMethodPrefixes", "mutating_method_prefixes"); ok {
			cfg.Policy.MutatingMethodPrefixes = v
		}
	}

	if sub := getMap(m, "finalClass", "final_class"); sub != nil {
		if v, ok := getRawStringList(sub, "abstractExceptionBases", "abstract_exception_bases"); ok {
			cfg.FinalClass.AbstractExceptionBases = v
		}
	}

	if sub := getMap(m, "templates"); sub != nil {
		if v, ok := getRawStringList(sub, "allowedEchoHelpers", "allowed_echo_helpers"); ok {
			cfg.Templates.AllowedEchoHelpers = v
		}
	}

	if sub := getMap(m, "css"); sub != nil {
		if v, ok := getRawStringList(sub, "allowedLayers", "allowed_layers"); ok {
			cfg.CSS.AllowedLayers = v
		}
		if v, ok := getRawStringList(sub, "allowedBreakpoints", "allowed_breakpoints"); ok {
			cfg.CSS.AllowedBreakpoints = v
		}
		if v, ok := getRawStringList(sub, "allowedKeywords", "allowed_keywords"); ok {
			cfg.CSS.AllowedKeywords = v
		}
	}

	if v, ok := getRawStringList(m, "allowedExternalHosts", "allowed_external_hosts"); ok {
		cfg.AllowedExternalHosts = v
	}

	if sub := getMap(m, "migration"); sub != nil {
		if v, ok := getString(sub, "filenamePattern", "filename_pattern"); ok {
			cfg.Migration.FilenamePattern = v
		}
		if v, ok := getBool(sub, "requireTimeouts", "require_timeouts"); ok {
			cfg.Migration.RequireTimeouts = v
		}
		if v, ok := getString(sub, "noTransactionMarker", "no_transaction_marker"); ok {
			cfg.Migration.NoTransactionMarker = v
		}
	}
}

func getMap(m map[string]any, keys ...string) map[string]any {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if sub, ok := v.(map[string]any); ok {
				return sub
			}
		}
	}
	return nil
}

func getString(m map[string]any, keys ...string) (string, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if s, ok := v.(string); ok {
				return s, true
			}
		}
	}
	return "", false
}

func getBool(m map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if b, ok := v.(bool); ok {
				return b, true
			}
		}
	}
	return false, false
}

func getPathList(m map[string]any, keys ...string) ([]string, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if list, ok := toStringSlice(v, true); ok {
				return list, true
			}
		}
	}
	return nil, false
}

func getRawStringList(m map[string]any, keys ...string) ([]string, bool) {
	for _, k := range keys {
		if v, exists := m[k]; exists {
			if list, ok := toStringSlice(v, false); ok {
				return list, true
			}
		}
	}
	return nil, false
}

func toStringSlice(raw any, normalizeSlashes bool) ([]string, bool) {
	switch arr := raw.(type) {
	case []any:
		out := make([]string, 0, len(arr))
		for _, item := range arr {
			if s, ok := item.(string); ok && s != "" {
				if normalizeSlashes {
					s = normalizeSlash(s)
				}
				out = append(out, s)
			}
		}
		return out, true
	case []string:
		out := make([]string, 0, len(arr))
		for _, s := range arr {
			if s != "" {
				if normalizeSlashes {
					s = normalizeSlash(s)
				}
				out = append(out, s)
			}
		}
		return out, true
	case map[string]any:
		if len(arr) == 0 {
			return []string{}, true
		}
	}
	return nil, false
}

func normalizeSlash(s string) string {
	return strings.ReplaceAll(s, "\\", "/")
}

// compileMigrationPattern converts an optional PCRE-delimited pattern (e.g. `/^\d{14}_[a-z0-9_]+\.sql$/`) to Go RE2.
func compileMigrationPattern(pat string) (*regexp.Regexp, error) {
	p := strings.TrimSpace(pat)
	if len(p) >= 2 && (p[0] == '/' || p[0] == '#') {
		delim := p[0]
		last := strings.LastIndexByte(p[1:], delim)
		if last >= 0 {
			body := p[1 : 1+last]
			flags := p[2+last:]
			if strings.ContainsRune(flags, 'i') {
				body = "(?i)" + body
			}
			p = body
		}
	}
	return regexp.Compile(p)
}
