// Package name is a display name type that can only hold a value that passed Parse.
package name

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxLen is the longest name in characters. api/openapi.json must match it.
const MaxLen = 120

// Name is a validated display name.
type Name struct{ value string }

// Parse trims s and checks it.
func Parse(s string) (Name, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return Name{}, errors.New("must not be empty")
	case utf8.RuneCountInString(s) > MaxLen:
		return Name{}, errors.New("must be at most 120 characters")
	case strings.ContainsFunc(s, unicode.IsControl):
		return Name{}, errors.New("must not contain control characters")
	}
	return Name{value: s}, nil
}

// String returns the name.
func (n Name) String() string { return n.value }
