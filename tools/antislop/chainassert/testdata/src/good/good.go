package good

import "fmt"

func Generic[T any](v T) string {
	if s, ok := any(v).(fmt.Stringer); ok {
		return s.String()
	}
	return ""
}

func GenericPointer[T any](v *T) bool {
	_, ok := any(v).(fmt.Stringer)
	return ok
}

func Once(v any) bool {
	_, ok := v.(fmt.Stringer)
	return ok
}

func FromInterface(s fmt.Stringer) bool {
	_, ok := any(s).(error)
	return ok
}

type Index[K comparable] struct{ keys []K }

func Identity[K comparable](n int) *Index[K] {
	return any(&Index[int]{keys: make([]int, n)}).(*Index[K])
}

func Key[K comparable](n int) K {
	return any(n).(K)
}

func Kind[T any](n int) bool {
	switch any(n).(type) {
	case T:
		return true
	}
	return false
}
