package golang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/LendYourAI/slophound/internal/packs"
)

// inspectFilesAST parses modified .go files on disk using go/parser + go/ast.
// Only files that exist on disk and parse without syntax errors are marked handled;
// unparseable or synthetic in-memory diffs cleanly fall back to line-based scanning.
func inspectFilesAST(ctx packs.CheckInput) ([]packs.Finding, map[string]bool) {
	if ctx.Diff == nil || strings.TrimSpace(ctx.RepoDir) == "" {
		return nil, nil
	}

	type fileAdded struct {
		path    string
		lineIdx map[int]int
	}
	var order []string
	byFile := make(map[string]*fileAdded)

	for i, al := range ctx.Diff.AddedLines {
		norm := packs.NormalizePath(al.Path)
		if packs.IsTestdata(norm) || !strings.HasSuffix(strings.ToLower(path.Base(norm)), ".go") {
			continue
		}
		fa, ok := byFile[al.Path]
		if !ok {
			fa = &fileAdded{path: al.Path, lineIdx: make(map[int]int)}
			byFile[al.Path] = fa
			order = append(order, al.Path)
		}
		fa.lineIdx[al.Line] = i
	}

	if len(order) == 0 {
		return nil, nil
	}

	handled := make(map[string]bool)
	var findings []packs.Finding

	for _, relPath := range order {
		fa := byFile[relPath]
		absPath := filepath.Join(ctx.RepoDir, filepath.FromSlash(packs.NormalizePath(relPath)))
		src, err := os.ReadFile(absPath)
		if err != nil {
			continue
		}
		fset := token.NewFileSet()
		fileAST, err := parser.ParseFile(fset, absPath, src, 0)
		if err != nil {
			continue
		}
		handled[relPath] = true
		findings = append(findings, analyzeParsedGoFile(ctx, fset, fileAST, relPath, fa.lineIdx)...)
	}

	return findings, handled
}

