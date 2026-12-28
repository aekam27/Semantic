// Package semantic_search_service serves vector similarity queries.
package semantic_search_service

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/aekam27/Semantic/pkg/dao"
	util "github.com/aekam27/Semantic/pkg/utils"
)

// Handler shares embedding, validation and response handling across backends.
type Handler struct {
	DAO          dao.Searcher
	EmbeddingURL string
	Client       *http.Client
	FixedIndex   string
}

type Payload struct {
	SearchIndex string `json:"searchIndex"`
	Path        string `json:"path"`
	Text        string `json:"text"`
	Project     string `json:"project"`
	Limit       int64  `json:"limit"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var details Payload
	if err := util.DecodeRequest(w, r, &details); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	details.Text = strings.TrimSpace(details.Text)
	if details.Text == "" || utf8.RuneCountInString(details.Text) > 8192 {
		http.Error(w, "text must contain 1 to 8192 characters", http.StatusBadRequest)
		return
	}
	if h.FixedIndex != "" && details.SearchIndex == "" {
		details.SearchIndex = h.FixedIndex
	}
	search := dao.VectorSearch{SearchIndex: details.SearchIndex, Path: details.Path, Project: details.Project, Limit: details.Limit}
	if !search.ValidFields() || (h.FixedIndex != "" && details.SearchIndex != h.FixedIndex) {
		http.Error(w, "Invalid searchIndex, path or project", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	if h.Client.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, h.Client.Timeout)
		defer cancel()
	}
	data, err := util.PostJSON(ctx, h.Client, h.EmbeddingURL, map[string]string{"name": details.Text}, "")
	if err != nil {
		log.Printf("embedding request failed: %v", err)
		http.Error(w, "Embedding service unavailable", http.StatusBadGateway)
		return
	}
	// Decode numbers individually so JSON null cannot silently become a zero.
	var response struct {
		Vector []*float64 `json:"vector_embedding"`
	}
	if err := json.Unmarshal(data, &response); err != nil || len(response.Vector) == 0 || len(response.Vector) > 4096 {
		http.Error(w, "Invalid embedding", http.StatusBadGateway)
		return
	}
	search.QueryVector = make([]float64, len(response.Vector))
	for i, n := range response.Vector {
		if n == nil {
			http.Error(w, "Invalid embedding", http.StatusBadGateway)
			return
		}
		search.QueryVector[i] = *n
	}
	result, err := h.DAO.VectorFind(ctx, search)
	if err != nil {
		log.Printf("vector search failed: %v", err)
		http.Error(w, "Search backend unavailable", http.StatusBadGateway)
		return
	}
	if result == nil {
		result = make([]bson.M, 0)
	}
	encoded, err := json.Marshal(map[string]any{"data": result})
	if err != nil {
		http.Error(w, "Unable to encode results", http.StatusInternalServerError)
		return
	}
	util.WriteJSON(w, r, encoded)
}
