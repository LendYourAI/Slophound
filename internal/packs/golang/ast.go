package golang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strings"

	"github.com/LendYourAI/slophound/internal/gitdiff"
	"github.com/LendYourAI/slophound/internal/packs"
	"github.com/LendYourAI/slophound/internal/slop"
)

// inspectFilesAST parses modified .go files on disk using go/parser + go/ast.
// Every added diff line is verified against the file read through symlink-confined
// slop.ReadRepoLines; if the working tree differs from the diff (e.g. --staged or
// historical --head ref) or syntax parsing fails, that path falls back cleanly to
// the diff-line scanner so no finding is ever masked by working-tree desync.
func inspectFilesAST(ctx packs.CheckInput) ([]packs.Finding, map[string]bool) {
	if ctx.Diff == nil || strings.TrimSpace(ctx.RepoDir) == "" {
		return nil, nil
	}

	type fileAdded struct {
		path    string
		added   []gitdiff.AddedLine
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
		fa.added = append(fa.added, al)
		fa.lineIdx[al.Line] = i
	}

	if len(order) == 0 {
		return nil, nil
	}

	handled := make(map[string]bool)
	var findings []packs.Finding

	for _, relPath := range order {
		fa := byFile[relPath]
		norm := packs.NormalizePath(relPath)
		diskLines, ok := slop.ReadRepoLines(ctx.RepoDir, norm)
		if !ok || !diskLinesMatchAdded(diskLines, fa.added) {
			continue
		}
		src := strings.Join(diskLines, "\n")
		fset := token.NewFileSet()
		fileAST, err := parser.ParseFile(fset, norm, src, 0)
		if err != nil {
			continue
		}
		handled[relPath] = true
		findings = append(findings, analyzeParsedGoFile(ctx, fset, fileAST, relPath, fa.lineIdx)...)
	}

	return findings, handled
}

