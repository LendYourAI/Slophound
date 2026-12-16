package ctxcompile

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	rsUseRe      = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?use\s+([^;]+);`)
	rsModRe      = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?mod\s+([A-Za-z0-9_]+)\s*;`)
	rsDeclRe     = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:async\s+|unsafe\s+|const\s+|extern(?:\s+"[^"]+")?\s+)*(fn|struct|enum|trait|type|const|static)\s+(.+)$`)
	rsImplRe     = regexp.MustCompile(`^impl(?:<[^>]+>)?\s+(.+?)\s*\{`)
	tsImportRe   = regexp.MustCompile(`^import\b.*?\s+from\s+['"]([^'"]+)['"]`)
	tsSideImpRe  = regexp.MustCompile(`^import\s+['"]([^'"]+)['"]`)
	tsDeclRe     = regexp.MustCompile(`^export\s+(?:default\s+)?(?:declare\s+)?(?:abstract\s+)?(?:async\s+)?(interface|type|class|enum|function|const|let)\s+(.+)$`)
	tsMethodRe   = regexp.MustCompile(`^(?:public|private|protected|readonly|static|async|\s)*(?:async\s+)?([A-Za-z_$][A-Za-z0-9_$]*)\s*\(([^)]*)\)(?:\s*:\s*([^;{]+))?`)
	pyImportRe   = regexp.MustCompile(`^import\s+(.+)$`)
	pyFromImpRe  = regexp.MustCompile(`^from\s+(\.{0,3}[A-Za-z0-9_.]*)\s+import\s+(.+)$`)
	pyClassRe    = regexp.MustCompile(`^class\s+([A-Za-z_][A-Za-z0-9_]*(?:\([^)]*\))?)\s*:`)
	pyDefRe      = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*\s*\([^)]*\)(?:\s*->\s*[^:]+)?)\s*:`)
	sqlStmtRe    = regexp.MustCompile(`(?i)^(CREATE\s+(?:OR\s+REPLACE\s+)?(?:UNIQUE\s+)?(?:TABLE|INDEX|VIEW|MATERIALIZED\s+VIEW|TYPE|FUNCTION|TRIGGER)|ALTER\s+TABLE|DROP\s+(?:TABLE|INDEX|VIEW|TYPE))\b(.*)$`)
	svelteScrRe  = regexp.MustCompile(`(?is)<script[^>]*>(.*?)</script>`)
	mdHeadingRe  = regexp.MustCompile(`^#{1,3}\s+.+$`)
	svelteTagRe  = regexp.MustCompile(`<(slot|[A-Z][A-Za-z0-9_]*)\b`)
)

// ExtractFile dispatches to the appropriate deterministic structural extractor by extension.
func ExtractFile(relPath string, src []byte, modPath string) FileSummary {
	ext := strings.ToLower(path.Ext(relPath))
	switch ext {
	case ".go":
		return ExtractGo(relPath, src, modPath)
	case ".rs":
		return ExtractRust(relPath, src)
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return ExtractTSJS(relPath, src)
	case ".svelte":
		return ExtractSvelte(relPath, src)
	case ".py", ".pyi":
		return ExtractPython(relPath, src)
	case ".sql":
		return ExtractSQL(relPath, src)
	default:
		return ExtractFallback(relPath, src)
	}
}

// ExtractRust extracts Rust module/use imports and pub item signatures without bodies.
func ExtractRust(relPath string, src []byte) FileSummary {
	summary := FileSummary{Path: relPath, Language: "rust", LineCount: countLines(src)}
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	inBlockComment := false
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		trimmed, inBlockComment = stripLineAndBlockComment(trimmed, inBlockComment)
		if trimmed == "" {
			continue
		}
		if m := rsUseRe.FindStringSubmatch(trimmed); m != nil {
			useTarget := strings.TrimSpace(m[1])
			summary.Imports = append(summary.Imports, useTarget)
			if strings.HasPrefix(useTarget, "crate::") || strings.HasPrefix(useTarget, "super::") || strings.HasPrefix(useTarget, "self::") {
				summary.LocalImports = append(summary.LocalImports, useTarget)
			}
			continue
		}
		if m := rsModRe.FindStringSubmatch(trimmed); m != nil {
			summary.LocalImports = append(summary.LocalImports, "mod:"+m[1])
			summary.Declarations = append(summary.Declarations, trimmed)
			continue
		}
		if m := rsImplRe.FindStringSubmatch(trimmed); m != nil {
			summary.Declarations = append(summary.Declarations, "impl "+strings.TrimSpace(m[1]))
			continue
		}
		isTop := raw != "" && raw[0] != ' ' && raw[0] != '\t'
		isPub := strings.HasPrefix(trimmed, "pub ") || strings.HasPrefix(trimmed, "pub(")
		if (isTop || isPub) && rsDeclRe.MatchString(trimmed) {
			sig := trimBodyBrace(trimmed)
			if isPub || strings.HasPrefix(trimmed, "struct ") || strings.HasPrefix(trimmed, "enum ") || strings.HasPrefix(trimmed, "trait ") {
				summary.Declarations = append(summary.Declarations, sig)
			}
		}
	}
	return summary
}

