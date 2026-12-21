// Package secret provides a string type that prints, logs and marshals as a
// placeholder instead of its value.
package secret

import (
	"fmt"
	"log/slog"
)

const redacted = "[REDACTED]"

// String holds a secret value that only Reveal returns.
type String struct {
	v string
}

// New wraps a secret value.
func New(v string) String { return String{v: v} }

// Reveal returns the secret value.
func (s String) Reveal() string { return s.v }

// IsZero reports whether the secret is empty.
func (s String) IsZero() bool { return s.v == "" }

// String implements fmt.Stringer.
func (String) String() string { return redacted }

// GoString implements fmt.GoStringer, which %#v uses.
func (String) GoString() string { return redacted }

// Format implements fmt.Formatter.
func (String) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte(redacted)) }

// LogValue implements slog.LogValuer.
func (String) LogValue() slog.Value { return slog.StringValue(redacted) }

// MarshalText implements encoding.TextMarshaler, which JSON also uses.
func (String) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// MarshalJSON implements json.Marshaler.
func (String) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
