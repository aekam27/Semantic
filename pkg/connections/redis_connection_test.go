package connections

import (
	"context"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"github.com/aekam27/Semantic/pkg/config"
)

func TestRedisURLOverridesAddress(t *testing.T) {
	server := miniredis.RunT(t)
	server.RequireAuth("sample")
	ctx := context.Background()
	client, err := NewRedis(ctx, config.RedisConfig{Addr: "127.0.0.1:0", URL: "redis://:sample@" + server.Addr() + "/3"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.Options().DB != 3 {
		t.Fatal("wrong database")
	}
	if err := client.Set(ctx, "ping", "pong", 0).Err(); err != nil {
		t.Fatal(err)
	}
	v, err := server.DB(3).Get("ping")
	if err != nil || v != "pong" {
		t.Error("unavailable on selected database")
	}
}

func TestRedisStartupRejectsBadCredentials(t *testing.T) {
	server := miniredis.RunT(t)
	server.RequireAuth("expected")
	for _, url := range []string{"https://:incorrect@localhost", "redis://:incorrect@" + server.Addr()} {
		client, err := NewRedis(context.Background(), config.RedisConfig{URL: url})
		if err == nil || client != nil || strings.Contains(err.Error(), "incorrect") {
			t.Error("expected a redacted startup failure")
		}
	}
}
