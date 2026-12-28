// Package router wires handlers onto HTTP routes.
package router

import (
	"net/http"

	"github.com/aekam27/Semantic/pkg/auth_service"
	"github.com/aekam27/Semantic/pkg/middleware"
)

type Routes struct {
	Auth                     *middleware.Authenticator
	Issue                    *auth_service.Handler
	Mongo, Elastic           http.Handler
	LimitTokens, LimitSearch func(http.Handler) http.Handler
}

// Register only the backends selected at startup.
func NewRouter(routes Routes) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.Handle("POST /v1/generateToken", routes.LimitTokens(http.HandlerFunc(routes.Issue.GenerateToken)))
	mux.Handle("POST /v1/revokeToken", routes.Auth.Middleware(http.HandlerFunc(routes.Auth.Revoke)))
	for path, handler := range map[string]http.Handler{"POST /v1/mget": routes.Mongo, "POST /v1/eget": routes.Elastic} {
		if handler != nil {
			mux.Handle(path, routes.LimitSearch(routes.Auth.Middleware(handler)))
		}
	}
	return middleware.Recover(mux)
}
