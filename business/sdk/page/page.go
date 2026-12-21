// Package page holds keyset pagination with opaque cursors, which stay stable
// under inserts and cost the same on every page, unlike OFFSET.
package page

import (
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"strconv"
	"time"
	"uuid"
)

// MaxLimit is the largest page a client can ask for.
const MaxLimit = 100

// DefaultLimit is the page size when the client does not ask.
const DefaultLimit = 20

// Page is a validated page request.
type Page struct {
	Limit  int
	Cursor Cursor
}

// Cursor marks where the previous page ended.
type Cursor struct {
	Value string `json:"v"`
	ID    string `json:"id"`
}

// IsZero reports whether there is no cursor (the first page).
func (c Cursor) IsZero() bool { return c.ID == "" }

// Parse validates limit and cursor strings from the query.
func Parse(limit, cursor string) (Page, error) {
	p := Page{Limit: DefaultLimit}

	if limit != "" {
		n, err := strconv.Atoi(limit)
		if err != nil || n < 1 || n > MaxLimit {
			return Page{}, errors.New("must be a number from 1 to 100")
		}
		p.Limit = n
	}

	if cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return Page{}, ErrCursor
		}
		if err := json.Unmarshal(data, &p.Cursor); err != nil {
			return Page{}, ErrCursor
		}
		if _, err := uuid.Parse(p.Cursor.ID); err != nil {
			return Page{}, ErrCursor
		}
	}

	return p, nil
}

// ParseTime is Parse for a list sorted by a timestamp. The cursor value
// must be an RFC 3339 time, so a built cursor fails here as a bad request
// and never reaches the database.
func ParseTime(limit, cursor string) (Page, error) {
	p, err := Parse(limit, cursor)
	if err != nil {
		return Page{}, err
	}
	if err := p.Cursor.CheckTime(); err != nil {
		return Page{}, err
	}
	return p, nil
}

// CheckTime reports an error when c is set and its value is not an RFC 3339 time.
func (c Cursor) CheckTime() error {
	if c.IsZero() {
		return nil
	}
	if _, err := time.Parse(time.RFC3339Nano, c.Value); err != nil {
		return ErrCursor
	}
	return nil
}

// ErrCursor means the cursor string is not one this package encoded.
var ErrCursor = errors.New("is not a valid cursor")

// Encode returns the opaque cursor string.
func (c Cursor) Encode() string {
	data, _ := json.Marshal(c) //nolint:errcheck // a struct of two strings always marshals
	return base64.RawURLEncoding.EncodeToString(data)
}
