package bad

import "fmt"

type User struct{}

func (*User) String() string { return "" }

func Twice(v any) bool {
	_, ok := v.(fmt.Stringer).(error) // want `chainassert: chained type assertion`
	return ok
}

func Widen(u User) User {
	return any(u).(User) // want `chainassert: converting a User to an interface`
}

func Switch(u User) {
	switch any(u).(type) { // want `chainassert: converting a User to an interface`
	case User:
	}
}

func Stringer(u *User) bool {
	_, ok := interface{}(u).(fmt.Stringer) // want `chainassert: converting a \*User to an interface`
	return ok
}
