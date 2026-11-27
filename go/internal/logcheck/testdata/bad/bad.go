// Package bad is an example for the build check: every log call below has Reveal() or Open(...) in its arguments.
// It sits in testdata, so the Go build ignores it.
package bad

import (
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"

	"gdprpoc/internal/personal"
)

func lookup(e personal.Text, s personal.Encrypted, k personal.Key, t, c string) error {
	log.Printf("%s", e.Reveal())
	slog.Info("e", e.Reveal())
	fmt.Println(s.Open(k, t, c, 1))
	fmt.Fprintln(os.Stderr, e.Reveal())
	_ = fmt.Errorf("%s", e.Reveal())
	return errors.New(e.Reveal())
}
