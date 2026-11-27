// Package media mengelola foto produk dan logo toko.
package media

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
	"github.com/pos/backend/internal/platform/storage"
)

// extensions juga menjadi daftar jenis yang diterima. SVG sengaja ditolak
// karena dapat memuat skrip.
var extensions = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp"}

// target menjelaskan baris database pemilik gambar.
type target struct {
	field, action, objectType string
	// selectQuery mengunci baris dan mengembalikan kunci objek sekarang.
	selectQuery, updateQuery string
	id                       func(c *gin.Context) string
	folder, url              func(storeID, id string) string
}

var productImage = target{
	field: "image_url", action: "product.image", objectType: "product",
	selectQuery: `SELECT image_key FROM products WHERE id=$1 AND store_id=$2`,
	updateQuery: `WITH old AS (SELECT id,image_key FROM products WHERE id=$1 AND store_id=$2 FOR UPDATE)
		UPDATE products p SET image_key=$3 FROM old WHERE p.id=old.id RETURNING old.image_key`,
	id:     func(c *gin.Context) string { return c.Param("id") },
	folder: func(storeID, id string) string { return "stores/" + storeID + "/products/" + id },
	url:    func(_, id string) string { return "/api/v1/products/" + id + "/image" },
}

var storeLogo = target{
	field: "logo_url", action: "store.logo", objectType: "store",
	selectQuery: `SELECT logo_key FROM stores WHERE id=$1 AND id=$2`,
	updateQuery: `WITH old AS (SELECT id,logo_key FROM stores WHERE id=$1 AND id=$2 FOR UPDATE)
		UPDATE stores s SET logo_key=$3 FROM old WHERE s.id=old.id RETURNING old.logo_key`,
	id:     func(c *gin.Context) string { return c.GetString("store_id") },
	folder: func(storeID, _ string) string { return "stores/" + storeID + "/logo" },
	url:    func(_, _ string) string { return "/api/v1/admin/store/logo" },
}

type handler struct {
	db       *pgxpool.Pool
	store    *storage.Store
	audit    *audit.Logger
	maxBytes int64
}

// Register memasang endpoint gambar. store nil: endpoint menjawab 503.
func Register(r *gin.Engine, db *pgxpool.Pool, store *storage.Store, auditLog *audit.Logger, tokens *auth.TokenManager, maxBytes int64) {
	h := &handler{db: db, store: store, audit: auditLog, maxBytes: maxBytes}
	g := r.Group("/api/v1")
	g.Use(auth.RequireAuth(tokens))
	g.GET("/products/:id/image", h.download(productImage))
	g.PUT("/products/:id/image", auth.RequirePermission("product.manage"), h.upload(productImage))
	g.DELETE("/products/:id/image", auth.RequirePermission("product.manage"), h.remove(productImage))
	g.GET("/admin/store/logo", h.download(storeLogo))
	g.PUT("/admin/store/logo", auth.RequirePermission("store.manage"), h.upload(storeLogo))
	g.DELETE("/admin/store/logo", auth.RequirePermission("store.manage"), h.remove(storeLogo))
}

// version harus sama dengan md5(kunci) yang dipakai query katalog dan sync.
func version(key string) string {
	sum := md5.Sum([]byte(key))
	return hex.EncodeToString(sum[:])
}

func (h *handler) available(c *gin.Context) bool {
	if h.store == nil {
		httpx.Fail(c, http.StatusServiceUnavailable, "storage_unavailable", "penyimpanan gambar belum dikonfigurasi")
		return false
	}
	return true
}

// current membaca kunci gambar sekarang; ID yang bukan milik toko menjadi 404.
func (h *handler) current(c *gin.Context, t target) (id, key string, ok bool) {
	id = t.id(c)
	if _, err := uuid.Parse(id); err != nil {
		httpx.Fail(c, http.StatusNotFound, "not_found", "data tidak ditemukan")
		return "", "", false
	}
	if err := h.db.QueryRow(c.Request.Context(), t.selectQuery, id, c.GetString("store_id")).Scan(&key); err != nil {
		httpx.DatabaseError(c, err)
		return "", "", false
	}
	return id, key, true
}

func (h *handler) failStorage(c *gin.Context, err error) {
	slog.Error("storage_failed", "request_id", c.GetString("request_id"), "error", err)
	httpx.Fail(c, http.StatusBadGateway, "storage_error", "penyimpanan gambar tidak dapat dihubungi")
}

