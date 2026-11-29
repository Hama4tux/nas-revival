package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// czech reports Czech-only letters; plain-ASCII Czech is not caught (rare, and T skips ASCII anyway).
func czech(s string) bool {
	return strings.ContainsAny(s, "áčďéěíňóřšťúůýžÁČĎÉĚÍŇÓŘŠŤÚŮÝŽ")
}

func strLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

func escape(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// flatten returns the operands of a "+" chain.
func flatten(e ast.Expr, out []ast.Expr) []ast.Expr {
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		return flatten(b.Y, flatten(b.X, out))
	}
	if p, ok := e.(*ast.ParenExpr); ok {
		return flatten(p.X, out)
	}
	return append(out, e)
}

var formatFuncs = map[string]int{"Sprintf": 0, "Errorf": 0, "Fprintf": 1, "Printf": 0, "Appendf": 1}

// sourceTemplates extracts every Czech template from the non-test Go files of the backend.
func sourceTemplates(t *testing.T) map[string]string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{} // template -> first position
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if strings.HasPrefix(d.Name(), "e2e-") || d.Name() == "testdata" || rel == filepath.Join("internal", "i18n") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		done := map[ast.Expr]bool{}
		add := func(tm string, pos token.Pos) {
			if _, ok := out[tm]; !ok {
				out[tm] = rel + ":" + strconv.Itoa(fset.Position(pos).Line)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				i, ok := formatFuncs[sel.Sel.Name]
				if !ok || len(x.Args) <= i {
					return true
				}
				if s, ok := strLit(x.Args[i]); ok && czech(s) {
					add(s, x.Pos())
					done[x.Args[i]] = true
				}
			case *ast.BinaryExpr:
				if x.Op != token.ADD || done[x] {
					return true
				}
				ops := flatten(x, nil)
				var b strings.Builder
				has := false
				for _, o := range ops {
					if s, ok := strLit(o); ok {
						has = has || czech(s)
						b.WriteString(escape(s))
						done[o] = true
					} else {
						b.WriteString("%s")
					}
				}
				markChain(x, done)
				if has {
					add(b.String(), x.Pos())
				}
			case *ast.BasicLit:
				if done[x] {
					return true
				}
				if s, ok := strLit(x); ok && czech(s) {
					add(escape(s), x.Pos())
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for tm := range out {
		if ignored[tm] {
			delete(out, tm)
		}
	}
	return out
}

func markChain(e ast.Expr, done map[ast.Expr]bool) {
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		done[b] = true
		markChain(b.X, done)
		markChain(b.Y, done)
	}
	if p, ok := e.(*ast.ParenExpr); ok {
		markChain(p.X, done)
	}
}

// TestCatalogComplete: every Czech text in the source has an English entry and no entry is stale.
// I18N_MISSING=<file> writes the missing templates (one per line, with their position) for translating.
func TestCatalogComplete(t *testing.T) {
	src := sourceTemplates(t)
	var missing, stale []string
	for tm, pos := range src {
		if _, ok := enCatalog[tm]; !ok {
			missing = append(missing, pos+"\t"+strconv.Quote(tm))
		}
	}
	for tm := range enCatalog {
		if _, ok := src[tm]; !ok {
			stale = append(stale, strconv.Quote(tm))
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if f := os.Getenv("I18N_MISSING"); f != "" {
		if err := os.WriteFile(f, []byte(strings.Join(missing, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if len(missing) > 0 {
		t.Errorf("%d Czech texts without English (I18N_MISSING=file lists them):\n%s", len(missing), strings.Join(first(missing, 20), "\n"))
	}
	if len(stale) > 0 {
		t.Errorf("%d catalog entries no longer in the source:\n%s", len(stale), strings.Join(first(stale, 20), "\n"))
	}
}

func first(s []string, n int) []string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
