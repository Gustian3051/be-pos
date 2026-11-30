package httpx

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type Meta struct {
	NextCursor *string `json:"next_cursor"`
	Limit      int     `json:"limit"`
}

// Data menulis {"data": ...}.
func Data(c *gin.Context, status int, data any) {
	c.JSON(status, gin.H{"data": data})
}

// List menulis daftar berhalaman. data harus slice bukan nil.
func List(c *gin.Context, data any, next *string, limit int) {
	c.JSON(http.StatusOK, gin.H{"data": data, "meta": Meta{next, limit}})
}
