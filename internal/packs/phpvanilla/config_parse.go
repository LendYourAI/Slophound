package phpvanilla

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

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
