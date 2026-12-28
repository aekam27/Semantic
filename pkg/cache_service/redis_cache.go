// Package cache_service keeps revocable sessions in Redis.
package cache_service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

type TokenStore struct{ client *redis.Client }

func NewTokenStore(client *redis.Client) *TokenStore {
	return &TokenStore{client: client}
}

// Each token has its own expiry. Neither the Redis key nor its value contains
// a bearer credential. Independent issuers never overwrite a shared list.
func key(raw string) string {
	return fmt.Sprintf("semantic:token:%x", sha256.Sum256([]byte(raw)))
}

func (s *TokenStore) Add(ctx context.Context, raw, email string, expiry time.Time) error {
	if raw == "" || email == "" || expiry.Unix() <= time.Now().Unix() {
		return errors.New("invalid session or expiry")
	}
	return s.client.SetArgs(ctx, key(raw), email, redis.SetArgs{ExpireAt: time.Unix(expiry.Unix(), 0)}).Err()
}

func (s *TokenStore) Active(ctx context.Context, raw, email string) (bool, error) {
	stored, err := s.client.Get(ctx, key(raw)).Result()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	return err == nil && email != "" && stored == email, err
}

func (s *TokenStore) Revoke(ctx context.Context, raw string) error {
	return s.client.Del(ctx, key(raw)).Err()
}
