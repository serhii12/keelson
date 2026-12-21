package good

import (
	"context"
	"errors"
	"fmt"
)

type key struct{}

func FromContext(ctx context.Context) (string, bool) {
	s, ok := ctx.Value(key{}).(string)
	return s, ok
}

func Recover(fn func()) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
			}
		}
	}()
	fn()
	return nil
}

func IsError(s fmt.Stringer) bool {
	_, ok := s.(error)
	return ok
}

type ID struct{ v string }

func (id *ID) Scan(src any) error {
	s, ok := src.(string)
	if !ok {
		return errors.New("id: not a string")
	}
	id.v = s
	return nil
}

func Callback() func(any) bool {
	return func(v any) bool {
		_, ok := v.(int)
		return ok
	}
}

func IsCloser(s interface{ String() string }) bool {
	_, ok := s.(interface{ Close() error })
	return ok
}

func Is[T any](v any) bool {
	_, ok := v.(T)
	return ok
}
