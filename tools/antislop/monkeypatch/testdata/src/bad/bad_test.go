package bad

import (
	"net/http"
	"testing"
	"time"
)

func TestPatch(t *testing.T) {
	now = func() time.Time { return time.Time{} } // want `monkeypatch: test replaces package-level now`
	store = nil                                   // want `monkeypatch: test replaces package-level store`
	http.DefaultTransport = nil                   // want `monkeypatch: test replaces package-level DefaultTransport`
}
