// Command logcheck refuses a logging or printing call whose arguments call Reveal() or Open(...). It matches the
// method name, not the type; the package comment of internal/logcheck lists what it does not see.
// Usage: logcheck <file or folder>...
// Exit 0: none found. Exit 1: at least one found, printed as file:line: call. Exit 2: a file cannot be read, or
// no Go file was read at all (a wrong path must not pass).
package main

import (
	"fmt"
	"os"

	"gdprpoc/internal/logcheck"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: logcheck <file or folder>...")
		os.Exit(2)
	}
	var found []logcheck.Finding
	checked := 0
	for _, root := range os.Args[1:] {
		got, n, err := logcheck.CheckPath(root)
		if err != nil {
			fmt.Fprintln(os.Stderr, "logcheck:", err)
			os.Exit(2)
		}
		found, checked = append(found, got...), checked+n
	}
	if checked == 0 {
		fmt.Fprintln(os.Stderr, "logcheck: no Go file was read")
		os.Exit(2)
	}
	for _, f := range found {
		fmt.Printf("%s:%d: %s\n", f.File, f.Line, f.Call)
	}
	if len(found) > 0 {
		fmt.Printf("LOG CHECK FAILED: %d log calls call Reveal() or Open(...) in their arguments (%d files read)\n", len(found), checked)
		os.Exit(1)
	}
	fmt.Printf("LOG CHECK OK: no log call has Reveal() or Open(...) in its arguments (%d files read)\n", checked)
}
