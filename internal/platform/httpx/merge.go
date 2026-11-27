package httpx

import (
	"encoding/json"
	"io"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
)

// BindMerged membaca body JSON ke dst yang sudah berisi data lama, sehingga
// field yang tidak dikirim dipertahankan. Aturan binding diterapkan pada hasil
// gabungan. Kunci yang dikirim dikembalikan agar pemanggil bisa membedakan
// "tidak dikirim" dari nilai nol.
func BindMerged(c *gin.Context, dst any) (map[string]bool, error) {
	raw, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, dst); err != nil {
		return nil, err
	}
	sent := make(map[string]bool, len(fields))
	for key := range fields {
		sent[key] = true
	}
	return sent, binding.Validator.ValidateStruct(dst)
}
