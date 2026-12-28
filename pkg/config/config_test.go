package config

import (
	"testing"
	"time"
)

const validSecret = "a-test-secret-that-is-long-enough-32"

func validEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"MONGODB_URI", "ADDR", "MONGODB_COLLECTION", "REDIS_ADDR", "REDIS_URL", "TOKEN_RPM", "SEARCH_RPM", "ELASTICSEARCH_URL", "ELASTICSEARCH_INDEX", "ELASTICSEARCH_API_KEY", "EMBEDDING_SERVICE_URL", "TOKEN_TTL", "REQUEST_TIMEOUT"} {
		t.Setenv(k, "")
	}
	t.Setenv("JWT_SECRET", validSecret)
	t.Setenv("TOKEN_ISSUER_KEY", "independent-example-issuer-key-for-tests")
}

func TestLoadRequiresJWTSecret(t *testing.T) {
	validEnv(t)
	t.Setenv("JWT_SECRET", "")
	t.Setenv("MONGODB_URI", "mongodb://localhost:27017")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error when JWT_SECRET is unset")
	}
}

func TestLoadRejectsShortJWTSecret(t *testing.T) {
	t.Setenv("MONGODB_URI", "mongodb://localhost:27017")
	t.Setenv("JWT_SECRET", "too-short")

	if _, err := Load(); err == nil {
		t.Fatal("expected an error for a short JWT_SECRET")
	}
}

func TestLoadRequiresMongoURI(t *testing.T) {
	validEnv(t)

	if _, err := Load(); err == nil {
		t.Fatal("expected an error when MONGODB_URI is unset")
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	validEnv(t)
	t.Setenv("MONGODB_URI", "mongodb://localhost:27017")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Addr != ":8001" {
		t.Errorf("Addr = %q, want :8001", cfg.Addr)
	}
	if cfg.TokenTTL != 15*time.Minute {
		t.Errorf("TokenTTL = %v, want 15m", cfg.TokenTTL)
	}
	if cfg.Mongo.Collection != "vectormap" {
		t.Errorf("Collection = %q, want vectormap", cfg.Mongo.Collection)
	}
	if cfg.Redis.Addr != "localhost:6379" {
		t.Errorf("Redis.Addr = %q, want localhost:6379", cfg.Redis.Addr)
	}
}

func TestLoadReadsOverrides(t *testing.T) {
	validEnv(t)
	t.Setenv("MONGODB_URI", "mongodb://example:27017")
	t.Setenv("ADDR", ":9000")
	t.Setenv("MONGODB_DATABASE", "other")
	t.Setenv("MONGODB_COLLECTION", "vectors")
	t.Setenv("REDIS_ADDR", "redis:6379")
	t.Setenv("EMBEDDING_SERVICE_URL", "http://embed:8000/v1/vectorEmbeddings/")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Addr != ":9000" {
		t.Errorf("Addr = %q, want :9000", cfg.Addr)
	}
	if cfg.Mongo.Database != "other" || cfg.Mongo.Collection != "vectors" {
		t.Errorf("Mongo = %+v, want database=other collection=vectors", cfg.Mongo)
	}
	if cfg.EmbeddingServiceURL != "http://embed:8000/v1/vectorEmbeddings/" {
		t.Errorf("EmbeddingServiceURL = %q", cfg.EmbeddingServiceURL)
	}
}

func TestDurationEnvAcceptsBothForms(t *testing.T) {
	validEnv(t)
	t.Setenv("MONGODB_URI", "mongodb://localhost:27017")

	t.Setenv("TOKEN_TTL", "45m")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenTTL != 45*time.Minute {
		t.Errorf("TokenTTL = %v, want 45m", cfg.TokenTTL)
	}

	t.Setenv("TOKEN_TTL", "90")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenTTL != 90*time.Second {
		t.Errorf("TokenTTL = %v, want 90s", cfg.TokenTTL)
	}

	t.Setenv("TOKEN_TTL", "not-a-duration")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error for an unparseable TOKEN_TTL")
	}
}

func TestInvalidConfig(t *testing.T) {
	for _, tc := range []struct{ k, v string }{
		{"TOKEN_ISSUER_KEY", ""}, {"TOKEN_ISSUER_KEY", "short"}, {"TOKEN_ISSUER_KEY", validSecret},
		{"TOKEN_TTL", "0"}, {"TOKEN_TTL", "-1s"}, {"TOKEN_TTL", "500ms"}, {"REQUEST_TIMEOUT", "0s"}, {"TOKEN_TTL", "9900000000000000000"},
		{"TOKEN_RPM", "0"}, {"SEARCH_RPM", "-1"}, {"SEARCH_RPM", "lots"},
		{"ELASTICSEARCH_URL", "http://localhost:9200"}, {"ELASTICSEARCH_INDEX", "docs"}, {"ELASTICSEARCH_API_KEY", "key"}, {"EMBEDDING_SERVICE_URL", "not-a-url"},
	} {
		t.Run(tc.k, func(t *testing.T) {
			validEnv(t)
			t.Setenv("MONGODB_URI", "mongodb://localhost:27017")
			t.Setenv(tc.k, tc.v)
			if _, err := Load(); err == nil {
				t.Errorf("accepted %s = %q", tc.k, tc.v)
			}
		})
	}
}

func TestElasticOnly(t *testing.T) {
	validEnv(t)
	t.Setenv("ELASTICSEARCH_URL", "http://localhost:9200/")
	t.Setenv("ELASTICSEARCH_INDEX", "docs")
	t.Setenv("TOKEN_RPM", "25")
	cfg, err := Load()
	if err != nil || cfg.Elastic.URL != "http://localhost:9200" || cfg.TokenRPM != 25 || cfg.SearchRPM != 60 {
		t.Fatalf("config %v", err)
	}
	t.Setenv("ELASTICSEARCH_API_KEY", "test")
	if _, err = Load(); err == nil {
		t.Fatal("key allowed over HTTP")
	}
	t.Setenv("ELASTICSEARCH_URL", "https://example.com")
	if _, err = Load(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"*", "docs,other", "../docs", ".internal", "_all", "a?b", "-bad"} {
		t.Setenv("ELASTICSEARCH_INDEX", name)
		if _, err = Load(); err == nil {
			t.Errorf("accepted index %q", name)
		}
	}
}
