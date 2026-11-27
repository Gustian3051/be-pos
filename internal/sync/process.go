package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gin-gonic/gin/binding"
	"github.com/jackc/pgx/v5"

	"github.com/pos/backend/internal/inventory"
	"github.com/pos/backend/internal/sales"
)

var errOperationIDInUse = errors.New("operation id already used")

// Process menjalankan satu operasi offline. Hanya hasil sukses yang final:
// operasi yang gagal atau terputus dapat dikirim ulang. Setiap operasi dikenali
// dari ID-nya di tabel tujuan, sehingga pengulangan tidak diterapkan dua kali.
func (r *Repository) Process(ctx context.Context, storeID, userID, deviceID, role, requestID string, op Operation) OperationResult {
	// Operasi yang sudah dimulai diselesaikan walau koneksi klien terputus.
	ctx = context.WithoutCancel(ctx)
	result := OperationResult{ID: op.ID, DeviceSequence: op.DeviceSequence}
	previous, firstSeen, err := r.claim(ctx, storeID, deviceID, op)
	switch {
	case errors.Is(err, ErrPayloadConflict):
		result.Status, result.ErrorCode, result.Message = "conflict", "payload_conflict", "ID atau urutan perangkat telah digunakan dengan operasi berbeda"
		return result
	case err != nil:
		result.Status = "failed"
		result.ErrorCode, result.Message = classify(err)
		return result
	case previous != nil:
		result.Status, result.Replayed = "succeeded", true
		_ = json.Unmarshal(previous, &result.Data)
		return result
	}

	data, replay, processErr := r.apply(ctx, storeID, userID, deviceID, role, requestID, op, firstSeen)
	result.Status, result.Replayed = "succeeded", replay
	if processErr != nil {
		result.Status = "failed"
		result.ErrorCode, result.Message = classify(processErr)
		data = nil
	}
	result.Data = data
	resultJSON, _ := json.Marshal(data)
	// Status sukses tidak pernah diturunkan oleh kiriman lain yang gagal. Bila
	// pembaruan ini gagal, kirim ulang akan memeriksa tabel tujuan lagi.
	if _, err = r.db.Exec(ctx, `UPDATE sync_operations SET status=$2,result=$3,error_code=NULLIF($4,''),processed_at=now() WHERE id=$1 AND status<>'succeeded'`, op.ID, result.Status, resultJSON, result.ErrorCode); err != nil {
		classify(err)
	}
	return result
}

// claim mencatat operasi. Nilai kembali non-nil berarti operasi sudah sukses
// sebelumnya dan berisi hasil tersimpannya.
func (r *Repository) claim(ctx context.Context, storeID, deviceID string, op Operation) (previous []byte, firstSeen time.Time, err error) {
	firstSeen = time.Now().UTC()
	canonical, _ := json.Marshal(op.Payload)
	sum := sha256.Sum256(canonical)
	hash := hex.EncodeToString(sum[:])

	tag, err := r.db.Exec(ctx, `INSERT INTO sync_operations(id,store_id,device_id,device_sequence,operation,payload,payload_hash,status) VALUES($1,$2,$3,$4,$5,$6,$7,'processing') ON CONFLICT DO NOTHING`, op.ID, storeID, deviceID, op.DeviceSequence, op.Type, op.Payload, hash)
	if err != nil {
		return nil, firstSeen, err
	}
	if tag.RowsAffected() == 1 {
		return nil, firstSeen, nil
	}

	var oldHash, status string
	var oldResult []byte
	// Baris harus cocok seluruhnya: ID, perangkat, urutan, dan jenis operasi.
	err = r.db.QueryRow(ctx, `SELECT payload_hash,status,COALESCE(result,'null'::jsonb),created_at FROM sync_operations WHERE id=$1 AND device_id=$2 AND device_sequence=$3 AND operation=$4`, op.ID, deviceID, op.DeviceSequence, op.Type).Scan(&oldHash, &status, &oldResult, &firstSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, firstSeen, ErrPayloadConflict
	}
	if err != nil {
		return nil, firstSeen, err
	}
	// Isi boleh diperbaiki hanya setelah operasi dinyatakan gagal.
	if oldHash != hash && status != "failed" {
		return nil, firstSeen, ErrPayloadConflict
	}
	if status == "succeeded" {
		return oldResult, firstSeen, nil
	}
	_, err = r.db.Exec(ctx, `UPDATE sync_operations SET payload=$2,payload_hash=$3,status='processing',error_code=NULL,processed_at=NULL WHERE id=$1 AND status<>'succeeded'`, op.ID, op.Payload, hash)
	return nil, firstSeen, err
}

