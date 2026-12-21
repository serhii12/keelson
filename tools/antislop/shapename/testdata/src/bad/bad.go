package bad

type UserShape struct{} // want `shapename: "shape" in UserShape`

var shapeOf = 1 // want `shapename: "shape" in shapeOf`

type IUser interface{ Name() string } // want `shapename: IUser uses an I prefix`

type ReaderInterface interface{ Read() } // want `shapename: ReaderInterface repeats "Interface"`

type UserStruct struct{} // want `shapename: UserStruct repeats "Struct"`

type serverImpl struct{} // want `shapename: serverImpl ends in "Impl"`

type Index struct {
	roleMap map[string]bool // want `shapename: roleMap repeats its type with "Map"`
}

func Locals() int {
	userMap := map[string]int{} // want `shapename: userMap repeats its type with "Map"`
	idSlice := []int{}          // want `shapename: idSlice repeats its type with "Slice"`
	nodePtr := new(int)         // want `shapename: nodePtr repeats its type with "Ptr"`
	return len(userMap) + len(idSlice) + *nodePtr
}
