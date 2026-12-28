// Package dao holds the data access layer.
package dao

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/aekam27/Semantic/pkg/connections"
)

type mongoDB struct {
	conn       *connections.Mongo
	collection string
}

// InitializeMongoDAO builds a MongoDAO backed by conn.
func InitializeMongoDAO(conn *connections.Mongo, collection string) Searcher {
	return &mongoDB{conn: conn, collection: collection}
}

func (rep *mongoDB) VectorFind(ctx context.Context, search VectorSearch) ([]bson.M, error) {
	if err := search.validate(); err != nil {
		return nil, err
	}
	limit, numCandidates := search.bounds()

	pipeline := bson.A{
		bson.D{{Key: "$vectorSearch", Value: bson.D{
			{Key: "queryVector", Value: search.QueryVector},
			{Key: "path", Value: search.Path},
			{Key: "numCandidates", Value: numCandidates},
			{Key: "limit", Value: limit},
			{Key: "index", Value: search.SearchIndex},
		}}},
	}
	if search.Project != "" {
		pipeline = append(pipeline, bson.D{{Key: "$project", Value: bson.D{{Key: search.Project, Value: 1}}}})
	}

	cur, err := rep.conn.VFind(ctx, pipeline, rep.collection)
	if err != nil {
		return nil, fmt.Errorf("vector search: %w", err)
	}
	defer cur.Close(ctx)

	results := make([]bson.M, 0)
	if err := cur.All(ctx, &results); err != nil {
		return nil, fmt.Errorf("decode vector search results: %w", err)
	}
	return results, nil
}
