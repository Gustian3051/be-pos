package httpx

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

var errJSON = NewError(http.StatusBadRequest, "INVALID_JSON", "Body JSON tidak valid.")

// DecodeStrict membaca tepat satu nilai JSON dan menolak field tak dikenal.
func DecodeStrict(c *gin.Context, dst any) error {
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return NewError(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Body terlalu besar.")
		}
		return errJSON
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var syntax *json.SyntaxError
		var typed *json.UnmarshalTypeError
		switch {
		case errors.As(err, &syntax), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF),
			strings.HasPrefix(err.Error(), "json: unknown field"):
			return errJSON
		case errors.As(err, &typed):
			return Invalid(typed.Field, "tipe data salah")
		default:
			return Invalid("", err.Error())
		}
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errJSON
	}
	return nil
}

// ID membaca parameter path berupa UUID. Yang bukan UUID dianggap tidak ada.
func ID(c *gin.Context, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(c.Param(name))
	if err != nil {
		return uuid.Nil, NotFound()
	}
	return id, nil
}

// IfMatch membaca versi dari header If-Match.
func IfMatch(c *gin.Context) (int64, error) {
	raw := c.GetHeader("If-Match")
	if raw == "" {
		return 0, NewError(http.StatusPreconditionRequired, "PRECONDITION_REQUIRED", "Header If-Match wajib diisi.")
	}
	v, err := strconv.ParseInt(strings.Trim(raw, `"`), 10, 64)
	if err != nil {
		return 0, VersionMismatch()
	}
	return v, nil
}

func SetETag(c *gin.Context, version int64) {
	c.Header("ETag", `"`+strconv.FormatInt(version, 10)+`"`)
}

const (
	defaultLimit = 25
	maxLimit     = 100
)

// BadCursor adalah 400 untuk cursor atau limit yang tidak bisa dipakai.
func BadCursor() *Error {
	return NewError(http.StatusBadRequest, "INVALID_CURSOR", "Cursor atau limit tidak valid.")
}

type cursor struct {
	Filter string   `json:"f"`
	Parts  []string `json:"p"`
}

// filterHash mengikat cursor pada path dan filter.
func filterHash(c *gin.Context) string {
	q := c.Request.URL.Query()
	q.Del("cursor")
	q.Del("limit")
	sum := sha256.Sum256([]byte(c.Request.URL.Path + "?" + q.Encode()))
	return hex.EncodeToString(sum[:8])
}

// Page membaca limit dan cursor. parts bernilai nil pada halaman pertama.
func Page(c *gin.Context) (parts []string, limit int, err error) {
	limit = defaultLimit
	if raw, ok := c.GetQuery("limit"); ok {
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > maxLimit {
			return nil, 0, BadCursor()
		}
	}
	raw := c.Query("cursor")
	if raw == "" {
		return nil, limit, nil
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, 0, BadCursor()
	}
	var cur cursor
	if json.Unmarshal(data, &cur) != nil || cur.Filter != filterHash(c) || len(cur.Parts) == 0 {
		return nil, 0, BadCursor()
	}
	return cur.Parts, limit, nil
}

func EncodeCursor(c *gin.Context, parts ...string) string {
	data, _ := json.Marshal(cursor{filterHash(c), parts})
	return base64.RawURLEncoding.EncodeToString(data)
}
