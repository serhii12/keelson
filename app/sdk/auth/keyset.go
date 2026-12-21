package auth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// jwksRefreshEvery bounds JWKS fetches. go-oidc's remote key set fetches
// again after every signature failure, so each forged token would cost the
// IdP one request.
const jwksRefreshEvery = time.Minute

const maxJWKSBytes = 1 << 20

// keySet verifies signatures with the IdP's keys and refetches them at most
// once per interval. A token whose kid it has not seen fails until then,
// which is how a key rotation looks for up to one interval.
type keySet struct {
	url    string
	client *http.Client
	every  time.Duration

	mu      sync.Mutex
	keys    map[string]crypto.PublicKey
	fetched time.Time
}

func newKeySet(url string, client *http.Client) *keySet {
	return &keySet{url: url, client: client, every: jwksRefreshEvery}
}

// VerifySignature implements oidc.KeySet.
func (k *keySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	kid, err := keyID(jwt)
	if err != nil {
		return nil, err
	}
	key, err := k.key(ctx, kid)
	if err != nil {
		return nil, err
	}
	return (&oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{key}}).VerifySignature(ctx, jwt)
}

// key returns the key for kid. An unknown kid fetches the set again only
// when the interval has passed. A failed fetch keeps the old keys and still
// counts, so an unreachable IdP is not asked again at once.
func (k *keySet) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key, ok := k.keys[kid]; ok {
		return key, nil
	}
	since := time.Since(k.fetched)
	due := k.fetched.IsZero() || (k.keys == nil && since >= retryInterval) || since >= k.every
	if !due {
		return nil, errUnknownKey
	}
	k.fetched = time.Now()
	got, err := k.fetch(ctx)
	if err != nil {
		return nil, err
	}
	k.keys = got
	if key, ok := got[kid]; ok {
		return key, nil
	}
	return nil, errUnknownKey
}

var errUnknownKey = errors.New("jwks: unknown kid")

func keyID(jwt string) (string, error) {
	head, _, _ := strings.Cut(jwt, ".")
	data, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return "", errors.New("malformed header")
	}
	var h struct {
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(data, &h); err != nil || h.Kid == "" {
		return "", errors.New("kid missing")
	}
	return h.Kid, nil
}

func (k *keySet) fetch(ctx context.Context) (keys map[string]crypto.PublicKey, err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discoveryTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	defer func() {
		if cerr := resp.Body.Close(); err == nil && cerr != nil {
			keys, err = nil, fmt.Errorf("jwks: %w", cerr)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jwks: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJWKSBytes))
	if err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	return parseJWKS(body)
}

// parseJWKS keeps the RSA signing keys by kid. Bearer tokens are RS256 only.
func parseJWKS(body []byte) (map[string]crypto.PublicKey, error) {
	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Use string `json:"use"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("jwks: %w", err)
	}
	keys := map[string]crypto.PublicKey{}
	for _, j := range doc.Keys {
		if j.Kty != "RSA" || j.Kid == "" || (j.Use != "" && j.Use != "sig") {
			continue
		}
		n, nerr := base64.RawURLEncoding.DecodeString(j.N)
		e, eerr := base64.RawURLEncoding.DecodeString(j.E)
		if nerr != nil || eerr != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		exp := int(new(big.Int).SetBytes(e).Int64())
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exp}
		if exp < 3 || pub.N.BitLen() < 2048 {
			continue
		}
		keys[j.Kid] = pub
	}
	if len(keys) == 0 {
		return nil, errors.New("jwks: no RSA signing key")
	}
	return keys, nil
}
