package repository

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Все обращения к базе в postgres*.go обязаны получать SQL как константу (или литерал),
// а не строку, собранную из данных. Тест разбирает исходники и ловит конкатенацию,
// fmt.Sprintf и любые переменные в первом SQL-аргументе.
var sqlMethods = map[string]int{ // имя метода -> индекс аргумента с SQL
	"QueryContext": 1, "QueryRowContext": 1, "ExecContext": 1, "PrepareContext": 1,
}

func TestSQLIsNeverBuiltFromData(t *testing.T) {
	fset := token.NewFileSet()
	files := []string{"postgres.go", "postgres_posts.go"}
	checked := 0
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		consts := map[string]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			// Только объявленные через const: переменную (var) подменить в рантайме можно.
			if gd, ok := n.(*ast.GenDecl); ok && gd.Tok == token.CONST {
				for _, sp := range gd.Specs {
					for _, id := range sp.(*ast.ValueSpec).Names {
						consts[id.Name] = true
					}
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			idx, ok := sqlMethods[sel.Sel.Name]
			if !ok || idx >= len(call.Args) {
				return true
			}
			checked++
			if !isConstSQL(call.Args[idx], consts) {
				t.Errorf("%s: %s: SQL must be a literal or a const (or a concatenation of those), not built at runtime",
					fset.Position(call.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
	if checked < 8 {
		t.Fatalf("only %d SQL calls found: the lint would prove nothing", checked)
	}
}

func isConstSQL(e ast.Expr, consts map[string]bool) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return v.Kind == token.STRING
	case *ast.Ident:
		return consts[v.Name]
	case *ast.BinaryExpr: // "..." + константа + "..."
		return v.Op == token.ADD && isConstSQL(v.X, consts) && isConstSQL(v.Y, consts)
	}
	return false
}

func TestSQLLintCatchesDynamicSQL(t *testing.T) {
	// Самопроверка линта: опасные формы должны определяться как «не константа».
	for _, src := range []string{`"SELECT * FROM t WHERE a=" + id`, `fmt.Sprintf("SELECT %s", x)`, `query`} {
		e, err := parser.ParseExpr(src)
		if err != nil {
			t.Fatal(err)
		}
		if isConstSQL(e, map[string]bool{"sqlOK": true}) {
			t.Errorf("%s was accepted", src)
		}
	}
	for _, src := range []string{`sqlOK`, "`SELECT `+sqlOK+` FROM t`"} {
		e, _ := parser.ParseExpr(src)
		if !isConstSQL(e, map[string]bool{"sqlOK": true}) {
			t.Errorf("%s rejected", src)
		}
	}
}
