package mid_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/serhii12/keelson/app/sdk/mid"
)

func TestLimiterKeepsAtMostMaxKeys(t *testing.T) {
	t.Parallel()
	l := mid.NewCappedLimiter(0.001, 1, 100)
	if ok, _ := l.Allow("hot"); !ok {
		t.Fatal("the first request must pass")
	}
	for i := range 10_000 {
		l.Allow("spoofed-" + strconv.Itoa(i))
		if ok, _ := l.Allow("hot"); ok {
			t.Fatalf("after %d new keys the busy key got a fresh bucket; a flood must not reset an active limit", i+1)
		}
	}
	if n := l.Len(); n > 100 {
		t.Fatalf("the limiter holds %d buckets, want at most 100", n)
	}
}

func TestClientIPTrustsTheHeaderOnlyFromTheEdge(t *testing.T) {
	t.Parallel()
	src := mid.IPSource{Header: "CF-Connecting-IP", Trusted: mid.CloudflareRanges()}
	for _, tc := range []struct {
		name, remote, xff, header, want string
	}{
		{"a client that reaches the origin directly", "198.51.100.7:4000", "", "1.2.3.4", "198.51.100.7"},
		{"a client on loopback with no proxy", "127.0.0.1:4000", "", "1.2.3.4", "127.0.0.1"},
		{"a client through the local proxy, spoofing an edge hop", "172.18.0.2:4000", "173.245.48.5, 198.51.100.7", "1.2.3.4", "198.51.100.7"},
		{"the edge straight to the app", "173.245.48.5:4000", "", "1.2.3.4", "1.2.3.4"},
		{"the edge through the local proxy", "172.18.0.2:4000", "173.245.48.5", "1.2.3.4", "1.2.3.4"},
		{"the edge with a header that is no address", "173.245.48.5:4000", "", "not-an-ip", "173.245.48.5"},
		{"an IPv6 edge", "[2606:4700::1]:4000", "", "2001:db8::9", "2001:db8::9"},
	} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("CF-Connecting-IP", tc.header)
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		if got := src.ClientIP(r); got != tc.want {
			t.Errorf("%s: ClientIP = %s, want %s", tc.name, got, tc.want)
		}
	}
}
