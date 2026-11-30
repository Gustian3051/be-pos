package sales

import (
	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/httpx"
)

type handler struct{ d httpx.Deps }

// Register memasang route penjualan di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	rg.POST("/sales/quote", auth.Require("sales.post"), h.postQuote)
	rg.POST("/sales", auth.Require("sales.post"), h.postSale)
	read := auth.Require("sales.read.own", "sales.read.all")
	rg.GET("/sales", read, h.listSales)
	rg.GET("/sales/:id", read, h.getSale)
	rg.GET("/sales/:id/receipt", read, h.receipt)
	rg.POST("/sales/:id/returns/preview", auth.Require("sales.return"), h.previewReturn)
	rg.POST("/sales/:id/returns", auth.Require("sales.return"), h.postReturn)
}
