package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"github.com/aekam27/Semantic/pkg/cache_service"
	"github.com/aekam27/Semantic/pkg/token"
)

var testSecret = []byte("a-test-secret-that-is-long-enough-32")

func newTestAuth(t *testing.T) (*Authenticator, *token.Issuer, *cache_service.TokenStore) {
	t.Helper()
	issuer, err := token.NewIssuer(testSecret, 15*time.Minute)
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := cache_service.NewTokenStore(client)
	return NewAuthenticator(issuer, store), issuer, store
}

// issue mints a token and records it in the store, mirroring what the token
// endpoint does.
func issue(t *testing.T, issuer *token.Issuer, store *cache_service.TokenStore, email string) string {
	t.Helper()
	signed, expiresAt, err := issuer.Issue(email)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if err := store.Add(context.Background(), signed, email, expiresAt); err != nil {
		t.Fatal(err)
	}
	return signed
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
}

func TestMiddlewareAllowsValidToken(t *testing.T) {
	auth, issuer, store := newTestAuth(t)
	signed := issue(t, issuer, store, "user@example.com")

	req := httptest.NewRequest(http.MethodPost, "/v1/mget", nil)
	req.Header.Set("Authorization", "Bearer "+signed)
	rec := httptest.NewRecorder()

	auth.Middleware(okHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestMiddlewareRejectsMalformedHeaders(t *testing.T) {
	auth, _, _ := newTestAuth(t)

	cases := []struct {
		name   string
		header string
		want   int
	}{
		{"absent", "", http.StatusUnauthorized},
		{"no scheme", "sometoken", http.StatusUnauthorized},
		{"empty credential", "Bearer ", http.StatusUnauthorized},
		{"wrong scheme", "Basic abcdef", http.StatusUnauthorized},
		{"unknown token", "Bearer not-a-real-token", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/mget", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()

			auth.Middleware(okHandler()).ServeHTTP(rec, req)

			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}

// A token signed with a different secret must not pass, even if its raw string
// somehow appears in the store.
func TestMiddlewareRejectsForeignSignature(t *testing.T) {
	auth, _, store := newTestAuth(t)

	other, err := token.NewIssuer([]byte("a-different-secret-also-long-enough!"), time.Minute)
	if err != nil {
		t.Fatalf("NewIssuer: %v", err)
	}
	signed, expiresAt, err := other.Issue("attacker@example.com")
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if err := store.Add(context.Background(), signed, "attacker@example.com", expiresAt); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/mget", nil)
	req.Header.Set("Authorization", "Bearer "+signed)
	rec := httptest.NewRecorder()

	auth.Middleware(okHandler()).ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestUnregisteredMismatchedRevokedAndUnavailable(t *testing.T) {
	auth, issuer, store := newTestAuth(t)
	ctx := context.Background()
	raw, expiry, err := issuer.Issue("user@example.com")
	if err != nil {
		t.Fatal(err)
	}
	check := func(ctx context.Context, expected int) {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, "POST", "/v1/mget", nil)
		req.Header.Set("Authorization", "Bearer "+raw)
		rec := httptest.NewRecorder()
		auth.Middleware(okHandler()).ServeHTTP(rec, req)
		if rec.Code != expected {
			t.Errorf("got %d want %d", rec.Code, expected)
		}
	}
	check(ctx, 403)
	if err = store.Add(ctx, raw, "other@example.com", expiry); err != nil {
		t.Fatal(err)
	}
	check(ctx, 403)
	if err = store.Add(ctx, raw, "user@example.com", expiry); err != nil {
		t.Fatal(err)
	}
	check(ctx, 200)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	check(canceled, 503)
	if err = store.Revoke(ctx, raw); err != nil {
		t.Fatal(err)
	}
	check(ctx, 403)
}

func TestRateLimitAcrossInstances(t *testing.T) {
	server := miniredis.RunT(t)
	makeLimiter := func(group string) http.Handler {
		client := redis.NewClient(&redis.Options{Addr: server.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		return RateLimit(client, group, 2)(okHandler())
	}
	a, b, other := makeLimiter("search"), makeLimiter("search"), makeLimiter("issue")
	call := func(h http.Handler, ip, forwarded string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/", nil)
		req.RemoteAddr = ip
		req.Header.Set("X-Forwarded-For", forwarded)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("status = %d want %d", rec.Code, want)
		}
		if want == 429 && rec.Header().Get("Retry-After") == "" {
			t.Error("missing retry delay")
		}
	}
	call(a, "127.0.0.1:2000", "", 200)
	call(b, "127.0.0.1:3000", "", 200)
	server.FastForward(30 * time.Second)
	call(a, "127.0.0.1:4000", "192.0.2.1", 429)
	call(other, "127.0.0.1:2000", "", 200)
	call(a, "[::1]:5000", "", 200)
	server.FastForward(31 * time.Second)
	call(b, "127.0.0.1:3000", "", 200)
}
