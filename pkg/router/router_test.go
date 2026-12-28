package router

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/aekam27/Semantic/pkg/auth_service"
	"github.com/aekam27/Semantic/pkg/cache_service"
	"github.com/aekam27/Semantic/pkg/dao"
	"github.com/aekam27/Semantic/pkg/middleware"
	"github.com/aekam27/Semantic/pkg/semantic_search_service"
	"github.com/aekam27/Semantic/pkg/token"
)

const (
	issuerKey   = "example-issuer-key-long-enough-for-tests"
	credentials = `{"email":"user@example.com"}`
	query       = `{"searchIndex":"docs","path":"embedding","text":" hello ","limit":5,"project":"title"}`
)

type stubDAO struct {
	results []bson.M
	err     error
	search  dao.VectorSearch
}

func (s *stubDAO) VectorFind(_ context.Context, q dao.VectorSearch) ([]bson.M, error) {
	s.search = q
	return s.results, s.err
}

func newTestServer(t *testing.T, backend *stubDAO, embeddingURL string, limit int) http.Handler {
	t.Helper()
	issuer, err := token.NewIssuer([]byte("a-test-secret-that-is-long-enough-32"), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := cache_service.NewTokenStore(client)
	routes := Routes{
		Auth: middleware.NewAuthenticator(issuer, store), Issue: auth_service.NewHandler(issuer, store, issuerKey),
		LimitTokens: middleware.RateLimit(client, "issue", limit), LimitSearch: middleware.RateLimit(client, "search", limit),
		Mongo: &semantic_search_service.Handler{DAO: backend, EmbeddingURL: embeddingURL, Client: http.DefaultClient},
	}
	if backend != nil {
		routes.Elastic = &semantic_search_service.Handler{DAO: backend, EmbeddingURL: embeddingURL, Client: http.DefaultClient, FixedIndex: "docs"}
	}
	return NewRouter(routes)
}

func post(h http.Handler, path, body, key, raw, encoding string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/"+path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("X-API-Key", key)
	}
	if raw != "" {
		req.Header.Set("Authorization", "Bearer "+raw)
	}
	req.Header.Set("Accept-Encoding", encoding)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func issue(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := post(h, "generateToken", credentials, issuerKey, "", "")
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("issue: %d %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["token"] == "" {
		t.Fatal("no token")
	}
	return body["token"]
}

func TestHealthAndDisabledBackend(t *testing.T) {
	h := newTestServer(t, nil, "", 10)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 || rec.Body.String() != `{"status":"ok"}` {
		t.Fatal("health check failed")
	}
	if got := post(h, "eget", query, "", "", "").Code; got != 404 {
		t.Errorf("disabled endpoint = %d", got)
	}
}

func TestRequiresCredentials(t *testing.T) {
	h := newTestServer(t, &stubDAO{}, "", 10)
	for _, key := range []string{"", "wrong"} {
		if got := post(h, "generateToken", credentials, key, "", "").Code; got != 401 {
			t.Errorf("issuance = %d", got)
		}
	}
	for _, path := range []string{"mget", "eget", "revokeToken"} {
		if got := post(h, path, query, issuerKey, "", "").Code; got != 401 {
			t.Errorf("%s = %d", path, got)
		}
	}
}

func TestInvalidCredentials(t *testing.T) {
	h := newTestServer(t, nil, "", 20)
	for _, body := range []string{`{}`, "not json", `{"email":" "}`, `{"email":"invalid"}`, `{"email":"a@b","extra":1}`, credentials + "{}", credentials + strings.Repeat(" ", 65536)} {
		if got := post(h, "generateToken", body, issuerKey, "", "").Code; got != 400 {
			t.Errorf("bad input = %d", got)
		}
	}
}

func TestAuthenticatedSearchRoundTrip(t *testing.T) {
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]string
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil || m["name"] != "hello" || r.Header.Get("Authorization") != "" {
			t.Error("wrong embedding request")
		}
		_, _ = io.WriteString(w, `{"vector_embedding":[0.1,0.2,0.3]}`)
	}))
	defer embed.Close()
	backend := &stubDAO{results: []bson.M{{"title": "a result"}}}
	h := newTestServer(t, backend, embed.URL, 30)
	raw := issue(t, h)
	for _, route := range []string{"mget", "eget"} {
		for _, format := range []string{"gzip", "br, gzip;q=0.7", "", "gzip;q=0", "notgzip"} {
			rec := post(h, route, query, "", raw, format)
			if rec.Code != 200 {
				t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
			}
			s := backend.search
			if len(s.QueryVector) != 3 || s.QueryVector[1] != 0.2 || s.Limit != 5 || s.Project != "title" || s.Path != "embedding" || s.SearchIndex != "docs" {
				t.Errorf("search=%+v", s)
			}
			var r io.Reader = rec.Body
			compressed := rec.Header().Get("Content-Encoding") == "gzip"
			if compressed != (format == "gzip" || format == "br, gzip;q=0.7") {
				t.Errorf("wrong encoding for %q", format)
			}
			if compressed {
				gz, err := gzip.NewReader(r)
				if err != nil {
					t.Fatal(err)
				}
				defer gz.Close()
				r = gz
			}
			data, err := io.ReadAll(r)
			if err != nil || string(data) != `{"data":[{"title":"a result"}]}` {
				t.Fatalf("results %q %v", data, err)
			}
		}
	}
	backend.results = nil
	if body := post(h, "eget", `{"path":"a.b","text":"hello"}`, "", raw, "").Body.String(); body != `{"data":[]}` {
		t.Errorf("empty search: %s", body)
	}
	backend.err = errors.New("private backend error")
	if rec := post(h, "mget", query, "", raw, ""); rec.Code != 502 || strings.Contains(rec.Body.String(), "private") {
		t.Error("invalid backend error handling")
	}
	if rec := post(h, "revokeToken", "", "", raw, ""); rec.Code != 204 {
		t.Errorf("revoke = %d", rec.Code)
	}
	if rec := post(h, "mget", query, "", raw, ""); rec.Code != 403 {
		t.Errorf("revoked search = %d", rec.Code)
	}
}

