// Package logcheck refuses a logging or printing call whose arguments call Reveal() or Open(...). A marked value
// prints masked, so the only way to put one in a log line is to unwrap it first, and that is the call reported.
//
// The check reads each call's own arguments and matches the method name, not the type. Reveal with no argument and
// Open with four arguments count.
//
// Not seen (a miss):
//   - a value unwrapped into a variable first: clear := v.Reveal(); log.Println(clear)
//   - panic, and the builtins print and println
//   - a wrapper function of the team's own around a logger
//   - a method value: f := v.Reveal; log.Println(f())
//   - fmt.Sprintf whose result is logged later
//   - a writer other than standard output or standard error (fmt.Fprintln to a file or a buffer)
//   - a call on an imported package outside its list, for example http.Error
//
// Reported without cause (a false alarm): a method named Reveal() or a four-argument Open on an unrelated type.
//
// A check on types (go/types) removes both lists: it follows the variable and knows which type the method belongs to.
package logcheck

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// BadExample is the source of the example the build check must fail on. It sits in testdata, which the Go build
// ignores, and the web page runs the check on it.
//
//go:embed testdata/bad/bad.go
var BadExample []byte

// Finding is one logging or printing call that has Reveal() or Open(...) in its arguments.
type Finding struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Call string `json:"call"`
}

// printers lists, per package, the calls that write somewhere a person can read. "" matches every function.
var printers = map[string]map[string]bool{
	"log":      {"": true},
	"log/slog": {"": true},
	"fmt":      {"Print": true, "Printf": true, "Println": true, "Errorf": true},
	"errors":   {"New": true},
}

// methods are the names of the logger methods of log and slog, matched on any receiver.
var methods = map[string]bool{
	"Debug": true, "Info": true, "Warn": true, "Error": true, "Log": true, "LogAttrs": true,
	"DebugContext": true, "InfoContext": true, "WarnContext": true, "ErrorContext": true,
	"Print": true, "Printf": true, "Println": true, "Fatal": true, "Fatalf": true, "Fatalln": true,
	"Panic": true, "Panicf": true, "Panicln": true,
}

// CheckSource parses one file and reports its findings. name is only used in the report.
func CheckSource(name string, src []byte) ([]Finding, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, 0)
	if err != nil {
		return nil, err
	}
	pkgs := map[string]string{} // local name -> import path
	for _, im := range f.Imports {
		p := strings.Trim(im.Path.Value, "`\"")
		local := filepath.Base(p)
		if im.Name != nil {
			local = im.Name.Name
		}
		pkgs[local] = p
	}
	var out []Finding
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || !isPrinter(call, pkgs) || !unwraps(call.Args) {
			return true
		}
		start, end := fset.Position(call.Pos()), fset.Position(call.End())
		out = append(out, Finding{File: name, Line: start.Line, Call: strings.Join(strings.Fields(string(src[start.Offset:end.Offset])), " ")})
		return false // the outer call is the finding: its inner calls are not reported again
	})
	return out, nil
}

func isPrinter(call *ast.CallExpr, pkgs map[string]string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if id, ok := sel.X.(*ast.Ident); ok {
		if path, imported := pkgs[id.Name]; imported {
			names := printers[path]
			switch {
			case names[""] || names[sel.Sel.Name]:
				return true
			case path == "fmt" && strings.HasPrefix(sel.Sel.Name, "Fprint"):
				return len(call.Args) > 0 && isStdStream(call.Args[0], pkgs)
			}
			return false
		}
	}
	return methods[sel.Sel.Name]
}

func isStdStream(e ast.Expr, pkgs map[string]string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && pkgs[id.Name] == "os" && (sel.Sel.Name == "Stdout" || sel.Sel.Name == "Stderr")
}

// unwraps tells whether an argument holds a call of Reveal() or of Open(key, table, column, id).
func unwraps(args []ast.Expr) bool {
	found := false
	for _, a := range args {
		ast.Inspect(a, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if s, ok := c.Fun.(*ast.SelectorExpr); ok && (s.Sel.Name == "Reveal" && len(c.Args) == 0 || s.Sel.Name == "Open" && len(c.Args) == 4) {
					found = true
				}
			}
			return !found
		})
	}
	return found
}

// CheckPath checks one file, or every .go file under a folder. A folder named testdata below the given one is
// skipped, so the bad example is only checked when it is named.
func CheckPath(root string) (findings []Finding, files int, err error) {
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".go" {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		got, err := CheckSource(path, src)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		findings = append(findings, got...)
		files++
		return nil
	})
	return findings, files, err
}
