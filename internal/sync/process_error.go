package sync

import (
	"errors"
	"log/slog"

	"github.com/go-playground/validator/v10"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/sales"
)

var errInvalidPayload = errors.New("invalid payload")

var businessErrors = []struct {
	err           error
	code, message string
}{
	{errInvalidPayload, "validation_error", "data operasi tidak valid"},
	{errOperationIDInUse, "operation_conflict", "ID operasi sudah dipakai mutasi lain"},
	{sales.ErrBatchExpired, "batch_expired", "stok tersisa sudah kedaluwarsa"},
	{sales.ErrInvalidBusinessTime, "invalid_business_at", "waktu transaksi di luar rentang yang diizinkan"},
	{sales.ErrSaleIDConflict, "sale_id_conflict", "ID transaksi sudah dipakai dengan isi berbeda"},
	{sales.ErrInsufficientStock, "insufficient_stock", "stok tidak mencukupi"},
	{inventory.ErrNegativeStock, "insufficient_stock", "stok tidak mencukupi"},
	{sales.ErrPaymentMismatch, "payment_mismatch", "jumlah pembayaran tidak sama dengan total"},
	{sales.ErrApprovalRequired, "approval_required", "transaksi membutuhkan persetujuan supervisor"},
	{sales.ErrShiftRequired, "shift_required", "transaksi tunai wajib memakai sif kasir aktif"},
	{sales.ErrInvalidReference, "invalid_reference", "pelanggan atau sif tidak valid untuk toko ini"},
	{sales.ErrInvalidSale, "invalid_sale", "produk, resep, jumlah, atau pembayaran transaksi tidak valid"},
	{inventory.ErrInvalidMovement, "invalid_stock_movement", "jenis, jumlah, atau batch penyesuaian stok tidak valid"},
	{pgx.ErrNoRows, "not_found", "data tidak ditemukan"},
}

// classify menerjemahkan galat menjadi kode yang bisa ditindaklanjuti klien.
// Galat tak dikenal hanya dicatat di server agar detail database tidak bocor.
func classify(err error) (code, message string) {
	var invalid validator.ValidationErrors
	if errors.As(err, &invalid) {
		err = errInvalidPayload
	}
	for _, known := range businessErrors {
		if errors.Is(err, known.err) {
			return known.code, known.message
		}
	}
	slog.Error("sync_operation_failed", "error", err)
	return "internal_error", "terjadi kesalahan pada server"
}
