package mid

import "expvar"

// Counters published on the private debug port at /debug/vars. Observe
// counts requests per route and status class. Panics counts panics.
var (
	requests   = expvar.NewMap("http_requests")
	total      = expvar.NewInt("http_requests_total")
	panics     = expvar.NewInt("panics")
	goroutines = expvar.NewInt("goroutines")
)
