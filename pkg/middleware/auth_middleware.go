// Package middleware holds the HTTP middleware chain.
package middleware

import (
	"net/http"
	"strings"

	"github.com/aekam27/Semantic/pkg/cache_service"
	"github.com/aekam27/Semantic/pkg/token"
)

type Authenticator struct {
	issuer *token.Issuer
	store  *cache_service.TokenStore
}

func NewAuthenticator(issuer *token.Issuer, store *cache_service.TokenStore) *Authenticator {
	return &Authenticator{issuer: issuer, store: store}
}

// Check the signature locally before hitting Redis. A missing or revoked
// session cannot be rescued by a stale per-process cache.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, ok := bearerToken(r)
		if !ok {
			unauthorized(w)
			return
		}
		claims, err := a.issuer.Parse(raw)
		if err != nil {
			unauthorized(w)
			return
		}
		active, err := a.store.Active(r.Context(), raw, claims.Email)
		if err != nil {
			http.Error(w, "Session store unavailable", http.StatusServiceUnavailable)
			return
		}
		if !active {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "Unauthorized", http.StatusUnauthorized)
}

// Revoke invalidates the authenticated caller's session on all instances.
func (a *Authenticator) Revoke(w http.ResponseWriter, r *http.Request) {
	raw, ok := bearerToken(r)
	if !ok {
		unauthorized(w)
		return
	}
	if err := a.store.Revoke(r.Context(), raw); err != nil {
		http.Error(w, "Session store unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func bearerToken(r *http.Request) (string, bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", false
	}
	scheme, credential, ok := strings.Cut(values[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || credential == "" {
		return "", false
	}
	return credential, true
}
