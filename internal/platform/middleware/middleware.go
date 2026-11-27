package middleware

import (
	"compress/gzip"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/pos/backend/internal/platform/httpx"
)

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := strings.TrimSpace(c.GetHeader("X-Request-ID"))
		// Disimpan ke audit_logs.request_id varchar(64): nilai lain akan
		// menggagalkan penulisan audit.
		if !requestIDPattern.MatchString(id) {
			id = uuid.NewString()
		}
		c.Set("request_id", id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}

func Logger(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		log.Info("http_request", "request_id", c.GetString("request_id"), "method", c.Request.Method,
			"path", c.Request.URL.Path, "status", c.Writer.Status(), "latency_ms", time.Since(started).Milliseconds(),
			"client_ip", c.ClientIP(), "user_id", c.GetString("user_id"))
	}
}

func Recovery(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Error("panic_recovered", "request_id", c.GetString("request_id"), "error", recovered, "stack", string(debug.Stack()))
				httpx.Fail(c, http.StatusInternalServerError, "internal_error", "terjadi kesalahan pada server")
			}
		}()
		c.Next()
	}
}

// isImagePath mengenali endpoint foto produk dan logo toko.
func isImagePath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/") && (strings.HasSuffix(path, "/image") || strings.HasSuffix(path, "/store/logo"))
}

// BodyLimit memberi unggahan gambar batas sendiri (ditambah amplop multipart).
func BodyLimit(max, maxImage int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := max
		if c.Request.Method == http.MethodPut && isImagePath(c.Request.URL.Path) {
			limit = maxImage + 64<<10
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// gzipResponseWriter baru mengompresi saat ada isi, sehingga respons 204
// tidak diberi Content-Encoding maupun byte gzip.
type gzipResponseWriter struct {
	gin.ResponseWriter
	writer *gzip.Writer
}

func (w *gzipResponseWriter) Write(data []byte) (int, error) {
	if w.writer == nil {
		w.Header().Set("Content-Encoding", "gzip")
		w.writer = gzip.NewWriter(w.ResponseWriter)
	}
	w.Header().Del("Content-Length")
	return w.writer.Write(data)
}

func (w *gzipResponseWriter) WriteString(data string) (int, error) {
	return w.Write([]byte(data))
}

// Unwrap membuat http.ResponseController dapat menjangkau writer asli.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func Gzip() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") || c.Request.Method == http.MethodHead || c.Request.Method == http.MethodOptions || isImagePath(c.Request.URL.Path) {
			c.Next()
			return
		}
		c.Writer.Header().Add("Vary", "Accept-Encoding")
		original := c.Writer
		wrapped := &gzipResponseWriter{ResponseWriter: original}
		c.Writer = wrapped
		defer func() {
			if wrapped.writer != nil {
				_ = wrapped.writer.Close()
			}
			c.Writer = original
		}()
		c.Next()
	}
}

func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		scripts := ""
		// Halaman Swagger UI memakai skrip inline.
		if strings.HasPrefix(c.Request.URL.Path, "/swagger") {
			scripts = " script-src 'self' 'unsafe-inline';"
		}
		c.Header("Content-Security-Policy", "default-src 'self';"+scripts+" style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; frame-ancestors 'none'")
		c.Next()
	}
}

func CORS(origins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(origins))
	for _, origin := range origins {
		allowed[origin] = struct{}{}
	}
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if _, ok := allowed[origin]; ok {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Writer.Header().Add("Vary", "Origin")
			c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Request-ID, Idempotency-Key")
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

type bucket struct {
	count   int
	resetAt time.Time
}
type RateLimiter struct {
	mu          sync.Mutex
	limit       int
	window      time.Duration
	buckets     map[string]bucket
	lastCleanup time.Time
}

func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{
		limit:       limit,
		window:      window,
		buckets:     make(map[string]bucket),
		lastCleanup: time.Now(),
	}
}

func (r *RateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.ClientIP()
		now := time.Now()
		r.mu.Lock()
		if now.Sub(r.lastCleanup) >= r.window {
			for bucketKey, existing := range r.buckets {
				if now.After(existing.resetAt) {
					delete(r.buckets, bucketKey)
				}
			}
			r.lastCleanup = now
		}
		b := r.buckets[key]
		if now.After(b.resetAt) {
			b = bucket{resetAt: now.Add(r.window)}
		}
		b.count++
		r.buckets[key] = b
		r.mu.Unlock()
		if b.count > r.limit {
			httpx.Fail(c, http.StatusTooManyRequests, "rate_limited", "terlalu banyak percobaan")
			return
		}
		c.Next()
	}
}

func ConstantTimeEqual(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}