// ExtractTSJS extracts TypeScript/JavaScript imports, exports, and class/interface signatures.
func ExtractTSJS(relPath string, src []byte) FileSummary {
	summary := FileSummary{Path: relPath, Language: "ts", LineCount: countLines(src)}
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	inBlock := false
	inClass := false
	classBraceDepth := 0

	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		trimmed, inBlock = stripLineAndBlockComment(trimmed, inBlock)
		if trimmed == "" {
			continue
		}
		if m := tsImportRe.FindStringSubmatch(trimmed); m != nil {
			summary.Imports = append(summary.Imports, m[1])
			if strings.HasPrefix(m[1], ".") {
				summary.LocalImports = append(summary.LocalImports, m[1])
			}
			continue
		}
		if m := tsSideImpRe.FindStringSubmatch(trimmed); m != nil {
			summary.Imports = append(summary.Imports, m[1])
			if strings.HasPrefix(m[1], ".") {
				summary.LocalImports = append(summary.LocalImports, m[1])
			}
			continue
		}
		if tsDeclRe.MatchString(trimmed) {
			sig := trimBodyBrace(trimmed)
			summary.Declarations = append(summary.Declarations, sig)
			if strings.Contains(sig, "class ") || strings.Contains(sig, "interface ") {
				if strings.Contains(trimmed, "{") && !strings.Contains(trimmed, "}") {
					inClass = true
					classBraceDepth = strings.Count(trimmed, "{") - strings.Count(trimmed, "}")
				}
			}
			continue
		}
		if inClass {
			if classBraceDepth == 1 && !strings.HasPrefix(trimmed, "}") && !strings.HasPrefix(trimmed, "return ") {
				if mm := tsMethodRe.FindStringSubmatch(trimmed); mm != nil && mm[1] != "if" && mm[1] != "for" && mm[1] != "switch" {
					ret := ""
					if strings.TrimSpace(mm[3]) != "" {
						ret = ": " + strings.TrimSpace(mm[3])
					}
					summary.Declarations = append(summary.Declarations, fmt.Sprintf("  %s(%s)%s", mm[1], oneLineSpaces(mm[2]), ret))
				}
			}
			classBraceDepth += strings.Count(trimmed, "{") - strings.Count(trimmed, "}")
			if classBraceDepth <= 0 {
				inClass = false
				classBraceDepth = 0
			}
		}
	}
	return summary
}

// ExtractSvelte extracts script imports/exports plus component tag references from .svelte files.
func ExtractSvelte(relPath string, src []byte) FileSummary {
	summary := FileSummary{Path: relPath, Language: "svelte", LineCount: countLines(src)}
	text := string(src)
	for _, m := range svelteScrRe.FindAllStringSubmatch(text, -1) {
		sub := ExtractTSJS(relPath, []byte(m[1]))
		summary.Imports = append(summary.Imports, sub.Imports...)
		summary.LocalImports = append(summary.LocalImports, sub.LocalImports...)
		summary.Declarations = append(summary.Declarations, sub.Declarations...)
	}
	seenTags := make(map[string]bool)
	for _, tm := range svelteTagRe.FindAllStringSubmatch(text, -1) {
		tag := tm[1]
		if !seenTags[tag] {
			seenTags[tag] = true
			summary.Declarations = append(summary.Declarations, "<"+tag+">")
		}
	}
	return summary
}

