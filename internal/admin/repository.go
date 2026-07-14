package admin

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	"time"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }
func (r *Repository) Roles(ctx context.Context, storeID string) ([]map[string]any, error) {
	return maps(ctx, r.db, `SELECT id,code,name,permissions FROM roles WHERE store_id=$1 ORDER BY name`, storeID)
}
func (r *Repository) Users(ctx context.Context, storeID string) ([]map[string]any, error) {
	return maps(ctx, r.db, `SELECT u.id,u.username,u.full_name,u.status,u.version,u.last_login_at,u.created_at,r.id role_id,r.code role,e.id employee_id,e.employee_code,e.position,e.monthly_salary FROM users u JOIN roles r ON r.id=u.role_id LEFT JOIN employees e ON e.user_id=u.id AND e.store_id=u.store_id WHERE u.store_id=$1 ORDER BY u.full_name`, storeID)
}
func (r *Repository) CreateUser(ctx context.Context, storeID string, in UserInput) (map[string]any, error) {
	hash, e := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if e != nil {
		return nil, e
	}
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	rows, e := maps(ctx, tx, `INSERT INTO users(store_id,role_id,username,full_name,password_hash) SELECT $1,r.id,$3,$4,$5 FROM roles r WHERE r.id=$2 AND r.store_id=$1 RETURNING id,username,full_name,status,version,created_at`, storeID, in.RoleID, in.Username, in.FullName, string(hash))
	if e != nil || len(rows) == 0 {
		if e == nil {
			e = pgx.ErrNoRows
		}
		return nil, e
	}
	if in.EmployeeID != nil {
		tag, linkErr := tx.Exec(ctx, `UPDATE employees SET user_id=$1 WHERE id=$2 AND store_id=$3 AND user_id IS NULL`, rows[0]["id"], *in.EmployeeID, storeID)
		if linkErr != nil {
			return nil, linkErr
		}
		if tag.RowsAffected() != 1 {
			return nil, pgx.ErrNoRows
		}
		rows[0]["employee_id"] = *in.EmployeeID
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, e
	}
	return rows[0], nil
}
func (r *Repository) UpdateUser(ctx context.Context, storeID, id string, in UserUpdate) (map[string]any, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{})
	if e != nil {
		return nil, e
	}
	defer tx.Rollback(ctx)
	rows, e := maps(ctx, tx, `UPDATE users u SET role_id=r.id,full_name=$4,status=$5 FROM roles r WHERE u.id=$1 AND u.store_id=$2 AND u.version=$6 AND r.id=$3 AND r.store_id=$2 RETURNING u.id,u.username,u.full_name,u.status,u.version,u.updated_at`, id, storeID, in.RoleID, in.FullName, in.Status, in.Version)
	if e != nil || len(rows) == 0 {
		if e == nil {
			e = pgx.ErrNoRows
		}
		return nil, e
	}
	if _, e = tx.Exec(ctx, `UPDATE employees SET user_id=NULL WHERE store_id=$1 AND user_id=$2`, storeID, id); e != nil {
		return nil, e
	}
	if in.EmployeeID != nil {
		tag, linkErr := tx.Exec(ctx, `UPDATE employees SET user_id=$1 WHERE id=$2 AND store_id=$3 AND user_id IS NULL`, id, *in.EmployeeID, storeID)
		if linkErr != nil {
			return nil, linkErr
		}
		if tag.RowsAffected() != 1 {
			return nil, pgx.ErrNoRows
		}
		rows[0]["employee_id"] = *in.EmployeeID
	}
	if in.Status != "active" {
		_, _ = tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id)
	}
	if e = tx.Commit(ctx); e != nil {
		return nil, e
	}
	return rows[0], nil
}
func (r *Repository) ResetPassword(ctx context.Context, storeID, id, password string) error {
	hash, e := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if e != nil {
		return e
	}
	tag, e := r.db.Exec(ctx, `UPDATE users SET password_hash=$3,failed_login_count=0,locked_until=NULL WHERE id=$1 AND store_id=$2`, id, storeID, string(hash))
	if e == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return e
}
func (r *Repository) Store(ctx context.Context, storeID string) (map[string]any, error) {
	rows, e := maps(ctx, r.db, `SELECT id,name,business_type,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold,version,created_at,updated_at FROM stores WHERE id=$1`, storeID)
	if e != nil || len(rows) == 0 {
		if e == nil {
			e = pgx.ErrNoRows
		}
		return nil, e
	}
	return rows[0], nil
}
func (r *Repository) UpdateStore(ctx context.Context, storeID string, in StoreInput) (map[string]any, error) {
	rows, e := maps(ctx, r.db, `UPDATE stores SET name=$2,business_type=$3,address=$4,phone=$5,timezone=$6,receipt_footer=$7,allow_negative_stock=$8,require_debt_approval=$9,discount_approval_threshold_bps=$10,debt_approval_threshold=$11 WHERE id=$1 AND version=$12 RETURNING id,name,business_type,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold,version,updated_at`, storeID, in.Name, in.BusinessType, in.Address, in.Phone, in.Timezone, in.ReceiptFooter, in.AllowNegativeStock, in.RequireDebtApproval, in.DiscountApprovalThresholdBPS, in.DebtApprovalThreshold, in.Version)
	if e != nil || len(rows) == 0 {
		if e == nil {
			e = pgx.ErrNoRows
		}
		return nil, e
	}
	return rows[0], nil
}
func (r *Repository) RevokeDevice(ctx context.Context, storeID, id string) error {
	tag, e := r.db.Exec(ctx, `UPDATE devices SET status='revoked' WHERE id=$1 AND store_id=$2 AND status='active'`, id, storeID)
	if e == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if e == nil {
		_, _ = r.db.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE device_id=$1 AND revoked_at IS NULL`, id)
	}
	return e
}
func (r *Repository) Audit(ctx context.Context, storeID, objectType string, from, to time.Time, limit, offset int) ([]map[string]any, error) {
	return maps(ctx, r.db, `SELECT id,actor_id,device_id,action,object_type,object_id,before_data,after_data,reason,request_id,occurred_at FROM audit_logs WHERE store_id=$1 AND ($2='' OR object_type=$2) AND occurred_at>=$3 AND occurred_at<$4 ORDER BY occurred_at DESC LIMIT $5 OFFSET $6`, storeID, objectType, from, to, limit, offset)
}

type rowQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func maps(ctx context.Context, db rowQuerier, sql string, args ...any) ([]map[string]any, error) {
	rows, e := db.Query(ctx, sql, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	fd := rows.FieldDescriptions()
	out := []map[string]any{}
	for rows.Next() {
		vals, e := rows.Values()
		if e != nil {
			return nil, e
		}
		m := map[string]any{}
		for i, f := range fd {
			v := vals[i]
			if b, ok := v.([]byte); ok && json.Valid(b) {
				var decoded any
				_ = json.Unmarshal(b, &decoded)
				v = decoded
			}
			m[string(f.Name)] = v
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
