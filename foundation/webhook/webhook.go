// Package webhook signs and verifies webhook bodies with the header
// "t=<unix seconds>,v1=<hex HMAC-SHA256 of t.body>".
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Errors returned by Verify.
var (
	ErrMalformed = errors.New("webhook: malformed signature header")
	ErrStale     = errors.New("webhook: timestamp outside tolerance")
	ErrSignature = errors.New("webhook: signature mismatch")
)

// Sign returns the signature header for body at time t.
func Sign(secret []byte, t time.Time, body []byte) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	return "t=" + ts + ",v1=" + hex.EncodeToString(mac(secret, ts, body))
}

// Verify checks header against the raw body. A timestamp further than
// tolerance from now is rejected so a captured request cannot be replayed.
func Verify(secret []byte, header string, body []byte, now time.Time, tolerance time.Duration) error {
	var ts string
	var sigs [][]byte

	for part := range strings.SplitSeq(header, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			return ErrMalformed
		}
		switch k {
		case "t":
			ts = v
		case "v1":
			sig, err := hex.DecodeString(v)
			if err != nil {
				return ErrMalformed
			}
			sigs = append(sigs, sig)
		}
	}
	if ts == "" || len(sigs) == 0 {
		return ErrMalformed
	}

	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return ErrMalformed
	}
	if d := now.Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
		return ErrStale
	}

	want := mac(secret, ts, body)
	for _, sig := range sigs { // several v1 values allow secret rotation
		if hmac.Equal(sig, want) {
			return nil
		}
	}
	return ErrSignature
}

func mac(secret []byte, ts string, body []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(ts))
	m.Write([]byte("."))
	m.Write(body)
	return m.Sum(nil)
}

// Sender posts signed events. Give it a client from safehttp, because the
// subscriber picks the URL.
type Sender struct {
	Client *http.Client
}

// ErrStatus is returned when the receiver answers with a status other than 2xx.
var ErrStatus = errors.New("webhook: receiver did not answer 2xx")

// Send posts body to target with the signature, event id and event type
// headers. The error never holds the URL, because a URL can carry a token.
func (s Sender) Send(ctx context.Context, target string, secret []byte, id, event string, body []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return errors.New("webhook: the subscription URL is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "keelson-webhooks/1")
	req.Header.Set("Webhook-Id", id)
	req.Header.Set("Webhook-Event", event)
	req.Header.Set("Webhook-Signature", Sign(secret, time.Now(), body))

	resp, err := s.Client.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return fmt.Errorf("webhook: send: %w", err)
	}
	_, err = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if cerr := resp.Body.Close(); err == nil {
		err = cerr
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%w: %d", ErrStatus, resp.StatusCode)
	}
	if err != nil {
		return fmt.Errorf("webhook: read response: %w", err)
	}
	return nil
}