func (r *Repository) apply(ctx context.Context, storeID, userID, deviceID, role, requestID string, op Operation, firstSeen time.Time) (any, bool, error) {
	switch op.Type {
	case "sale.create":
		return r.applySale(ctx, storeID, userID, deviceID, role, requestID, op, firstSeen)
	case "inventory.adjust":
		return r.applyAdjustment(ctx, storeID, userID, deviceID, requestID, op)
	}
	return nil, false, errInvalidPayload
}

func (r *Repository) applySale(ctx context.Context, storeID, userID, deviceID, role, requestID string, op Operation, firstSeen time.Time) (any, bool, error) {
	var in sales.CreateInput
	if json.Unmarshal(op.Payload, &in) != nil {
		return nil, false, errInvalidPayload
	}
	in.DeviceSequence = op.DeviceSequence
	// Validator hanya menerima UUID huruf kecil; sebagian klien mengirim besar.
	in.ID = strings.ToLower(in.ID)
	for i := range in.Items {
		in.Items[i].ProductUnitID = strings.ToLower(in.Items[i].ProductUnitID)
	}
	// Aturan binding yang sama dengan endpoint HTTP.
	if err := binding.Validator.ValidateStruct(&in); err != nil {
		return nil, false, err
	}
	in.Approved = role == "owner" || role == "supervisor"
	in.Offline = true
	in.PriceAt = r.priceTime(in.BusinessAt, firstSeen)
	// Create mengembalikan penjualan yang sudah ada bila ID pernah diproses.
	detail, replay, err := r.sales.Create(ctx, storeID, userID, deviceID, in)
	if errors.Is(err, sales.ErrSaleIDConflict) {
		return nil, false, err
	}
	if err != nil {
		// Penjualan bisa sudah tersimpan walau pembacaan hasilnya gagal.
		saved, getErr := r.sales.Get(ctx, storeID, in.ID)
		if getErr != nil {
			return nil, false, err
		}
		detail = saved
	}
	if !replay {
		r.audit.Write(ctx, storeID, userID, deviceID, "sale.create", "sale", detail.Sale.ID, nil, detail, "", requestID)
	}
	return detail, replay, nil
}

func (r *Repository) applyAdjustment(ctx context.Context, storeID, userID, deviceID, requestID string, op Operation) (any, bool, error) {
	var in inventory.AdjustmentInput
	if json.Unmarshal(op.Payload, &in) != nil {
		return nil, false, errInvalidPayload
	}
	in.ID = op.ID
	in.ProductID, in.ProductUnitID = strings.ToLower(in.ProductID), strings.ToLower(in.ProductUnitID)
	if err := binding.Validator.ValidateStruct(&in); err != nil {
		return nil, false, err
	}
	// saved mengembalikan mutasi dengan ID operasi ini bila sudah tersimpan.
	saved := func() (inventory.Movement, error) {
		movement, err := r.inventory.Find(ctx, storeID, in.ID)
		if err == nil && (!strings.EqualFold(movement.ProductID, in.ProductID) || movement.MovementType != in.MovementType) {
			return movement, errOperationIDInUse
		}
		return movement, err
	}
	movement, err := saved()
	if err == nil {
		return movement, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}
	movement, err = r.inventory.Adjust(ctx, storeID, userID, deviceID, in)
	if err != nil {
		existing, findErr := saved()
		if findErr != nil {
			return nil, false, err
		}
		return existing, true, nil
	}
	r.audit.Write(ctx, storeID, userID, deviceID, "inventory.adjust", "stock_movement", movement.ID, nil, movement, in.Reason, requestID)
	return movement, false, nil
}
