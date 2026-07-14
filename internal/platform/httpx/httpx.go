package httpx

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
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

func OK(c *gin.Context, data any)      { c.JSON(http.StatusOK, Envelope{Data: data}) }
func Created(c *gin.Context, data any) { c.JSON(http.StatusCreated, Envelope{Data: data}) }
func NoContent(c *gin.Context)         { c.Status(http.StatusNoContent) }

func Fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, Envelope{Error: &Error{Code: code, Message: message}})
}

func Validation(c *gin.Context, fields map[string]string) {
	c.AbortWithStatusJSON(http.StatusUnprocessableEntity, Envelope{Error: &Error{
		Code: "validation_error", Message: "input tidak valid", Fields: fields,
	}})
}

func DatabaseError(c *gin.Context, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		Fail(c, http.StatusNotFound, "not_found", "data tidak ditemukan")
		return
	}
	Fail(c, http.StatusInternalServerError, "internal_error", "terjadi kesalahan pada server")
}

func Page(c *gin.Context) (limit, offset int) {
	limit = integer(c.Query("limit"), 20)
	if limit > 100 {
		limit = 100
	}
	page := integer(c.Query("page"), 1)
	if page < 1 {
		page = 1
	}
	return limit, (page - 1) * limit
}

func integer(raw string, fallback int) int {
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return fallback
	}
	return value
}
