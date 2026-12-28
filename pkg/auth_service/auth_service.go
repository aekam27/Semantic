// Package auth_service issues API tokens for trusted server-side callers.
package auth_service

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/mail"
	"strings"

	"github.com/aekam27/Semantic/pkg/cache_service"
	"github.com/aekam27/Semantic/pkg/token"
	util "github.com/aekam27/Semantic/pkg/utils"
)

type Handler struct {
	issuer *token.Issuer
	store  *cache_service.TokenStore
	key    [32]byte
}

func NewHandler(issuer *token.Issuer, store *cache_service.TokenStore, issuerKey string) *Handler {
	return &Handler{issuer: issuer, store: store, key: sha256.Sum256([]byte(issuerKey))}
}

type Creds struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// The issuer authenticates the user outside this service. Only the issuer
// should hold this key. It is independent of the JWT signing secret.
func (h *Handler) GenerateToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	keys := r.Header.Values("X-API-Key")
	provided := sha256.Sum256([]byte(r.Header.Get("X-API-Key")))
	if len(keys) != 1 || keys[0] == "" || subtle.ConstantTimeCompare(provided[:], h.key[:]) != 1 {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	var creds Creds
	if err := util.DecodeRequest(w, r, &creds); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	creds.Email = strings.TrimSpace(creds.Email)
	address, err := mail.ParseAddress(creds.Email)
	if err != nil || len(creds.Email) > 254 || address.Address != creds.Email {
		http.Error(w, "A valid email is required", http.StatusBadRequest)
		return
	}
	signed, expiry, err := h.issuer.Issue(creds.Email)
	if err != nil {
		http.Error(w, "Token unavailable", http.StatusInternalServerError)
		return
	}
	if err := h.store.Add(r.Context(), signed, creds.Email, expiry); err != nil {
		http.Error(w, "Session store unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"token": signed})
}