func analyzeParsedGoFile(
	ctx packs.CheckInput,
	fset *token.FileSet,
	file *ast.File,
	relPath string,
	addedIdx map[int]int,
) []packs.Finding {
	norm := packs.NormalizePath(relPath)
	lowNorm := strings.ToLower(norm)
	isTestFile := strings.HasSuffix(lowNorm, "_test.go")
	isCLIEntry := path.Base(lowNorm) == "main.go" || packs.HasPathSegment(lowNorm, "cmd")

	pkgDynamicSQLVars := make(map[string]bool)
	for _, decl := range file.Decls {
		if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.VAR {
			for _, spec := range gen.Specs {
				if vs, ok := spec.(*ast.ValueSpec); ok {
					for idx, name := range vs.Names {
						if idx < len(vs.Values) && isDynamicSQLExpr(vs.Values[idx], nil) {
							pkgDynamicSQLVars[name.Name] = true
						}
					}
				}
			}
		}
	}

	var findings []packs.Finding

	inspectSubtree := func(root ast.Node, dynamicSQLVars map[string]bool) {
		ast.Inspect(root, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.SelectorExpr:
				if selIdent, ok := node.X.(*ast.Ident); ok && selIdent.Name == "http" && node.Sel.Name == "DefaultClient" {
					if !isTestFile {
						ln := fset.Position(node.Pos()).Line
						if idx, ok := addedIdx[ln]; ok && !packs.IsSuppressed(ctx, idx, "GO-DEFAULT-HTTP") {
							findings = append(findings, packs.Finding{
								RuleID:   "GO-DEFAULT-HTTP",
								Severity: "error",
								Path:     relPath,
								Line:     ln,
								Message:  "default HTTP client/helper lacks explicit timeouts; construct &http.Client{Timeout: ...}",
							})
						}
					}
				}
			case *ast.CallExpr:
				ln := fset.Position(node.Pos()).Line
				idx, isAdded := addedIdx[ln]
				if !isAdded {
					return true
				}

				// Direct ident calls: panic(...)
				if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "panic" {
					if !isTestFile && !isCLIEntry && !packs.IsSuppressed(ctx, idx, "GO-PROD-PANIC") {
						findings = append(findings, packs.Finding{
							RuleID:   "GO-PROD-PANIC",
							Severity: "error",
							Path:     relPath,
							Line:     ln,
							Message:  "panic() in production library code; return an explicit error instead",
						})
					}
					return true
				}

				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}

				// Package-qualified calls (context.*, http.*)
				if pkgIdent, ok := sel.X.(*ast.Ident); ok {
					switch pkgIdent.Name {
					case "context":
						if !isTestFile && sel.Sel.Name == "TODO" {
							if !packs.IsSuppressed(ctx, idx, "GO-TODO-CONTEXT") {
								findings = append(findings, packs.Finding{
									RuleID:   "GO-TODO-CONTEXT",
									Severity: "error",
									Path:     relPath,
									Line:     ln,
									Message:  "propagate caller context instead of context.TODO()",
								})
							}
						}
					case "http":
						if !isTestFile {
							switch sel.Sel.Name {
							case "Get", "Post", "PostForm", "Head", "ListenAndServe", "ListenAndServeTLS":
								if !packs.IsSuppressed(ctx, idx, "GO-DEFAULT-HTTP") {
									findings = append(findings, packs.Finding{
										RuleID:   "GO-DEFAULT-HTTP",
										Severity: "error",
										Path:     relPath,
										Line:     ln,
										Message:  "default HTTP client/helper lacks explicit timeouts; use explicit http.Client/http.Server",
									})
								}
							}
						}
					}
				}

				// Method calls: db.Query / QueryRow / Exec / *Context
				switch sel.Sel.Name {
				case "Query", "QueryRow", "Exec", "QueryContext", "QueryRowContext", "ExecContext":
					argIdx := 0
					if strings.HasSuffix(sel.Sel.Name, "Context") {
						argIdx = 1
					}
					if argIdx < len(node.Args) && isDynamicSQLExpr(node.Args[argIdx], dynamicSQLVars) {
						if !packs.IsSuppressed(ctx, idx, "GO-SQL-SPRINTF") {
							findings = append(findings, packs.Finding{
								RuleID:   "GO-SQL-SPRINTF",
								Severity: "error",
								Path:     relPath,
								Line:     ln,
								Message:  "dynamic SQL constructed with fmt.Sprintf/concatenation; use bound parameters ($1)",
							})
						}
					}
				}
			}
			return true
		})
	}

	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			// Inspect package-level GenDecls (e.g., package var httpClient = http.DefaultClient).
			inspectSubtree(decl, pkgDynamicSQLVars)
			continue
		}
		fnVars := make(map[string]bool, len(pkgDynamicSQLVars))
		for k, v := range pkgDynamicSQLVars {
			fnVars[k] = v
		}
		ast.Inspect(fn, func(n ast.Node) bool {
			switch stmt := n.(type) {
			case *ast.AssignStmt:
				for idx, lhs := range stmt.Lhs {
					if idx >= len(stmt.Rhs) {
						continue
					}
					if ident, ok := lhs.(*ast.Ident); ok && isDynamicSQLExpr(stmt.Rhs[idx], nil) {
						fnVars[ident.Name] = true
					}
				}
			case *ast.ValueSpec:
				for idx, name := range stmt.Names {
					if idx < len(stmt.Values) && isDynamicSQLExpr(stmt.Values[idx], nil) {
						fnVars[name.Name] = true
					}
				}
			}
			return true
		})
		inspectSubtree(fn, fnVars)
	}

	// Suppress duplicate GO-DEFAULT-HTTP when both http.DefaultClient and http.DefaultClient.Get occur on same line.
	return dedupLineFindings(findings)
}

func isDynamicSQLExpr(expr ast.Expr, dynamicVars map[string]bool) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && id.Name == "fmt" && sel.Sel.Name == "Sprintf" {
				return true
			}
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return containsNonLiteralExpr(e.X) || containsNonLiteralExpr(e.Y)
		}
	case *ast.Ident:
		if dynamicVars != nil && dynamicVars[e.Name] {
			return true
		}
	case *ast.ParenExpr:
		return isDynamicSQLExpr(e.X, dynamicVars)
	}
	return false
}

func containsNonLiteralExpr(expr ast.Expr) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		return false
	case *ast.BinaryExpr:
		return containsNonLiteralExpr(e.X) || containsNonLiteralExpr(e.Y)
	case *ast.ParenExpr:
		return containsNonLiteralExpr(e.X)
	default:
		return true
	}
}

func dedupLineFindings(in []packs.Finding) []packs.Finding {
	seen := make(map[string]bool, len(in))
	out := make([]packs.Finding, 0, len(in))
	for _, f := range in {
		k := f.RuleID + "|" + f.Path + "|" + itoaSimple(f.Line)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, f)
	}
	return out
}

func itoaSimple(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
