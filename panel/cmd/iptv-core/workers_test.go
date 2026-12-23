package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// TestRunnersStopWhenMoved (#147): every background runner iptv-core starts
// goes through the move's workers (mainmove.Workers), so a panel that moved
// to another server runs none of them. Only what a moved panel still needs
// is started with the process context: its web server, the host's metrics,
// the settings reload and the update check.
func TestRunnersStopWhenMoved(t *testing.T) {
	keep := map[string]bool{
		"sysMon.Run": true, // the host's metrics (the moved panel's status)
		"set.Run":    true, // the settings reload (read only)
		"upd.Run":    true, // the update check
		"func":       true, // the web server (ListenAndServe)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	gated := 0
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt:
			name := "func"
			if sel, ok := n.Call.Fun.(*ast.SelectorExpr); ok {
				if x, ok := sel.X.(*ast.Ident); ok {
					name = x.Name + "." + sel.Sel.Name
				}
			}
			if !keep[name] {
				t.Errorf("%s: go %s: start it with workers.Go (a moved panel must not run it)", fset.Position(n.Pos()), name)
			}
			if name == "func" && !strings.Contains(goBody(n), "srv") {
				t.Errorf("%s: a goroutine other than the web server's: start it with workers.Go", fset.Position(n.Pos()))
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Go" {
				if x, ok := sel.X.(*ast.Ident); ok && x.Name == "workers" {
					gated++
				}
			}
		}
		return true
	})
	// newsletters, billing, API hooks, plans, mail, provider logins,
	// downloads, restreams, origin, backups, the guide … (main.go)
	if gated < 30 {
		t.Errorf("only %d runners go through workers.Go", gated)
	}
}

// goBody: the names in a goroutine literal (its body names what it runs).
func goBody(n *ast.GoStmt) string {
	lit, ok := n.Call.Fun.(*ast.FuncLit)
	if !ok {
		return ""
	}
	var b strings.Builder
	ast.Inspect(lit, func(m ast.Node) bool {
		if id, ok := m.(*ast.Ident); ok {
			b.WriteString(id.Name + " ")
		}
		return true
	})
	return b.String()
}