// discard membuang objek yang tidak lagi dirujuk; kegagalan hanya dicatat.
func (h *handler) discard(ctx context.Context, key string) {
	if key == "" {
		return
	}
	if err := h.store.Delete(ctx, key); err != nil {
		slog.Warn("storage_delete_failed", "key", key, "error", err)
	}
}

func (h *handler) upload(t target) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.available(c) {
			return
		}
		id, _, ok := h.current(c, t)
		if !ok {
			return
		}
		content, contentType, ok := h.read(c)
		if !ok {
			return
		}
		storeID := c.GetString("store_id")
		ctx := context.WithoutCancel(c.Request.Context())
		// Nama baru setiap unggahan agar URL berubah dan cache klien diperbarui.
		key := fmt.Sprintf("%s/%s.%s", t.folder(storeID, id), uuid.NewString(), extensions[contentType])
		if err := h.store.Put(ctx, key, content, contentType); err != nil {
			h.failStorage(c, err)
			return
		}
		var previous string
		if err := h.db.QueryRow(ctx, t.updateQuery, id, storeID, key).Scan(&previous); err != nil {
			h.discard(ctx, key)
			httpx.DatabaseError(c, err)
			return
		}
		h.discard(ctx, previous)
		url := t.url(storeID, id) + "?v=" + version(key)
		h.write(c, t, t.action+".upload", id, gin.H{"key": key, "size": len(content)})
		httpx.OK(c, gin.H{t.field: url})
	}
}

// read mengambil berkas "file" dan menentukan jenisnya dari isi, bukan dari
// nama atau header kiriman klien.
func (h *handler) read(c *gin.Context) ([]byte, string, bool) {
	tooLarge := func() {
		httpx.Fail(c, http.StatusRequestEntityTooLarge, "image_too_large", fmt.Sprintf("gambar maksimal %d KB", h.maxBytes>>10))
	}
	header, err := c.FormFile("file")
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			tooLarge()
			return nil, "", false
		}
		httpx.Validation(c, map[string]string{"file": "kirim berkas gambar pada field file (multipart/form-data)"})
		return nil, "", false
	}
	if header.Size > h.maxBytes {
		tooLarge()
		return nil, "", false
	}
	file, err := header.Open()
	if err != nil {
		httpx.Validation(c, map[string]string{"file": "berkas tidak dapat dibaca"})
		return nil, "", false
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, h.maxBytes+1))
	if err != nil || int64(len(content)) > h.maxBytes {
		tooLarge()
		return nil, "", false
	}
	contentType := http.DetectContentType(content)
	if _, allowed := extensions[contentType]; !allowed {
		httpx.Validation(c, map[string]string{"file": "hanya JPEG, PNG, atau WebP"})
		return nil, "", false
	}
	return content, contentType, true
}

func (h *handler) download(t target) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.available(c) {
			return
		}
		_, key, ok := h.current(c, t)
		if !ok {
			return
		}
		if key == "" {
			httpx.Fail(c, http.StatusNotFound, "not_found", "belum ada gambar")
			return
		}
		current := version(key)
		etag := `"` + current + `"`
		// URL berversi tidak pernah berubah isi; tanpa versi harus divalidasi.
		if c.Query("v") == current {
			c.Header("Cache-Control", "private, max-age=31536000, immutable")
		} else {
			c.Header("Cache-Control", "private, no-cache")
		}
		c.Header("ETag", etag)
		if c.GetHeader("If-None-Match") == etag {
			c.Status(http.StatusNotModified)
			return
		}
		object, size, contentType, err := h.store.Get(c.Request.Context(), key)
		if errors.Is(err, storage.ErrNotFound) {
			httpx.Fail(c, http.StatusNotFound, "not_found", "gambar tidak ditemukan")
			return
		}
		if err != nil {
			h.failStorage(c, err)
			return
		}
		defer object.Close()
		c.DataFromReader(http.StatusOK, size, contentType, object, nil)
	}
}

func (h *handler) remove(t target) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.available(c) {
			return
		}
		id, _, ok := h.current(c, t)
		if !ok {
			return
		}
		ctx := context.WithoutCancel(c.Request.Context())
		var previous string
		if err := h.db.QueryRow(ctx, t.updateQuery, id, c.GetString("store_id"), "").Scan(&previous); err != nil {
			httpx.DatabaseError(c, err)
			return
		}
		h.discard(ctx, previous)
		h.write(c, t, t.action+".delete", id, gin.H{"key": previous})
		httpx.NoContent(c)
	}
}

func (h *handler) write(c *gin.Context, t target, action, id string, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, t.objectType, id, nil, after, "", c.GetString("request_id"))
}
