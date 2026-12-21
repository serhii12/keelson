// Package debug serves pprof and expvar for the private debug listener.
package debug

import (
	"expvar"
	"net/http"
	"net/http/pprof"
)

// Mux returns the debug routes on a new mux. http.DefaultServeMux is not used,
// so a dependency cannot add a handler to it, and importing pprof cannot
// expose it on the public listener.
func Mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("/debug/pprof/", pprof.Index)
	m.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	m.HandleFunc("/debug/pprof/profile", pprof.Profile)
	m.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	m.HandleFunc("/debug/pprof/trace", pprof.Trace)
	m.Handle("/debug/vars", expvar.Handler())
	return m
}
