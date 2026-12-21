// Package order is the sort field and direction of a query. Clients choose a
// public name, the business layer gets an opaque field, and only the store
// knows the column.
package order

import (
	"errors"
	"strings"
)

// ErrUnknownField means the sort value names no allowed field.
var ErrUnknownField = errors.New("unknown sort field")

// By is a business sort field and its direction.
type By struct {
	Field string
	Desc  bool
}

// Parse maps a public sort value such as "name" or "-name" through fields,
// which maps public names to business fields. An empty value returns def.
func Parse(fields map[string]string, sort string, def By) (By, error) {
	if sort == "" {
		return def, nil
	}
	public, desc := strings.CutPrefix(sort, "-")
	field, ok := fields[public]
	if !ok {
		return By{}, ErrUnknownField
	}
	return By{Field: field, Desc: desc}, nil
}
