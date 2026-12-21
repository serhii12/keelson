package bad

func Describe(v any) string {
	switch v.(type) { // want `anyswitch: type check on any parameter v`
	case string:
		return "text"
	}
	if _, ok := v.(int); ok { // want `anyswitch: type check on any parameter v`
		return "number"
	}
	return ""
}

func Later(v interface{}) func() bool {
	return func() bool {
		_, ok := v.(error) // want `anyswitch: type check on any parameter v`
		return ok
	}
}
