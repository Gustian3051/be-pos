package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/httpx"
)

// costKeys adalah field respons yang membuka modal atau HPP.
var costKeys = map[string]bool{
	"cost_total": true, "hpp_per_base_milli": true, "purchase_price": true, "ingredient_hpp_per_base_milli": true,
}

// CanSeeCost: pengelola produk, pembelian, stok, atau laporan keuangan.
func CanSeeCost(permissions []string) bool {
	for _, required := range []string{"product.manage", "purchase.manage", "inventory.manage", "report.financial"} {
		if HasPermission(permissions, required) {
			return true
		}
	}
	return false
}

type bufferedWriter struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (w *bufferedWriter) Write(data []byte) (int, error)       { return w.body.Write(data) }
func (w *bufferedWriter) WriteString(data string) (int, error) { return w.body.WriteString(data) }

// HideCosts menolkan data modal pada respons JSON bagi pengguna tanpa izin.
// Bentuk respons tidak berubah. Pasang sesudah RequireAuth.
func HideCosts() gin.HandlerFunc {
	return func(c *gin.Context) {
		value, _ := c.Get("permissions")
		permissions, _ := value.([]string)
		if CanSeeCost(permissions) {
			c.Next()
			return
		}
		original := c.Writer
		buffer := &bufferedWriter{ResponseWriter: original}
		c.Writer = buffer
		defer func() { c.Writer = original }()
		c.Next()
		if buffer.body.Len() == 0 {
			return
		}
		body := buffer.body.Bytes()
		if strings.HasPrefix(original.Header().Get("Content-Type"), "application/json") {
			decoder := json.NewDecoder(bytes.NewReader(body))
			decoder.UseNumber()
			var parsed any
			if err := decoder.Decode(&parsed); err != nil {
				// Lebih baik gagal daripada mengirim data yang belum disaring.
				c.Writer = original
				httpx.Fail(c, http.StatusInternalServerError, "internal_error", "terjadi kesalahan pada server")
				return
			}
			redact(parsed)
			if encoded, err := json.Marshal(parsed); err == nil {
				body = encoded
			}
		}
		_, _ = original.Write(body)
	}
}

func redact(value any) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if costKeys[key] {
				node[key] = 0
				continue
			}
			redact(child)
		}
	case []any:
		for _, child := range node {
			redact(child)
		}
	}
}

// RequireAnyPermission meloloskan pengguna yang punya salah satu izin.
func RequireAnyPermission(required ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		value, _ := c.Get("permissions")
		permissions, _ := value.([]string)
		for _, permission := range required {
			if HasPermission(permissions, permission) {
				c.Next()
				return
			}
		}
		httpx.Fail(c, http.StatusForbidden, "forbidden", "anda tidak memiliki izin untuk tindakan ini")
	}
}
