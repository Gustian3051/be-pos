// Package httpx berisi konvensi HTTP bersama (API specification bagian 1).
package httpx

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"
)

type Detail struct {
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}

// Error adalah kegagalan yang aman ditampilkan ke klien.
type Error struct {
	Status  int
	Code    string
	Message string
	Details []Detail
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func NewError(status int, code, message string, details ...Detail) *Error {
	return &Error{Status: status, Code: code, Message: message, Details: details}
}

// Invalid adalah 422 VALIDATION_ERROR untuk satu field.
func Invalid(field, reason string) *Error {
	return NewError(http.StatusUnprocessableEntity, "VALIDATION_ERROR", "Data tidak valid.", Detail{field, reason})
}

// Unprocessable adalah kegagalan aturan domain.
func Unprocessable(code, message string, details ...Detail) *Error {
	return NewError(http.StatusUnprocessableEntity, code, message, details...)
}

func Conflict(code, message string, details ...Detail) *Error {
	return NewError(http.StatusConflict, code, message, details...)
}

func NotFound() *Error {
	return NewError(http.StatusNotFound, "NOT_FOUND", "Data tidak ditemukan.")
}

func Forbidden() *Error {
	return NewError(http.StatusForbidden, "FORBIDDEN", "Anda tidak punya izin untuk tindakan ini.")
}

func VersionMismatch() *Error {
	return NewError(http.StatusPreconditionFailed, "VERSION_MISMATCH", "Data sudah berubah. Muat ulang lalu coba lagi.")
}

type ErrorBody struct {
	Code      string   `json:"code"`
	Message   string   `json:"message"`
	Details   []Detail `json:"details,omitempty"`
	RequestID string   `json:"request_id"`
}

// ErrorEnvelope adalah bentuk semua respons gagal.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// Fail menulis amplop error. Error yang bukan *Error dicatat di log dan tidak
// pernah diteruskan ke klien.
func Fail(c *gin.Context, err error) {
	var e *Error
	if !errors.As(err, &e) {
		slog.ErrorContext(c.Request.Context(), "internal_error",
			"request_id", RequestIDFrom(c.Request.Context()), "route", c.FullPath(), "error", err.Error())
		e = NewError(http.StatusInternalServerError, "INTERNAL", "Terjadi kesalahan di server.")
	}
	c.AbortWithStatusJSON(e.Status, ErrorEnvelope{ErrorBody{e.Code, e.Message, e.Details, RequestIDFrom(c.Request.Context())}})
}
