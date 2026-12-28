package dao

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aekam27/Semantic/pkg/config"
)

func TestElasticQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/docs/_search" || r.Header.Get("Authorization") != "ApiKey test" {
			t.Error("wrong index or credentials")
		}
		var query struct {
			Source []string `json:"_source"`
			Size   int
			KNN    struct {
				K          int
				Field      string
				Candidates int       `json:"num_candidates"`
				Vector     []float64 `json:"query_vector"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
			t.Error(err)
		}
		if query.Size != 100 || query.KNN.K != 100 || query.KNN.Candidates < 100 || query.KNN.Field != "a.b" || len(query.KNN.Vector) != 2 || len(query.Source) != 1 || query.Source[0] != "title" {
			t.Errorf("query = %+v", query)
		}
		_, _ = io.WriteString(w, `{"hits":{"hits":[{"_id":"first","_source":{"title":"One","n":9007199254740993}},{"_id":"second","_source":{"title":"Two"}}]}}`)
	}))
	defer server.Close()
	es := Elastic{Config: config.ElasticConfig{URL: server.URL, Index: "docs", APIKey: "test"}, Client: server.Client()}
	q := VectorSearch{SearchIndex: "docs", Limit: 1000, Path: "a.b", Project: "title", QueryVector: []float64{1, 2}}
	results, err := es.VectorFind(context.Background(), q)
	if err != nil || len(results) != 2 || results[0]["n"] != json.Number("9007199254740993") || results[0]["_id"] != "first" || results[1]["title"] != "Two" {
		t.Fatalf("results=%v, err=%v", results, err)
	}
	q.SearchIndex = "other"
	if _, err = es.VectorFind(context.Background(), q); err == nil {
		t.Fatal("expected index validation")
	}
}

func TestElasticRejectsIncompleteResults(t *testing.T) {
	for _, body := range []string{"bad", `{}`, `{"hits":{"hits":[{}]}}`, `{"timed_out":true,"hits":{"hits":[]}}`, `{"_shards":{"failed":1},"hits":{"hits":[]}}`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }))
			defer server.Close()
			es := Elastic{Config: config.ElasticConfig{URL: server.URL, Index: "docs"}, Client: server.Client()}
			if _, err := es.VectorFind(context.Background(), VectorSearch{SearchIndex: "docs", Path: "a", QueryVector: []float64{1}}); err == nil {
				t.Error("accepted incomplete result")
			}
		})
	}
}

func TestCandidateLimits(t *testing.T) {
	for _, v := range []struct{ want, limit int64 }{{100, 0}, {100, -5}, {100, 101}, {10, 10}} {
		limit, n := (VectorSearch{Limit: v.limit, NumCandidates: 1}).bounds()
		if limit != v.want || n < int(limit) {
			t.Errorf("limit %d candidates %d", limit, n)
		}
	}
}
