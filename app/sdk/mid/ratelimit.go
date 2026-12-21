package mid

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// DefaultMaxKeys is how many buckets a Limiter keeps. At about 200 bytes a
// bucket it caps one limiter near 20 MB.
const DefaultMaxKeys = 100_000

// Limiter holds one token bucket per key in this process. The buckets form
// a least-recently-used list with at most maxKeys entries, so a flood of new
// keys, such as spoofed IPs, cannot grow memory without bound. A key in
// active use stays at the front and keeps its state.
type Limiter struct {
	limit   rate.Limit
	burst   int
	maxKeys int
	mu      sync.Mutex
	keys    map[string]*bucket
	newest  *bucket
	oldest  *bucket
}

type bucket struct {
	key          string
	lim          *rate.Limiter
	seen         time.Time
	newer, older *bucket
}

// NewLimiter allows perSecond requests a second with bursts of burst.
func NewLimiter(perSecond float64, burst int) *Limiter {
	return NewCappedLimiter(perSecond, burst, DefaultMaxKeys)
}

// NewCappedLimiter is NewLimiter with at most maxKeys buckets.
func NewCappedLimiter(perSecond float64, burst, maxKeys int) *Limiter {
	return &Limiter{limit: rate.Limit(perSecond), burst: burst, maxKeys: maxKeys, keys: map[string]*bucket{}}
}

// Len returns how many buckets the limiter holds.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}

// Allow reports whether key may proceed, and how long to wait if not.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := time.Now()

	l.mu.Lock()
	for l.oldest != nil && now.Sub(l.oldest.seen) > 10*time.Minute {
		l.remove(l.oldest)
	}
	b, ok := l.keys[key]
	switch {
	case ok:
		l.unlink(b)
	case len(l.keys) >= l.maxKeys:
		l.remove(l.oldest)
		fallthrough
	default:
		b = &bucket{key: key, lim: rate.NewLimiter(l.limit, l.burst)}
		l.keys[key] = b
	}
	b.seen = now
	l.pushNewest(b)
	l.mu.Unlock()

	res := b.lim.ReserveN(now, 1)
	if d := res.DelayFrom(now); d > 0 {
		res.CancelAt(now)
		return false, d
	}
	return true, 0
}

func (l *Limiter) remove(b *bucket) {
	l.unlink(b)
	delete(l.keys, b.key)
}

func (l *Limiter) unlink(b *bucket) {
	if b.newer != nil {
		b.newer.older = b.older
	} else {
		l.newest = b.older
	}
	if b.older != nil {
		b.older.newer = b.newer
	} else {
		l.oldest = b.newer
	}
	b.newer, b.older = nil, nil
}

func (l *Limiter) pushNewest(b *bucket) {
	b.older = l.newest
	if l.newest != nil {
		l.newest.newer = b
	}
	l.newest = b
	if l.oldest == nil {
		l.oldest = b
	}
}

// KeyFunc returns the bucket key for a request.
type KeyFunc func(ctx context.Context, r *http.Request) string

// ByIP keys on the client address that src picks.
func ByIP(src IPSource) KeyFunc {
	return func(_ context.Context, r *http.Request) string {
		return "ip:" + src.ClientIP(r)
	}
}

// ByAccount keys on tenant and user, so one noisy tenant or user cannot
// starve the others.
func ByAccount() KeyFunc {
	return func(ctx context.Context, _ *http.Request) string {
		p, ok := auth.GetPrincipal(ctx)
		if !ok {
			return "anon"
		}
		return "acct:" + p.TenantID.String() + ":" + p.UserID.String()
	}
}

// ByClient keys bearer callers on tenant and OAuth client, so one agent
// client cannot use up a tenant's other clients. Other callers get no key
// and skip this limiter.
func ByClient() KeyFunc {
	return func(ctx context.Context, _ *http.Request) string {
		p, ok := auth.GetPrincipal(ctx)
		if !ok || p.Kind != auth.KindBearer || p.ClientID == "" {
			return ""
		}
		return "client:" + p.TenantID.String() + ":" + p.ClientID
	}
}

// IPSource picks the client address of a request. Header names the header
// that the edge proxy sets, such as CF-Connecting-IP. It is read only when
// the request reached this host from an address in Trusted, so a client
// that reaches the origin directly cannot pick its own rate limit bucket.
type IPSource struct {
	Header  string
	Trusted []netip.Prefix
}

// ClientIP returns the client address. Hops on a private or loopback
// address are this host's own proxies, such as kamal-proxy, which append
// the address they saw to X-Forwarded-For. The first other hop is the
// edge. Only an edge in Trusted makes Header count.
func (s IPSource) ClientIP(r *http.Request) string {
	peer := remoteIP(r)
	if s.Header == "" {
		return peer.String()
	}
	edge := peer
	if local(peer) {
		for _, hop := range slices.Backward(forwardedFor(r)) {
			edge = hop
			if !local(edge) {
				break
			}
		}
	}
	if local(edge) || !slices.ContainsFunc(s.Trusted, func(p netip.Prefix) bool { return p.Contains(edge) }) {
		return edge.String()
	}
	if v, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get(s.Header))); err == nil {
		return v.Unmap().String()
	}
	return edge.String()
}

func remoteIP(r *http.Request) netip.Addr {
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return ap.Addr().Unmap()
	}
	a, _ := netip.ParseAddr(r.RemoteAddr) //nolint:errcheck // an unparsable address is the zero Addr, a bucket of its own
	return a.Unmap()
}

// forwardedFor returns the X-Forwarded-For hops, nearest last. A hop that
// does not parse ends the list there, because hops left of it are the
// client's own text.
func forwardedFor(r *http.Request) []netip.Addr {
	var raw []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		raw = append(raw, strings.Split(v, ",")...)
	}
	var out []netip.Addr
	for _, s := range slices.Backward(raw) {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil {
			break
		}
		out = append(out, a.Unmap())
	}
	slices.Reverse(out)
	return out
}

func local(a netip.Addr) bool { return a.IsLoopback() || a.IsPrivate() || !a.IsValid() }

// CloudflareRanges are Cloudflare's published edge ranges from
// https://www.cloudflare.com/ips-v4 and /ips-v6, read on 20 Dec 2026.
func CloudflareRanges() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", "108.162.192.0/18",
		"190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// RateLimitRaw is RateLimit by IP for a plain http.Handler, such as the 404
// catch-alls and the web app's files, which skip the app middleware.
func RateLimitRaw(h http.Handler, l *Limiter, src IPSource) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ok, wait := l.Allow("ip:" + src.ClientIP(r)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(max(int(wait.Seconds()), 1)))
			web.WriteProblem(w, http.StatusTooManyRequests, "Too many requests. Retry later.", otel.TraceID(r.Context()))
			return
		}
		h.ServeHTTP(w, r)
	})
}

// RateLimit returns 429 with Retry-After and the RateLimit fields when the
// bucket for key is empty. An empty key skips the limiter.
func RateLimit(l *Limiter, key KeyFunc) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			k := key(ctx, r)
			if k == "" {
				return next(ctx, r)
			}
			if ok, wait := l.Allow(k); !ok {
				e := errs.Errorf(errs.TooManyRequests, "Too many requests. Retry later.")
				e.RetryAfter = wait
				e.RateLimit = l.burst
				return e
			}
			return next(ctx, r)
		}
	}
}
