package middleware

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// Increment and start the one-minute window in the same operation. Denied
// requests must not extend the window. TTL is measured on the Redis server.
var countRequests = redis.NewScript(`
 local n=redis.call('INCR', KEYS[1])
 if n == 1 then redis.call('EXPIRE', KEYS[1], 60) end
 if n > tonumber(ARGV[1]) then return math.max(1,redis.call('TTL',KEYS[1])) end
 return 0
`)

// RateLimit counts requests per direct peer across all API instances. Only
// the socket address is trusted, never client-supplied forwarding headers.
func RateLimit(client *redis.Client, group string, perMinute int) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			key := fmt.Sprintf("semantic:rate:%s:%x", group, sha256.Sum256([]byte(host)))
			wait, err := countRequests.Run(r.Context(), client, []string{key}, perMinute).Int()
			if err != nil {
				http.Error(w, "Rate limiter unavailable", http.StatusServiceUnavailable)
				return
			}
			if wait > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(wait))
				http.Error(w, "Too many requests", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
