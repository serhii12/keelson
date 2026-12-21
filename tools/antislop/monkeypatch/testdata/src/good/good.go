package good

import "time"

var now = time.Now

var Debug bool

func init() {
	now = time.Now
}
