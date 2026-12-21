package good

import (
	"net/http"
	"testing"
	"time"
)

var fixture func() int

func TestNoPatch(t *testing.T) {
	fixture = func() int { return 1 }
	Debug = true
	clock := time.Now
	clock = time.Now
	_ = clock
	http.DefaultClient = &http.Client{}
}
