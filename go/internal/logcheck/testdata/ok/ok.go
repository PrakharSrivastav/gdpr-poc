// Package ok holds calls the build check lets through. It sits in testdata, so the Go build ignores it.
package ok

import (
	"log"
	"log/slog"

	"gdprpoc/internal/personal"
)

// masked logs the value itself: it prints as ***, so no Reveal() or Open(...) is called.
func masked(email personal.Text) {
	log.Printf("lookup for %s", email)
	slog.Info("lookup", "email", email)
}

// firstIntoAVariable is the limit of the check: the value is unwrapped on its own line, so the log call has no
// Reveal() in its arguments and is not seen. A check on types would follow the variable.
func firstIntoAVariable(email personal.Text) {
	clear := email.Reveal()
	log.Printf("lookup for %s", clear)
}
