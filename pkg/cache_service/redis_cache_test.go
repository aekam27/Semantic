package cache_service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func instance(t *testing.T, server *miniredis.Miniredis) *TokenStore {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return NewTokenStore(client)
}

func TestSessionLifecycleAcrossInstances(t *testing.T) {
	server := miniredis.RunT(t)
	a, b := instance(t, server), instance(t, server)
	ctx := context.Background()
	check := func(raw, email string, want bool) {
		t.Helper()
		got, err := b.Active(ctx, raw, email)
		if err != nil || got != want {
			t.Fatalf("active = %v, %v, want %v", got, err, want)
		}
	}
	check("bearer-token", "a", false)
	if err := a.Add(ctx, "bearer-token", "a", time.Now().Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := b.Add(ctx, "second", "a", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, k := range server.Keys() {
		val, err := server.Get(k)
		if err != nil || strings.Contains(k+val, "bearer-token") {
			t.Fatal("unexpected Redis data")
		}
	}
	check("bearer-token", "b", false)
	check("bearer-token", "a", true)
	check("second", "a", true)
	server.FastForward(61 * time.Minute)
	check("second", "a", false)
	check("bearer-token", "a", true)
	if err := a.Revoke(ctx, "bearer-token"); err != nil {
		t.Fatal(err)
	}
	check("bearer-token", "a", false)
	if len(server.Keys()) != 0 {
		t.Fatal("stale entries in Redis")
	}
}

func TestRejectExpired(t *testing.T) {
	server := miniredis.RunT(t)
	if err := instance(t, server).Add(context.Background(), "expired", "a", time.Now().Add(-time.Second)); err == nil || len(server.Keys()) != 0 {
		t.Fatal("stored an expired token")
	}
}

func TestNoLostConcurrentWrites(t *testing.T) {
	server := miniredis.RunT(t)
	stores := []*TokenStore{instance(t, server), instance(t, server)}
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Go(func() {
			if err := stores[i%2].Add(ctx, fmt.Sprint(i), "same-user", time.Now().Add(time.Hour)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for i := range 100 {
		ok, err := stores[1-i%2].Active(ctx, fmt.Sprint(i), "same-user")
		if err != nil || !ok {
			t.Errorf("lost session %d: %v", i, err)
		}
	}
}