func diskLinesMatchAdded(diskLines []string, added []gitdiff.AddedLine) bool {
	for _, al := range added {
		if al.Line < 1 || al.Line > len(diskLines) {
			return false
		}
		if strings.TrimRight(diskLines[al.Line-1], "\r") != strings.TrimRight(al.Text, "\r") {
			return false
		}
	}
	return true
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
						if idx < len(vs.Values) {
							pkgDynamicSQLVars[name.Name] = isDynamicSQLExpr(vs.Values[idx], pkgDynamicSQLVars)
						}
					}
				}
			}
		}
	}

	var findings []packs.Finding

	var walkWithScope func(root ast.Node, scopeVars map[string]bool)
	walkWithScope = func(root ast.Node, scopeVars map[string]bool) {
		ast.Inspect(root, func(n ast.Node) bool {
			if n == nil {
				return false
			}
			switch node := n.(type) {
			case *ast.AssignStmt:
				for _, rhs := range node.Rhs {
					walkWithScope(rhs, scopeVars)
				}
				for _, lhs := range node.Lhs {
					if _, isIdent := lhs.(*ast.Ident); !isIdent {
						walkWithScope(lhs, scopeVars)
					}
				}
				for idx, lhs := range node.Lhs {
					ident, ok := lhs.(*ast.Ident)
					if !ok || idx >= len(node.Rhs) {
						continue
					}
					if node.Tok == token.ADD_ASSIGN {
						scopeVars[ident.Name] = scopeVars[ident.Name] || isDynamicConcat(node.Rhs[idx], scopeVars)
					} else {
						scopeVars[ident.Name] = isDynamicSQLExpr(node.Rhs[idx], scopeVars)
					}
				}
				return false

			case *ast.ValueSpec:
				for _, val := range node.Values {
					walkWithScope(val, scopeVars)
				}
				for idx, name := range node.Names {
					if idx < len(node.Values) {
						scopeVars[name.Name] = isDynamicSQLExpr(node.Values[idx], scopeVars)
					}
				}
				return false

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
				callLn := fset.Position(node.Pos()).Line
				callIdx, callAdded := addedIdx[callLn]

				if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "panic" {
					if callAdded && !isTestFile && !isCLIEntry && !packs.IsSuppressed(ctx, callIdx, "GO-PROD-PANIC") {
						findings = append(findings, packs.Finding{
							RuleID:   "GO-PROD-PANIC",
							Severity: "error",
							Path:     relPath,
							Line:     callLn,
							Message:  "panic() in production library code; return an explicit error instead",
						})
					}
					return true
				}

				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}

				if callAdded {
					if pkgIdent, ok := sel.X.(*ast.Ident); ok {
						switch pkgIdent.Name {
						case "context":
							if !isTestFile && sel.Sel.Name == "TODO" {
								if !packs.IsSuppressed(ctx, callIdx, "GO-TODO-CONTEXT") {
									findings = append(findings, packs.Finding{
										RuleID:   "GO-TODO-CONTEXT",
										Severity: "error",
										Path:     relPath,
										Line:     callLn,
										Message:  "propagate caller context instead of context.TODO()",
									})
								}
							}
						case "http":
							if !isTestFile {
								switch sel.Sel.Name {
								case "Get", "Post", "PostForm", "Head", "ListenAndServe", "ListenAndServeTLS":
									if !packs.IsSuppressed(ctx, callIdx, "GO-DEFAULT-HTTP") {
										findings = append(findings, packs.Finding{
											RuleID:   "GO-DEFAULT-HTTP",
											Severity: "error",
											Path:     relPath,
											Line:     callLn,
											Message:  "default HTTP client/helper lacks explicit timeouts; use explicit http.Client/http.Server",
										})
									}
								}
							}
						}
					}
				}

				switch sel.Sel.Name {
				case "Query", "QueryRow", "Exec", "QueryContext", "QueryRowContext", "ExecContext":
					argIdx := 0
					if strings.HasSuffix(sel.Sel.Name, "Context") {
						argIdx = 1
					}
					if argIdx < len(node.Args) && isDynamicSQLExpr(node.Args[argIdx], scopeVars) {
						reportLn, reportIdx, found := matchCallOrArgLine(fset, callLn, node.Args[argIdx], addedIdx)
						if found && !packs.IsSuppressed(ctx, reportIdx, "GO-SQL-SPRINTF") {
							findings = append(findings, packs.Finding{
								RuleID:   "GO-SQL-SPRINTF",
								Severity: "error",
								Path:     relPath,
								Line:     reportLn,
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
			walkWithScope(decl, pkgDynamicSQLVars)
			continue
		}
		fnVars := make(map[string]bool, len(pkgDynamicSQLVars))
		for k, v := range pkgDynamicSQLVars {
			fnVars[k] = v
		}
		if fn.Body != nil {
			walkWithScope(fn.Body, fnVars)
		}
	}

	return dedupLineFindings(findings)
}

func matchCallOrArgLine(fset *token.FileSet, callLn int, arg ast.Expr, addedIdx map[int]int) (int, int, bool) {
	if idx, ok := addedIdx[callLn]; ok {
		return callLn, idx, true
	}
	start := fset.Position(arg.Pos()).Line
	end := fset.Position(arg.End()).Line
	for ln := start; ln <= end; ln++ {
		if idx, ok := addedIdx[ln]; ok {
			return ln, idx, true
		}
	}
	return 0, 0, false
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
			return isDynamicConcat(e.X, dynamicVars) || isDynamicConcat(e.Y, dynamicVars)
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

func isDynamicConcat(expr ast.Expr, dynamicVars map[string]bool) bool {
	if expr == nil {
		return false
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		return false
	case *ast.BinaryExpr:
		return isDynamicConcat(e.X, dynamicVars) || isDynamicConcat(e.Y, dynamicVars)
	case *ast.ParenExpr:
		return isDynamicConcat(e.X, dynamicVars)
	case *ast.Ident:
		_ = dynamicVars
		return true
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
