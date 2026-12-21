package good

type User struct{}

func Nil() any {
	var v any
	v = nil
	return v
}

func FromInterface(err error) any {
	var v any = err
	return v
}

func Precise(u User) User {
	v := u
	return v
}

func Field(u User) any {
	var s struct{ V any }
	s.V = u
	return s
}

func Generic[T any](t T) any {
	var v any = t
	return v
}
