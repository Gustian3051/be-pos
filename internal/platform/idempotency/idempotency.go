// Package idempotency membuat permintaan tulis aman dikirim ulang memakai
// header Idempotency-Key.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/platform/httpx"
)

type recorder struct {
	gin.ResponseWriter
	body bytes.Buffer
}

func (r *recorder) Write(data []byte) (int, error) {
	r.body.Write(data)
	return r.ResponseWriter.Write(data)
}

func (r *recorder) WriteString(data string) (int, error) {
	r.body.WriteString(data)
	return r.ResponseWriter.WriteString(data)
}

// Middleware harus dipasang sesudah autentikasi. Tanpa header, permintaan
// diproses seperti biasa. Hanya respons sukses yang disimpan; permintaan gagal
// boleh dikirim ulang dengan kunci yang sama.
func Middleware(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader("Idempotency-Key")
		if key == "" {
			c.Next()
			return
		}
		if len(key) > 128 {
			httpx.Fail(c, http.StatusBadRequest, "invalid_idempotency_key", "Idempotency-Key maksimal 128 karakter")
			return
		}
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			httpx.Validation(c, map[string]string{"body": "isi permintaan tidak dapat dibaca"})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		sum := sha256.Sum256(append([]byte(c.Request.Method+" "+c.Request.URL.Path+"\n"), body...))
		hash := hex.EncodeToString(sum[:])
		storeID := c.GetString("store_id")
		ctx := context.WithoutCancel(c.Request.Context())

		tag, err := db.Exec(ctx, `INSERT INTO idempotency_keys(store_id,key,request_hash) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, storeID, key, hash)
		if err != nil {
			httpx.DatabaseError(c, err)
			return
		}
		if tag.RowsAffected() == 0 {
			replay(c, db, storeID, key, hash)
			return
		}

		capture := &recorder{ResponseWriter: c.Writer}
		c.Writer = capture
		completed := false
		defer func() {
			c.Writer = capture.ResponseWriter
			if !completed {
				_, _ = db.Exec(ctx, `DELETE FROM idempotency_keys WHERE store_id=$1 AND key=$2`, storeID, key)
			}
		}()
		c.Next()
		if status := capture.Status(); status >= 200 && status < 300 {
			// Perubahan sudah tersimpan: baris tidak boleh dihapus walau
			// penyimpanan respons gagal.
			completed = true
			_, _ = db.Exec(ctx, `UPDATE idempotency_keys SET status_code=$3,response=$4 WHERE store_id=$1 AND key=$2`, storeID, key, status, capture.body.Bytes())
		}
	}
}

func replay(c *gin.Context, db *pgxpool.Pool, storeID, key, hash string) {
	var stored string
	var status *int
	var response []byte
	err := db.QueryRow(c.Request.Context(), `SELECT request_hash,status_code,response FROM idempotency_keys WHERE store_id=$1 AND key=$2`, storeID, key).Scan(&stored, &status, &response)
	switch {
	case err != nil:
		httpx.DatabaseError(c, err)
	case stored != hash:
		httpx.Fail(c, http.StatusConflict, "idempotency_conflict", "Idempotency-Key sudah dipakai untuk permintaan lain")
	case status == nil:
		httpx.Fail(c, http.StatusConflict, "request_in_progress", "permintaan yang sama masih diproses; periksa hasilnya sebelum mengulang")
	default:
		c.Header("Idempotent-Replayed", "true")
		c.Data(*status, "application/json; charset=utf-8", response)
		c.Abort()
	}
}
