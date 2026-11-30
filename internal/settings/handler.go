package settings

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/audit"
	"github.com/pos/backend/internal/auth"
	"github.com/pos/backend/internal/platform/db"
	"github.com/pos/backend/internal/platform/httpx"
)

type handler struct{ d httpx.Deps }

// Register memasang route pengaturan di bawah rg yang sudah terautentikasi.
func Register(rg *gin.RouterGroup, d httpx.Deps) {
	h := &handler{d}
	rg.GET("/settings/store", auth.Require("settings.read"), h.getStore)
	rg.PATCH("/settings/store", auth.Require("settings.write"), h.patchStore)
	rg.GET("/settings/compliance", auth.Require("compliance.write"), h.getCompliance)
	rg.PATCH("/settings/compliance", auth.Require("compliance.write"), h.patchCompliance)
	rg.GET("/registers", auth.Require("cashier.open", "registers.write"), h.listRegisters)
	rg.POST("/registers", auth.Require("registers.write"), h.createRegister)
	rg.PATCH("/registers/:id", auth.Require("registers.write"), h.patchRegister)
}

type Store struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Timezone string `json:"timezone"`
	Version  int64  `json:"version,string"`
}

type Compliance struct {
	RestrictedSalesEligible bool       `json:"restricted_sales_eligible"`
	PolicyVersion           int64      `json:"policy_version,string"`
	PolicyReviewedAt        *time.Time `json:"policy_reviewed_at"`
	Version                 int64      `json:"version,string"`
}

func readStore(ctx context.Context, q db.Querier) (Store, error) {
	var s Store
	err := q.QueryRow(ctx, `SELECT name,address,timezone,version FROM outlets WHERE id=app_outlet_id()`).
		Scan(&s.Name, &s.Address, &s.Timezone, &s.Version)
	return s, err
}

func readCompliance(ctx context.Context, q db.Querier) (Compliance, error) {
	var v Compliance
	err := q.QueryRow(ctx, `SELECT restricted_sales_eligible,policy_version,policy_reviewed_at,version FROM outlets WHERE id=app_outlet_id()`).
		Scan(&v.RestrictedSalesEligible, &v.PolicyVersion, &v.PolicyReviewedAt, &v.Version)
	return v, err
}

// @Summary  Profil toko
// @Tags     settings
// @Produce  json
// @Success  200 {object} object{data=Store}
// @Router   /api/v1/settings/store [get]
func (h *handler) getStore(c *gin.Context) {
	s, err := readStore(c.Request.Context(), h.d.Pool)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, s.Version)
	httpx.Data(c, http.StatusOK, s)
}

type PatchStoreRequest struct {
	Name     *string `json:"name"`
	Address  *string `json:"address"`
	Timezone *string `json:"timezone"`
}

