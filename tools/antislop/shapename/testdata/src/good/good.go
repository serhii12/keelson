package good

import "sync"

type IPResolver interface{ Resolve() string }

type IDGenerator interface{ Next() int }

type Bitmap []byte

var heatMap = "chart title"

type Server struct{ sync.Mutex }

type Impl struct{}

func Locals() int {
	users := map[string]int{}
	ids := []int{}
	return len(users) + len(ids)
}

type node interface{ nodeImpl() }

var unsafePointer = new(int)
