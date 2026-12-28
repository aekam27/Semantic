package dao

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/aekam27/Semantic/pkg/config"
	util "github.com/aekam27/Semantic/pkg/utils"
)

// Elastic always queries the configured index, never a URL or index pattern
// derived from a request.
type Elastic struct {
	Config config.ElasticConfig
	Client *http.Client
}

func (e *Elastic) VectorFind(ctx context.Context, search VectorSearch) ([]bson.M, error) {
	if err := search.validate(); err != nil {
		return nil, err
	}
	if search.SearchIndex != e.Config.Index {
		return nil, errors.New("wrong Elasticsearch index")
	}
	limit, candidates := search.bounds()
	query := map[string]any{
		"size": limit,
		"knn": map[string]any{
			"field":          search.Path,
			"query_vector":   search.QueryVector,
			"k":              limit,
			"num_candidates": candidates,
		},
	}
	if search.Project != "" {
		query["_source"] = []string{search.Project}
	}
	data, err := util.PostJSON(ctx, e.Client, e.Config.URL+"/"+e.Config.Index+"/_search", query, e.Config.APIKey)
	if err != nil {
		return nil, err
	}
	var result struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Hits []struct {
				ID     string          `json:"_id"`
				Source json.RawMessage `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err = json.Unmarshal(data, &result); err != nil {
		return nil, err
	}
	if result.TimedOut || result.Shards.Failed != 0 || result.Hits.Hits == nil {
		return nil, errors.New("incomplete Elasticsearch results")
	}
	docs := make([]bson.M, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		var doc bson.M
		decoder := json.NewDecoder(bytes.NewReader(hit.Source))
		decoder.UseNumber()
		if err := decoder.Decode(&doc); err != nil || doc == nil || hit.ID == "" {
			return nil, errors.New("invalid Elasticsearch hit")
		}
		doc["_id"] = hit.ID
		docs = append(docs, doc)
	}
	return docs, nil
}
