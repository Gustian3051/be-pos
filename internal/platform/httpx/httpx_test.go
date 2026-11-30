package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/num"
)

func serve(t *testing.T, h gin.HandlerFunc, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(httpx.RequestID())
	r.Any("/x", h)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestDecodeStrict(t *testing.T) {
	h := func(c *gin.Context) {
		var body struct {
			Name  string    `json:"name"`
			Price num.Money `json:"price"`
		}
		if err := httpx.DecodeStrict(c, &body); err != nil {
			httpx.Fail(c, err)
			return
		}
		httpx.Data(c, 200, body)
	}
	cases := []struct {
		body string
		code int
		want string
	}{
		{`{"name":"a","price":"1"}`, 200, `"price":"1"`},
		{`{"name":"a","actor_id":"x"}`, 400, "INVALID_JSON"},
		{`{"name":"a"}{"name":"b"}`, 400, "INVALID_JSON"},
		{``, 400, "INVALID_JSON"},
		{`{"price":10}`, 422, "VALIDATION_ERROR"},
		{`{"price":"1.5"}`, 422, "VALIDATION_ERROR"},
	}
	for _, tc := range cases {
		w := serve(t, h, httptest.NewRequest("POST", "/x", strings.NewReader(tc.body)))
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%q => %d %s", tc.body, w.Code, w.Body)
		}
	}
}

type errTest string

func (e errTest) Error() string { return string(e) }

func TestErrorEnvelopeAndHiddenInternalError(t *testing.T) {
	w := serve(t, func(c *gin.Context) { httpx.Fail(c, errTest("SELECT rahasia")) }, httptest.NewRequest("GET", "/x", nil))
	body := w.Body.String()
	if w.Code != 500 || strings.Contains(body, "rahasia") {
		t.Fatalf("%d %s", w.Code, body)
	}
	id := w.Header().Get("X-Request-Id")
	if id == "" || !strings.Contains(body, `"request_id":"`+id+`"`) {
		t.Fatalf("request id hilang: %s", body)
	}
}

func TestIfMatch(t *testing.T) {
	h := func(c *gin.Context) {
		v, err := httpx.IfMatch(c)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		httpx.Data(c, 200, v)
	}
	for header, code := range map[string]int{"": 428, `"3"`: 200, "3": 200, `"abc"`: 412} {
		req := httptest.NewRequest("PATCH", "/x", nil)
		if header != "" {
			req.Header.Set("If-Match", header)
		}
		if w := serve(t, h, req); w.Code != code {
			t.Errorf("If-Match %q => %d", header, w.Code)
		}
	}
}

func TestCursorBoundToFilter(t *testing.T) {
	var next string
	serve(t, func(c *gin.Context) { next = httpx.EncodeCursor(c, "a", "b") }, httptest.NewRequest("GET", "/x?search=kopi", nil))
	h := func(c *gin.Context) {
		parts, limit, err := httpx.Page(c)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		httpx.Data(c, 200, gin.H{"parts": parts, "limit": limit})
	}
	w := serve(t, h, httptest.NewRequest("GET", "/x?search=kopi&cursor="+next, nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"parts":["a","b"]`) || !strings.Contains(w.Body.String(), `"limit":25`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, q := range []string{"search=teh&cursor=" + next, "cursor=!!!", "limit=0", "limit=101"} {
		if w := serve(t, h, httptest.NewRequest("GET", "/x?"+q, nil)); w.Code != 400 {
			t.Errorf("%s => %d", q, w.Code)
		}
	}
}
