package webhook_test

import (
	"errors"
	"testing"
	"time"

	"github.com/serhii12/keelson/foundation/webhook"
)

func TestVerify(t *testing.T) {
	t.Parallel()
	secret := []byte("whsec_test")
	body := []byte(`{"id":"evt_1"}`)
	now := time.Unix(1_800_000_000, 0)
	good := webhook.Sign(secret, now, body)

	tests := []struct {
		name   string
		header string
		body   []byte
		now    time.Time
		want   error
	}{
		{"valid", good, body, now, nil},
		{"tampered-body", good, []byte(`{"id":"evt_2"}`), now, webhook.ErrSignature},
		{"stale", good, body, now.Add(6 * time.Minute), webhook.ErrStale},
		{"future", good, body, now.Add(-6 * time.Minute), webhook.ErrStale},
		{"malformed", "garbage", body, now, webhook.ErrMalformed},
		{"no-sig", "t=1800000000", body, now, webhook.ErrMalformed},
		{"bad-hex", "t=1800000000,v1=zz", body, now, webhook.ErrMalformed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := webhook.Verify(secret, tt.header, tt.body, tt.now, 5*time.Minute)
			if !errors.Is(err, tt.want) {
				t.Fatalf("want %v, got %v", tt.want, err)
			}
		})
	}
}
