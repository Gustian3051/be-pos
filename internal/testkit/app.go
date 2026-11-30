package testkit

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/app"
	"github.com/pos/backend/internal/platform/config"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

const Origin = "http://pos.test"

// Clock adalah jam yang bisa diatur tes.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *Clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t.UTC()
}

type App struct {
	T      testing.TB
	Owner  *pgxpool.Pool // pemilik skema, untuk menyiapkan dan memeriksa data
	Pool   *pgxpool.Pool // hak runtime
	Clock  *Clock
	Router *gin.Engine
	// Usaha tempat helper bekerja.
	Scope db.Scope
	Code  string
}

// Option mengubah dependensi aplikasi uji.
type Option func(*httpx.Deps)

func Production(d *httpx.Deps) { d.Cfg.Env = "production" }

// LogTo menulis log request ke w.
func LogTo(w io.Writer) Option {
	return func(d *httpx.Deps) { d.Log = slog.New(slog.NewJSONHandler(w, nil)) }
}

func NewApp(t testing.TB, options ...Option) *App {
	t.Helper()
	gin.SetMode(gin.TestMode)
	owner := NewDB(t)
	clk := &Clock{now: time.Now().UTC().Truncate(time.Second)}
	deps := httpx.Deps{
		Pool:  runtimePool(t, owner),
		Clock: clk,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Cfg: config.Config{
			Env: "development", AppOrigin: Origin, MaxBodyBytes: 1 << 20,
			SessionIdleTTL: 30 * time.Minute, SessionAbsoluteTTL: 12 * time.Hour,
			LoginRateLimit: 10, LoginAddressLimit: 300, LoginRateWindow: time.Minute,
		},
	}
	for _, option := range options {
		option(&deps)
	}
	base := &App{T: t, Owner: owner, Pool: deps.Pool, Clock: clk, Router: app.New(deps)}
	return base.NewBusiness()
}

// Client menyimpan cookie sesi dan token CSRF seperti browser.
type Client struct {
	app     *App
	Cookies []*http.Cookie
	CSRF    string
	UserID  uuid.UUID
}

func (a *App) Anonymous() *Client { return &Client{app: a} }

type Response struct {
	Status  int
	Body    string
	Header  http.Header
	Cookies []*http.Cookie
}

// Get mengambil nilai di dalam body, mis. Get("data","items",0,"id").
func (r Response) Get(path ...any) any {
	var v any
	if json.Unmarshal([]byte(r.Body), &v) != nil {
		return nil
	}
	for _, p := range path {
		switch key := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[key]
		case int:
			s, ok := v.([]any)
			if !ok || key >= len(s) {
				return nil
			}
			v = s[key]
		}
	}
	return v
}

func (r Response) Str(path ...any) string {
	s, _ := r.Get(path...).(string)
	return s
}

func (r Response) Len(path ...any) int {
	s, _ := r.Get(path...).([]any)
	return len(s)
}

// Do mengirim request. body string dikirim apa adanya; selain itu di-JSON-kan.
// headers berupa pasangan nama, nilai; nilai kosong menghapus header.
func (c *Client) Do(method, path string, body any, headers ...string) Response {
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			c.app.T.Error(err)
		}
		reader = strings.NewReader(string(data))
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", Origin)
	if c.CSRF != "" {
		req.Header.Set("X-CSRF-Token", c.CSRF)
	}
	for _, ck := range c.Cookies {
		req.AddCookie(ck)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i+1] == "" {
			req.Header.Del(headers[i])
		} else {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	w := httptest.NewRecorder()
	c.app.Router.ServeHTTP(w, req)
	return Response{Status: w.Code, Body: w.Body.String(), Header: w.Result().Header, Cookies: w.Result().Cookies()}
}
