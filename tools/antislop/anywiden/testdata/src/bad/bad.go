package bad

type User struct{}

var Default any = User{} // want `anywiden: storing a User in Default of type any`

func Local(u User) any {
	var v any = u // want `anywiden: storing a User in v of type any`
	return v
}

func Assign(id int) any {
	var v any
	if id > 0 {
		v = id // want `anywiden: storing a int in v of type any`
	}
	return v
}

func Constant() any {
	var v interface{} = 5 // want `anywiden: storing a int in v of type any`
	return v
}
