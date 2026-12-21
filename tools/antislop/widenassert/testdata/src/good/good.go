package good

import (
	"context"
	"fmt"
)

type User struct{}

func Reassigned(u User, other any) User {
	var v any = u
	v = other
	got, _ := v.(User)
	return got
}

func FromCall(ctx context.Context) string {
	v := ctx.Value(User{})
	s, _ := v.(string)
	return s
}

func Param(v any) bool {
	_, ok := v.(User)
	return ok
}

func Addressed(u User, set func(*any)) bool {
	var v any = u
	set(&v)
	_, ok := v.(User)
	return ok
}

func Generic[T any](t T) bool {
	v := any(t)
	_, ok := v.(fmt.Stringer)
	return ok
}

func FromInterface(s fmt.Stringer) bool {
	var v any = s
	_, ok := v.(error)
	return ok
}
