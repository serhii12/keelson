package safehttp_test

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/serhii12/keelson/foundation/safehttp"
)

func TestAllowed(t *testing.T) {
	t.Parallel()
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "169.254.169.254", "0.0.0.0", "100.64.0.1",
		"::ffff:10.0.0.1", "64:ff9b::a00:1", "224.0.0.1", "255.255.255.255",
		"2002:a9fe:a9fe::1", "2002:7f00:1::1", "2001:0:4136:e378:8000:63bf:3fff:fdd2", "::127.0.0.1", "::a9fe:a9fe",
		"::ffff:0:7f00:1", "64:ff9b:1::a9fe:a9fe", "fec0::1", "192.88.99.1",
	}
	for _, s := range blocked {
		if safehttp.Allowed(netip.MustParseAddr(s)) {
			t.Errorf("%s must be blocked", s)
		}
	}

	for _, s := range []string{"1.1.1.1", "2606:4700::1111"} {
		if !safehttp.Allowed(netip.MustParseAddr(s)) {
			t.Errorf("%s must be allowed", s)
		}
	}
}

func TestClientRefusesLoopback(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal"))
	}))
	defer srv.Close()

	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://localhost:"+port, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := safehttp.NewClient(2 * time.Second).Do(req)
	if err == nil {
		if cerr := resp.Body.Close(); cerr != nil {
			t.Error(cerr)
		}
	}
	if !errors.Is(err, safehttp.ErrBlocked) {
		t.Fatalf("hostname resolving to loopback: want ErrBlocked, got %v", err)
	}
}