// ExtractPython extracts Python imports, classes, and function signatures without bodies.
func ExtractPython(relPath string, src []byte) FileSummary {
	summary := FileSummary{Path: relPath, Language: "python", LineCount: countLines(src)}
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := pyImportRe.FindStringSubmatch(trimmed); m != nil {
			summary.Imports = append(summary.Imports, strings.TrimSpace(m[1]))
			continue
		}
		if m := pyFromImpRe.FindStringSubmatch(trimmed); m != nil {
			mod := strings.TrimSpace(m[1])
			summary.Imports = append(summary.Imports, mod)
			if strings.HasPrefix(mod, ".") {
				summary.LocalImports = append(summary.LocalImports, mod)
			}
			continue
		}
		indent := len(raw) - len(strings.TrimLeft(raw, " \t"))
		if indent <= 4 {
			if m := pyClassRe.FindStringSubmatch(trimmed); m != nil {
				summary.Declarations = append(summary.Declarations, "class "+m[1])
				continue
			}
			if m := pyDefRe.FindStringSubmatch(trimmed); m != nil {
				prefix := ""
				if indent > 0 {
					prefix = "  "
				}
				if strings.HasPrefix(trimmed, "async ") {
					prefix += "async "
				}
				summary.Declarations = append(summary.Declarations, prefix+"def "+oneLineSpaces(m[1]))
			}
		}
	}
	return summary
}

// ExtractSQL summarizes DDL statements in SQL migration files while stripping comments and DML noise.
func ExtractSQL(relPath string, src []byte) FileSummary {
	summary := FileSummary{Path: relPath, Language: "sql", LineCount: countLines(src)}
	lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	var current strings.Builder
	inBlock := false

	flush := func() {
		stmt := oneLineSpaces(current.String())
		current.Reset()
		if stmt == "" {
			return
		}
		if sqlStmtRe.MatchString(stmt) {
			if len(stmt) > 180 {
				stmt = stmt[:177] + "..."
			}
			summary.Declarations = append(summary.Declarations, stmt)
		}
	}

	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		trimmed, inBlock = stripSQLComment(trimmed, inBlock)
		if trimmed == "" {
			continue
		}
		if current.Len() > 0 {
			current.WriteByte(' ')
		}
		current.WriteString(trimmed)
		if strings.HasSuffix(trimmed, ";") {
			flush()
		}
	}
	flush()
	return summary
}

// ExtractFallback emits a minimal path/heading summary for non-code files.
func ExtractFallback(relPath string, src []byte) FileSummary {
	summary := FileSummary{
		Path:      relPath,
		Language:  strings.TrimPrefix(strings.ToLower(path.Ext(relPath)), "."),
		LineCount: countLines(src),
	}
	if summary.Language == "" {
		summary.Language = "text"
	}
	if summary.Language == "md" {
		for _, ln := range strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n") {
			tr := strings.TrimSpace(ln)
			if mdHeadingRe.MatchString(tr) {
				summary.Declarations = append(summary.Declarations, tr)
				if len(summary.Declarations) >= 12 {
					break
				}
			}
		}
	}
	return summary
}

func trimBodyBrace(line string) string {
	idx := strings.IndexByte(line, '{')
	if idx >= 0 {
		return strings.TrimSpace(line[:idx])
	}
	return strings.TrimSuffix(strings.TrimSpace(line), ";")
}

func stripLineAndBlockComment(trimmed string, inBlock bool) (string, bool) {
	if inBlock {
		if end := strings.Index(trimmed, "*/"); end >= 0 {
			return strings.TrimSpace(trimmed[end+2:]), false
		}
		return "", true
	}
	if idx := strings.Index(trimmed, "/*"); idx >= 0 {
		if end := strings.Index(trimmed[idx+2:], "*/"); end >= 0 {
			rest := strings.TrimSpace(trimmed[:idx] + " " + trimmed[idx+2+end+2:])
			return stripLineAndBlockComment(rest, false)
		}
		return strings.TrimSpace(trimmed[:idx]), true
	}
	if strings.HasPrefix(trimmed, "//") {
		return "", false
	}
	return trimmed, false
}

func stripSQLComment(trimmed string, inBlock bool) (string, bool) {
	if inBlock {
		if end := strings.Index(trimmed, "*/"); end >= 0 {
			return strings.TrimSpace(trimmed[end+2:]), false
		}
		return "", true
	}
	if strings.HasPrefix(trimmed, "--") {
		return "", false
	}
	if idx := strings.Index(trimmed, "/*"); idx >= 0 {
		if end := strings.Index(trimmed[idx+2:], "*/"); end >= 0 {
			return strings.TrimSpace(trimmed[:idx] + " " + trimmed[idx+2+end+2:]), false
		}
		return strings.TrimSpace(trimmed[:idx]), true
	}
	return trimmed, false
}