func TestRejectBeforeEmbedding(t *testing.T) {
	h := newTestServer(t, &stubDAO{}, "", 30)
	raw := issue(t, h)
	for _, body := range []string{"", `{}`, query + " garbage", query + "{}", `{"searchIndex":"docs","path":"x","text":"   "}`,
		`{"text":"a","path":"a"}`, `{"searchIndex":"docs","text":"hello"}`, strings.Replace(query, "embedding", "$a", 1), strings.Replace(query, "title", "*", 1), strings.Replace(query, "hello", strings.Repeat("a", 8193), 1), strings.Replace(query, "limit", "unknown", 1)} {
		if got := post(h, "mget", body, "", raw, "").Code; got != 400 {
			t.Errorf("invalid search status = %d for %.100s", got, body)
		}
	}
	if got := post(h, "eget", strings.Replace(query, "docs", "other", 1), "", raw, "").Code; got != 400 {
		t.Error("unconfigured Elasticsearch index allowed")
	}
}

func TestInvalidEmbeddings(t *testing.T) {
	for _, response := range []string{`not json`, `{}`, `{"vector_embedding":[]}`, `{"vector_embedding":[null]}`, `{"vector_embedding":["string"]}`, "offline"} {
		t.Run(response, func(t *testing.T) {
			embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if response == "offline" {
					w.WriteHeader(503)
				}
				_, _ = io.WriteString(w, response)
			}))
			defer embed.Close()
			backend := &stubDAO{}
			h := newTestServer(t, backend, embed.URL, 30)
			if rec := post(h, "mget", query, "", issue(t, h), ""); rec.Code != 502 || backend.search.Path != "" {
				t.Fatalf("bad embedding status %d or backend called", rec.Code)
			}
		})
	}
}

func TestSeparateBudgets(t *testing.T) {
	h := newTestServer(t, &stubDAO{}, "", 1)
	raw := issue(t, h)
	if got := post(h, "generateToken", credentials, issuerKey, "", "").Code; got != 429 {
		t.Fatal(got)
	}
	if got := post(h, "mget", "{}", "", raw, "").Code; got != 400 {
		t.Fatal(got)
	}
	if got := post(h, "eget", query, "", raw, "").Code; got != 429 {
		t.Fatal(got)
	}
	if got := post(h, "revokeToken", "", "", raw, "").Code; got != 204 {
		t.Fatal(got)
	}
}
