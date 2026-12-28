package util

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestEmbeddingCancellation(t *testing.T) {
	arrived := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(arrived)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			t.Error("upstream did not receive cancellation")
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	go func() {
		select {
		case <-arrived:
			cancel()
		case <-ctx.Done():
		}
	}()
	_, err := PostJSON(ctx, server.Client(), server.URL, map[string]string{"name": "sample"}, "")
	if err == nil || ctx.Err() != context.Canceled {
		t.Fatalf("cancelled request = %v, %v", err, ctx.Err())
	}
}

func TestGzipNegotiation(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"gzip", true}, {"GZIP", true}, {"br, gzip;q=0.8", true}, {"", false}, {"identity", false}, {"gzip;q=0", false}, {"gzip;q=invalid", false}, {"gzip;q=2", false},
	} {
		if acceptsGzip(tc.header) != tc.want {
			t.Errorf("wrong result for %s", tc.header)
		}
	}
}
