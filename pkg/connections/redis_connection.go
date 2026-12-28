package connections

import (
	"context"
	"errors"

	"github.com/redis/go-redis/v9"

	"github.com/aekam27/Semantic/pkg/config"
)

// NewRedis checks connectivity before the API accepts requests.
func NewRedis(ctx context.Context, cfg config.RedisConfig) (*redis.Client, error) {
	opts := &redis.Options{Addr: cfg.Addr}
	if cfg.URL != "" {
		var err error
		opts, err = redis.ParseURL(cfg.URL)
		if err != nil {
			return nil, errors.New("invalid REDIS_URL")
		}
	}
	opts.ContextTimeoutEnabled = true
	client := redis.NewClient(opts)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, errors.New("unable to connect to Redis")
	}
	return client, nil
}
