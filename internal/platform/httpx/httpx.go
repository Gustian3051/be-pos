package httpx

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pos/backend/internal/platform/database"
)

type Error struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type Envelope struct {
	Data  any    `json:"data,omitempty"`
	Error *Error `json:"error,omitempty"`
	Meta  any    `json:"meta,omitempty"`
}

const maxPage = 1_000_000

type PageRequest struct {
	Page   int
	Limit  int
	Offset int
}

type PageMeta struct {
	Page    int  `json:"page"`
	Limit   int  `json:"limit"`
	HasMore bool `json:"has_more"`
}

func OK(c *gin.Context, data any)      { c.JSON(http.StatusOK, Envelope{Data: data}) }
func Created(c *gin.Context, data any) { c.JSON(http.StatusCreated, Envelope{Data: data}) }
func NoContent(c *gin.Context)         { c.Status(http.StatusNoContent) }

// OKPage returns a stable paginated envelope. Repositories should request
// Limit+1 rows so this helper can determine whether another page exists
// without running an additional COUNT(*) query for every request.
func OKPage[T any](c *gin.Context, items []T, page PageRequest) {
	hasMore := len(items) > page.Limit
	if hasMore {
		items = items[:page.Limit]
	}
	c.JSON(http.StatusOK, Envelope{
		Data: items,
		Meta: PageMeta{Page: page.Page, Limit: page.Limit, HasMore: hasMore},
	})
}

func Fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, Envelope{Error: &Error{Code: code, Message: message}})
}

func Validation(c *gin.Context, fields map[string]string) {
	c.AbortWithStatusJSON(http.StatusUnprocessableEntity, Envelope{Error: &Error{
		Code: "validation_error", Message: "input tidak valid", Fields: fields,
	}})
}

// DatabaseError memetakan galat yang disebabkan input ke 4xx.
func DatabaseError(c *gin.Context, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		Fail(c, http.StatusNotFound, "not_found", "data tidak ditemukan")
		return
	}
	if errors.Is(err, database.ErrVersionConflict) {
		Fail(c, http.StatusConflict, "version_conflict", "data sudah berubah; muat ulang sebelum menyimpan")
		return
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		// Dicatat: kode yang sama bisa berasal dari kekeliruan di server.
		slog.Warn("request_rejected_by_database", "request_id", c.GetString("request_id"), "path", c.Request.URL.Path, "error", err)
		switch pgErr.Code {
		case "22P02", "22007", "22008", "22001", "22003":
			Fail(c, http.StatusUnprocessableEntity, "invalid_input", "format atau panjang data tidak valid")
			return
		case "23505":
			Fail(c, http.StatusConflict, "already_exists", "data dengan kode atau ID tersebut sudah ada")
			return
		case "23503":
			Fail(c, http.StatusConflict, "invalid_reference", "data terkait tidak ditemukan atau masih dipakai")
			return
		case "23514", "23502":
			Fail(c, http.StatusUnprocessableEntity, "invalid_input", "data tidak memenuhi aturan")
			return
		}
	}
	// ID yang bukan UUID gagal saat pengodean parameter, sebelum sampai server.
	if strings.Contains(err.Error(), "failed to encode args") {
		slog.Warn("request_rejected_by_encoding", "request_id", c.GetString("request_id"), "path", c.Request.URL.Path, "error", err)
		Fail(c, http.StatusUnprocessableEntity, "invalid_input", "format data tidak valid")
		return
	}
	slog.Error("request_failed", "request_id", c.GetString("request_id"), "path", c.Request.URL.Path, "error", err)
	Fail(c, http.StatusInternalServerError, "internal_error", "terjadi kesalahan pada server")
}

func Pagination(c *gin.Context) PageRequest {
	limit := integer(c.Query("limit"), 50)
	if limit > 100 {
		limit = 100
	}
	page := integer(c.Query("page"), 1)
	if page < 1 {
		page = 1
	}
	// Batas atas mencegah offset melimpah.
	if page > maxPage {
		page = maxPage
	}
	return PageRequest{Page: page, Limit: limit, Offset: (page - 1) * limit}
}

// Page is retained for handlers that have not yet migrated to metadata.
func Page(c *gin.Context) (limit, offset int) {
	page := Pagination(c)
	return page.Limit, page.Offset
}

func integer(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return fallback
	}
	return value
}
