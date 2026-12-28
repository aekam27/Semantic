// Package config loads runtime settings from the environment.
//
// Nothing here is hardcoded: credentials and endpoints previously lived as
// empty string literals in the connection packages, which meant the server
// could not start without editing source.
package config

import (
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Config holds every setting the server needs to run.
type Config struct {
	Addr                string
	JWTSecret           []byte
	IssuerKey           string
	TokenRPM, SearchRPM int
	Elastic             ElasticConfig
	TokenTTL            time.Duration
	Mongo               MongoConfig
	Redis               RedisConfig
	EmbeddingServiceURL string
	RequestTimeout      time.Duration
}

// MongoConfig describes the vector search database.
type MongoConfig struct {
	URI        string
	Database   string
	Collection string
}

// RedisConfig describes the token cache.
type RedisConfig struct {
	Addr string
	URL  string
}

// ElasticConfig pins the cluster and the only index this instance may query.
type ElasticConfig struct {
	URL    string
	Index  string
	APIKey string
}

var indexName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,254}$`)

func checkURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}

// Load reads configuration from the environment, applying defaults for
// everything that has a safe one. It returns an error rather than exiting so
// callers decide how to handle a bad environment.
func Load() (Config, error) {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return Config{}, fmt.Errorf("JWT_SECRET must be set")
	}
	if len(strings.TrimSpace(secret)) < 32 {
		return Config{}, fmt.Errorf("JWT_SECRET must be at least 32 bytes, got %d", len(secret))
	}

	key := os.Getenv("TOKEN_ISSUER_KEY")
	if len(strings.TrimSpace(key)) < 32 || strings.TrimSpace(key) == strings.TrimSpace(secret) || strings.TrimSpace(key) != key {
		return Config{}, fmt.Errorf("TOKEN_ISSUER_KEY must be a separate key of at least 32 bytes without surrounding whitespace")
	}
	mongoURI := os.Getenv("MONGODB_URI")
	elastic := ElasticConfig{
		URL:    strings.TrimRight(os.Getenv("ELASTICSEARCH_URL"), "/"),
		Index:  os.Getenv("ELASTICSEARCH_INDEX"),
		APIKey: os.Getenv("ELASTICSEARCH_API_KEY"),
	}
	if elastic.URL != "" || elastic.Index != "" || elastic.APIKey != "" {
		if !checkURL(elastic.URL) || !indexName.MatchString(elastic.Index) {
			return Config{}, fmt.Errorf("set ELASTICSEARCH_URL and a single valid ELASTICSEARCH_INDEX")
		}
		if elastic.APIKey != "" && !strings.HasPrefix(elastic.URL, "https://") {
			return Config{}, fmt.Errorf("ELASTICSEARCH_API_KEY requires HTTPS")
		}
	} else if mongoURI == "" {
		return Config{}, fmt.Errorf("configure MONGODB_URI or ELASTICSEARCH_URL with ELASTICSEARCH_INDEX")
	}
	embedding := stringEnv("EMBEDDING_SERVICE_URL", "http://localhost:8000/v1/vectorEmbeddings/")
	if !checkURL(embedding) {
		return Config{}, fmt.Errorf("invalid EMBEDDING_SERVICE_URL")
	}
	tokenRPM, err := positiveInt("TOKEN_RPM", 10)
	if err != nil {
		return Config{}, err
	}
	searchRPM, err := positiveInt("SEARCH_RPM", 60)
	if err != nil {
		return Config{}, err
	}

	tokenTTL, err := durationEnv("TOKEN_TTL", 15*time.Minute)
	if err != nil {
		return Config{}, err
	}
	requestTimeout, err := durationEnv("REQUEST_TIMEOUT", 30*time.Second)
	if err != nil {
		return Config{}, err
	}

	if tokenTTL < time.Second {
		return Config{}, fmt.Errorf("TOKEN_TTL must be at least 1s")
	}
	return Config{
		IssuerKey: key,
		TokenRPM:  tokenRPM,
		SearchRPM: searchRPM,
		Elastic:   elastic,
		Addr:      stringEnv("ADDR", ":8001"),
		JWTSecret: []byte(secret),
		TokenTTL:  tokenTTL,
		Mongo: MongoConfig{
			URI:        mongoURI,
			Database:   stringEnv("MONGODB_DATABASE", "semantic"),
			Collection: stringEnv("MONGODB_COLLECTION", "vectormap"),
		},
		Redis: RedisConfig{
			Addr: stringEnv("REDIS_ADDR", "localhost:6379"),
			URL:  os.Getenv("REDIS_URL"),
		},
		EmbeddingServiceURL: embedding,
		RequestTimeout:      requestTimeout,
	}, nil
}

func stringEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback, nil
	}
	// ParseDuration detects overflow in bare seconds too.
	if _, err := strconv.ParseInt(raw, 10, 64); err == nil {
		raw += "s"
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration or seconds", key)
	}
	return d, nil
}

func positiveInt(key string, fallback int) (int, error) {
	value, err := strconv.Atoi(stringEnv(key, strconv.Itoa(fallback)))
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return value, nil
}
