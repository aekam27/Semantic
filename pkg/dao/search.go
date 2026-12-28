package dao

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// defaultNumCandidates is how many nearest neighbours Atlas considers before
// trimming to the requested limit. Atlas recommends oversampling by 10-20x.
const defaultNumCandidates = 420

// maxLimit caps how many documents a single search may return, so a client
// cannot ask for the whole collection.
const maxLimit int64 = 100

// VectorSearch is a query against a vector index.
type VectorSearch struct {
	SearchIndex   string
	Path          string
	Project       string
	Limit         int64
	NumCandidates int
	QueryVector   []float64
}

// Searcher reads documents by vector similarity.
type Searcher interface {
	VectorFind(ctx context.Context, search VectorSearch) ([]bson.M, error)
}

// Only simple field names or dotted paths, never operators or wildcards.
var fieldName = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)

func (s VectorSearch) ValidFields() bool {
	return strings.TrimSpace(s.SearchIndex) != "" && fieldName.MatchString(s.Path) && (s.Project == "" || fieldName.MatchString(s.Project))
}

func (s VectorSearch) validate() error {
	if !s.ValidFields() || len(s.QueryVector) == 0 {
		return errors.New("invalid vector search")
	}
	return nil
}

func (s VectorSearch) bounds() (int64, int) {
	limit := s.Limit
	if limit <= 0 || limit > maxLimit {
		limit = maxLimit
	}
	candidates := s.NumCandidates
	if candidates < int(limit) {
		candidates = defaultNumCandidates
	}
	return limit, candidates
}
