package ctxcompile

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"strings"
)

// ExtractGo extracts exported types, struct fields, interface methods, const/var names,
// and function signatures from Go source using go/parser while dropping function bodies.
func ExtractGo(relPath string, src []byte, modPath string) FileSummary {
	summary := FileSummary{
		Path:      relPath,
		Language:  "go",
		LineCount: countLines(src),
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, relPath, src, 0)
	if err != nil {
		summary.Declarations = append(summary.Declarations, fmt.Sprintf("// parse error: %v", err))
		return summary
	}

	if file.Name != nil {
		summary.Declarations = append(summary.Declarations, "package "+file.Name.Name)
	}

	for _, imp := range file.Imports {
		impPath := strings.Trim(imp.Path.Value, `"`)
		summary.Imports = append(summary.Imports, impPath)
		if modPath != "" && (impPath == modPath || strings.HasPrefix(impPath, modPath+"/")) {
			relPkg := strings.TrimPrefix(strings.TrimPrefix(impPath, modPath), "/")
			if relPkg == "" {
				relPkg = "."
			}
			summary.LocalImports = append(summary.LocalImports, relPkg)
		}
	}

	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			summary.Declarations = append(summary.Declarations, summarizeGoGenDecl(fset, d)...)
		case *ast.FuncDecl:
			if sig := summarizeGoFuncDecl(fset, d); sig != "" {
				summary.Declarations = append(summary.Declarations, sig)
			}
		}
	}

	return summary
}

func summarizeGoGenDecl(fset *token.FileSet, d *ast.GenDecl) []string {
	var out []string
	switch d.Tok {
	case token.TYPE:
		for _, spec := range d.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}
			out = append(out, summarizeGoTypeSpec(fset, ts))
		}
	case token.CONST, token.VAR:
		var names []string
		for _, spec := range d.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, id := range vs.Names {
				if id.IsExported() {
					names = append(names, id.Name)
				}
			}
		}
		if len(names) > 0 {
			out = append(out, fmt.Sprintf("%s %s", d.Tok.String(), strings.Join(names, ", ")))
		}
	}
	return out
}

func summarizeGoTypeSpec(fset *token.FileSet, ts *ast.TypeSpec) string {
	tparams := ""
	if ts.TypeParams != nil && len(ts.TypeParams.List) > 0 {
		tparams = formatASTNode(fset, ts.TypeParams)
	}
	switch t := ts.Type.(type) {
	case *ast.StructType:
		var fields []string
		if t.Fields != nil {
			for _, f := range t.Fields.List {
				ft := formatASTNode(fset, f.Type)
				if len(f.Names) == 0 {
					fields = append(fields, ft)
					continue
				}
				for _, n := range f.Names {
					if n.IsExported() {
						fields = append(fields, n.Name+" "+ft)
					}
				}
			}
		}
		return fmt.Sprintf("type %s%s struct { %s }", ts.Name.Name, tparams, strings.Join(fields, "; "))
	case *ast.InterfaceType:
		var elems []string
		if t.Methods != nil {
			for _, m := range t.Methods.List {
				mt := formatASTNode(fset, m.Type)
				if len(m.Names) == 0 {
					elems = append(elems, mt)
					continue
				}
				for _, n := range m.Names {
					elems = append(elems, n.Name+strings.TrimPrefix(mt, "func"))
				}
			}
		}
		return fmt.Sprintf("type %s%s interface { %s }", ts.Name.Name, tparams, strings.Join(elems, "; "))
	default:
		eq := " "
		if ts.Assign.IsValid() {
			eq = " = "
		}
		return fmt.Sprintf("type %s%s%s%s", ts.Name.Name, tparams, eq, formatASTNode(fset, ts.Type))
	}
}

func summarizeGoFuncDecl(fset *token.FileSet, fn *ast.FuncDecl) string {
	if fn.Name == nil {
		return ""
	}
	// Keep all exported functions/methods and main/init entrypoints.
	if !fn.Name.IsExported() && fn.Name.Name != "main" {
		return ""
	}
	clone := &ast.FuncDecl{
		Recv: fn.Recv,
		Name: fn.Name,
		Type: fn.Type,
	}
	return oneLineSpaces(formatASTNode(fset, clone))
}

func formatASTNode(fset *token.FileSet, node any) string {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, node); err != nil {
		return ""
	}
	return oneLineSpaces(buf.String())
}

func oneLineSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func countLines(src []byte) int {
	if len(src) == 0 {
		return 0
	}
	n := bytes.Count(src, []byte("\n"))
	if src[len(src)-1] != '\n' {
		n++
	}
	return n
}

func normalizeSlashClean(p string) string {
	return path.Clean(strings.ReplaceAll(p, "\\", "/"))
}
