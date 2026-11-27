package customer

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pos/backend/internal/platform/database"
	"strconv"
	"strings"
	"time"
)

var ErrExcessPayment = errors.New("payment exceeds balance")
var ErrCustomerInUse = errors.New("customer has transaction history")
var ErrShiftRequired = errors.New("cash payment requires active shift")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }
func (r *Repository) List(ctx context.Context, storeID, q string, limit, offset int) ([]Customer, error) {
	rows, e := r.db.Query(ctx, `SELECT id,code,name,phone,address,credit_limit,blocked,status,version,created_at,updated_at FROM customers WHERE store_id=$1 AND ($2='' OR name ILIKE '%'||$2||'%' OR code ILIKE '%'||$2||'%' OR phone ILIKE '%'||$2||'%') ORDER BY name,id LIMIT $3 OFFSET $4`, storeID, q, limit, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Customer{}
	for rows.Next() {
		var v Customer
		if e = rows.Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.CreditLimit, &v.Blocked, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) Create(ctx context.Context, storeID string, in Input) (Customer, error) {
	var v Customer
	e := r.db.QueryRow(ctx, `INSERT INTO customers(store_id,code,name,phone,address,credit_limit,blocked,status) VALUES($1,$2,$3,$4,$5,$6,$7,COALESCE(NULLIF($8,''),'active')) RETURNING id,code,name,phone,address,credit_limit,blocked,status,version,created_at,updated_at`, storeID, in.Code, in.Name, in.Phone, in.Address, in.CreditLimit, in.Blocked, in.Status).Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.CreditLimit, &v.Blocked, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, e
}
func (r *Repository) Update(ctx context.Context, storeID, id string, in Input) (Customer, error) {
	if in.Status == "" {
		in.Status = "active"
	}
	var v Customer
	e := r.db.QueryRow(ctx, `UPDATE customers SET code=$3,name=$4,phone=$5,address=$6,credit_limit=$7,blocked=$8,status=$9 WHERE id=$1 AND store_id=$2 AND version=$10 RETURNING id,code,name,phone,address,credit_limit,blocked,status,version,created_at,updated_at`, id, storeID, in.Code, in.Name, in.Phone, in.Address, in.CreditLimit, in.Blocked, in.Status, in.Version).Scan(&v.ID, &v.Code, &v.Name, &v.Phone, &v.Address, &v.CreditLimit, &v.Blocked, &v.Status, &v.Version, &v.CreatedAt, &v.UpdatedAt)
	return v, database.VersionError(ctx, r.db, e, `SELECT EXISTS(SELECT 1 FROM customers WHERE id=$1 AND store_id=$2)`, id, storeID)
}
func (r *Repository) Delete(ctx context.Context, storeID, id string) error {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{})
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	var lockedID string
	if e = tx.QueryRow(ctx, `SELECT id FROM customers WHERE id=$1 AND store_id=$2 FOR UPDATE`, id, storeID).Scan(&lockedID); e != nil {
		return e
	}
	var used bool
	if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sales WHERE customer_id=$1 UNION ALL SELECT 1 FROM receivables WHERE customer_id=$1)`, id).Scan(&used); e != nil {
		return e
	}
	if used {
		return ErrCustomerInUse
	}
	if _, e = tx.Exec(ctx, `DELETE FROM customers WHERE id=$1 AND store_id=$2`, id, storeID); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (r *Repository) ListReceivables(ctx context.Context, storeID, status string, overdue bool, limit, offset int) ([]Receivable, error) {
	rows, e := r.db.Query(ctx, `SELECT r.id,r.customer_id,c.name,r.sale_id,s.number,r.original_amount,r.paid_amount,r.balance,r.due_date,r.status,r.created_at,r.updated_at FROM receivables r JOIN customers c ON c.id=r.customer_id JOIN sales s ON s.id=r.sale_id WHERE r.store_id=$1 AND ($2='' OR r.status=$2) AND (NOT $3 OR r.status='open' AND r.due_date<(now() AT TIME ZONE (SELECT timezone FROM stores WHERE id=$1))::date) ORDER BY r.due_date NULLS LAST,r.created_at LIMIT $4 OFFSET $5`, storeID, status, overdue, limit, offset)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Receivable{}
	for rows.Next() {
		var v Receivable
		if e = rows.Scan(&v.ID, &v.CustomerID, &v.CustomerName, &v.SaleID, &v.SaleNumber, &v.OriginalAmount, &v.PaidAmount, &v.Balance, &v.DueDate, &v.Status, &v.CreatedAt, &v.UpdatedAt); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *Repository) Pay(ctx context.Context, storeID, userID, deviceID, receivableID string, in PaymentInput) (Receivable, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{})
	if e != nil {
		return Receivable{}, e
	}
	defer tx.Rollback(ctx)
	var v Receivable
	e = tx.QueryRow(ctx, `SELECT r.id,r.customer_id,c.name,r.sale_id,s.number,r.original_amount,r.paid_amount,r.balance,r.due_date,r.status,r.created_at,r.updated_at FROM receivables r JOIN customers c ON c.id=r.customer_id JOIN sales s ON s.id=r.sale_id WHERE r.id=$1 AND r.store_id=$2 AND r.status='open' FOR UPDATE`, receivableID, storeID).Scan(&v.ID, &v.CustomerID, &v.CustomerName, &v.SaleID, &v.SaleNumber, &v.OriginalAmount, &v.PaidAmount, &v.Balance, &v.DueDate, &v.Status, &v.CreatedAt, &v.UpdatedAt)
	if e != nil {
		return Receivable{}, e
	}
	if in.Amount > v.Balance {
		return Receivable{}, ErrExcessPayment
	}
	in.ShiftID = database.OptionalID(in.ShiftID)
	if in.ShiftID != nil && in.Method != "cash" {
		owned, ownErr := database.ShiftInStore(ctx, tx, storeID, "", *in.ShiftID)
		if ownErr != nil {
			return Receivable{}, ownErr
		}
		if !owned {
			return Receivable{}, ErrInvalidShift
		}
	}
	if in.Method == "cash" {
		if in.ShiftID == nil || strings.TrimSpace(*in.ShiftID) == "" {
			return Receivable{}, ErrShiftRequired
		}
		// Sif milik perangkat ini, dikunci agar tidak ditutup bersamaan.
		var shiftID string
		e = tx.QueryRow(ctx, `SELECT id FROM cash_shifts WHERE id=$1 AND store_id=$2 AND device_id=NULLIF($3,'')::uuid AND status='open' FOR SHARE`, *in.ShiftID, storeID, deviceID).Scan(&shiftID)
		if errors.Is(e, pgx.ErrNoRows) {
			return Receivable{}, ErrShiftRequired
		}
		if e != nil {
			return Receivable{}, e
		}
	}
	newBalance := v.Balance - in.Amount
	status := "open"
	if newBalance == 0 {
		status = "paid"
	}
	e = tx.QueryRow(ctx, `UPDATE receivables SET paid_amount=paid_amount+$2,balance=$3,status=$4,updated_at=now() WHERE id=$1 RETURNING paid_amount,balance,status,updated_at`, receivableID, in.Amount, newBalance, status).Scan(&v.PaidAmount, &v.Balance, &v.Status, &v.UpdatedAt)
	if e != nil {
		return Receivable{}, e
	}
	if _, e = tx.Exec(ctx, `INSERT INTO payments(store_id,receivable_id,shift_id,method,amount,reference,direction,received_by,paid_at,tendered_amount,change_amount) VALUES($1,$2,$3,$4,$5,$6,'in',$7,now(),$5,0)`, storeID, receivableID, in.ShiftID, in.Method, in.Amount, in.Reference, userID); e != nil {
		return Receivable{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return Receivable{}, e
	}
	return v, nil
}
func (r *Repository) Reminder(ctx context.Context, storeID, id string) (map[string]any, error) {
	var name, phone string
	var balance int64
	var due *time.Time
	e := r.db.QueryRow(ctx, `SELECT c.name,c.phone,r.balance,r.due_date FROM receivables r JOIN customers c ON c.id=r.customer_id WHERE r.id=$1 AND r.store_id=$2 AND r.status='open'`, id, storeID).Scan(&name, &phone, &balance, &due)
	if e != nil {
		return nil, e
	}
	message := "Yth. " + name + ", pengingat saldo utang Anda di WarungKasir adalah Rp" + formatRupiah(balance) + "."
	if due != nil {
		message += " Jatuh tempo " + due.Format("02-01-2006") + "."
	}
	return map[string]any{"phone": phone, "message": message, "requires_manual_confirmation": true}, nil
}
func formatRupiah(v int64) string {
	raw := strconv.FormatInt(v, 10)
	var b strings.Builder
	for i, ch := range raw {
		if i > 0 && (len(raw)-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(ch)
	}
	return b.String()
}

// ErrInvalidShift dipakai ketika sif bukan milik toko.
var ErrInvalidShift = errors.New("shift does not belong to this store")

// Input mengembalikan data pelanggan sekarang tanpa versi: klien wajib
// mengirim versinya sendiri.
func (r *Repository) Input(ctx context.Context, storeID, id string) (Input, error) {
	var v Input
	err := r.db.QueryRow(ctx, `SELECT code,name,phone,address,credit_limit,blocked,status FROM customers WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&v.Code, &v.Name, &v.Phone, &v.Address, &v.CreditLimit, &v.Blocked, &v.Status)
	return v, err
}