// @Summary     Ubah profil toko
// @Description Mengubah alamat mencabut kelayakan penjualan terbatas sampai ditinjau ulang.
// @Tags        settings
// @Accept      json
// @Produce     json
// @Param       If-Match header   string            true "Versi"
// @Param       body     body     PatchStoreRequest true "Perubahan"
// @Success     200      {object} object{data=Store}
// @Failure     412      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/settings/store [patch]
func (h *handler) patchStore(c *gin.Context) {
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in PatchStoreRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out Store
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := LockPolicy(ctx, tx, true); err != nil {
			return err
		}
		before, err := readStore(ctx, tx)
		if err != nil {
			return err
		}
		if before.Version != version {
			return httpx.VersionMismatch()
		}
		next := before
		if in.Name != nil {
			if next.Name, err = httpx.Text("name", *in.Name, 120); err != nil {
				return err
			}
		}
		if in.Address != nil {
			if next.Address, err = httpx.OptionalText("address", *in.Address, 300); err != nil {
				return err
			}
		}
		if in.Timezone != nil {
			if _, err := time.LoadLocation(*in.Timezone); err != nil || *in.Timezone == "" || *in.Timezone == "Local" {
				return httpx.Invalid("timezone", "zona waktu IANA tidak dikenal")
			}
			next.Timezone = *in.Timezone
		}
		moved := next.Address != before.Address
		if _, err := tx.Exec(ctx, `UPDATE outlets SET name=$1,address=$2,timezone=$3,version=version+1,
			restricted_sales_eligible = restricted_sales_eligible AND NOT $4::boolean,
			policy_version = policy_version + CASE WHEN $4::boolean THEN 1 ELSE 0 END,
			policy_reviewed_at = CASE WHEN $4::boolean THEN NULL ELSE policy_reviewed_at END
			WHERE id=app_outlet_id()`, next.Name, next.Address, next.Timezone, moved); err != nil {
			return err
		}
		// Selama usaha hanya punya satu cabang, nama usaha mengikuti nama toko.
		if _, err := tx.Exec(ctx, `UPDATE businesses SET name=$1 WHERE id=app_business_id()
			AND (SELECT count(*) FROM outlets)=1`, next.Name); err != nil {
			return err
		}
		if out, err = readStore(ctx, tx); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "settings.store.update", EntityType: "store", Before: before, After: out})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.Version)
	httpx.Data(c, http.StatusOK, out)
}

// @Summary  Status kelayakan penjualan terbatas
// @Tags     settings
// @Produce  json
// @Success  200 {object} object{data=Compliance}
// @Router   /api/v1/settings/compliance [get]
func (h *handler) getCompliance(c *gin.Context) {
	v, err := readCompliance(c.Request.Context(), h.d.Pool)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, v.Version)
	httpx.Data(c, http.StatusOK, v)
}

type PatchComplianceRequest struct {
	RestrictedSalesEligible *bool  `json:"restricted_sales_eligible"`
	Reason                  string `json:"reason"`
}

// @Summary     Dokumentasikan tinjauan kelayakan
// @Description Tidak dapat mengesampingkan larangan satuan.
// @Tags        settings
// @Accept      json
// @Produce     json
// @Param       If-Match header   string                 true "Versi"
// @Param       body     body     PatchComplianceRequest true "Hasil tinjauan"
// @Success     200      {object} object{data=Compliance}
// @Failure     422      {object} httpx.ErrorEnvelope
// @Security    CSRFToken
// @Router      /api/v1/settings/compliance [patch]
func (h *handler) patchCompliance(c *gin.Context) {
	version, err := httpx.IfMatch(c)
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	var in PatchComplianceRequest
	if err := httpx.DecodeStrict(c, &in); err != nil {
		httpx.Fail(c, err)
		return
	}
	reason, err := httpx.Text("reason", in.Reason, 500)
	if err == nil && in.RestrictedSalesEligible == nil {
		err = httpx.Invalid("restricted_sales_eligible", "wajib diisi")
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	ctx := c.Request.Context()
	actor := auth.From(c)
	var out Compliance
	err = db.InTx(ctx, h.d.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if _, err := LockPolicy(ctx, tx, true); err != nil {
			return err
		}
		before, err := readCompliance(ctx, tx)
		if err != nil {
			return err
		}
		if before.Version != version {
			return httpx.VersionMismatch()
		}
		if _, err := tx.Exec(ctx, `UPDATE outlets SET restricted_sales_eligible=$1,policy_version=policy_version+1,
			policy_reviewed_at=$2,version=version+1 WHERE id=app_outlet_id()`, *in.RestrictedSalesEligible, h.d.Clock.Now()); err != nil {
			return err
		}
		if out, err = readCompliance(ctx, tx); err != nil {
			return err
		}
		return audit.Append(ctx, tx, audit.Event{ActorID: &actor.UserID, Action: "settings.compliance.update", EntityType: "store", Before: before, After: out, Reason: reason})
	})
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	httpx.SetETag(c, out.Version)
	httpx.Data(c, http.StatusOK, out)
}
