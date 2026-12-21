package bad

type User struct{ Name string }

func Var(u User) string {
	var v any = u
	return v.(User).Name // want `widenassert: v widened a known value to any`
}

func Conversion(u User) string {
	v := any(u)
	got, _ := v.(User) // want `widenassert: v widened a known value to any`
	return got.Name
}

func Switch(u User) {
	v := interface{}(u)
	switch v.(type) { // want `widenassert: v widened a known value to any`
	case User:
	}
}
