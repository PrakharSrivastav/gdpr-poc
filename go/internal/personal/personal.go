// Package personal holds one Go type per marking type in the database.
// No way of printing a value shows it: fmt (all verbs and flags), slog and encoding/json show a mask,
// or an address when the value sits in an unexported field of another struct, where fmt cannot call
// methods. The only way to the value is Reveal().
package personal

import (
	"database/sql/driver"
	"fmt"
	"log/slog"
)

const mask = "***"

// secret is a struct, not a type defined over string: string(v) on a defined type always compiles
// and reads the value in clear, and on a struct it does not. The value is behind a pointer because
// fmt prints a nested pointer as an address, where it would print the inner fields of a nested
// struct by reflection. A nil pointer is NULL.
type secret struct {
	v *string
}

func (s secret) Reveal() string {
	if s.v == nil {
		return ""
	}
	return *s.v
}
func (s secret) IsNull() bool       { return s.v == nil }
func (secret) String() string       { return mask }
func (secret) LogValue() slog.Value { return slog.StringValue(mask) }

// Format covers every fmt verb, and the flags %+v and %#v, which would otherwise print the fields.
func (secret) Format(f fmt.State, _ rune) { f.Write([]byte(mask)) }

func (secret) MarshalJSON() ([]byte, error) { return []byte(`"` + mask + `"`), nil }
func (secret) MarshalText() ([]byte, error) { return []byte(mask), nil }

// Scan reads a column of the marking type; a NULL gives a value that IsNull.
func (s *secret) Scan(src any) error {
	switch x := src.(type) {
	case nil:
		*s = secret{}
	case string:
		*s = secret{&x}
	case []byte:
		v := string(x)
		*s = secret{&v}
	default:
		return fmt.Errorf("personal: cannot read a %T", src)
	}
	return nil
}

// Value writes the real value to the database; the zero value is NULL.
func (s secret) Value() (driver.Value, error) {
	if s.v == nil {
		return nil, nil
	}
	return *s.v, nil
}

// One type per marking type, so a Text cannot be passed where an Actor goes.
type (
	Text  struct{ secret }
	JSON  struct{ secret }
	Actor struct{ secret }
)

func NewText(v string) Text   { return Text{secret{&v}} }
func NewJSON(v string) JSON   { return JSON{secret{&v}} }
func NewActor(v string) Actor { return Actor{secret{&v}} }
