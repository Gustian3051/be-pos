package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/pos/backend/internal/platform/database"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/pos/backend/internal/business"
)

var ErrRoleNotFound = errors.New("role does not belong to store")
var ErrUsernameExists = errors.New("username already exists")
var ErrUserVersionConflict = errors.New("user version conflict")
var ErrCannotDisableSelf = errors.New("cannot disable current user")
var ErrLastOwner = errors.New("cannot remove last active owner")
var ErrLinkedEmployeeOwnerRole = errors.New("linked employee account cannot become owner")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func lockEmployeeAccountRelationTx(ctx context.Context, tx pgx.Tx, storeID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "employee-account:"+storeID)
	return err
}

const adminUserSelect = `SELECT
	u.id,u.username,u.full_name,u.status,u.version,u.last_login_at,u.created_at,
	r.id role_id,r.code role,r.name role_name,
	e.id employee_id,e.employee_code,e.full_name employee_name,e.position employee_position,
	e.status employee_status,e.salary_type,e.salary_rate
FROM users u
JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
LEFT JOIN employees e ON e.user_id=u.id AND e.store_id=u.store_id`

func (r *Repository) Roles(ctx context.Context, storeID string) ([]map[string]any, error) {
	return maps(ctx, r.db, `SELECT id,code,name,permissions FROM roles WHERE store_id=$1 ORDER BY CASE WHEN code='owner' THEN 0 ELSE 1 END,name`, storeID)
}

func (r *Repository) Users(ctx context.Context, storeID, query string, limit, offset int) ([]map[string]any, error) {
	return maps(ctx, r.db, adminUserSelect+` WHERE u.store_id=$1 AND ($2='' OR u.full_name ILIKE '%'||$2||'%' OR u.username ILIKE '%'||$2||'%' OR e.full_name ILIKE '%'||$2||'%' OR e.employee_code ILIKE '%'||$2||'%') ORDER BY CASE WHEN r.code='owner' THEN 0 ELSE 1 END,u.full_name,u.id LIMIT $3 OFFSET $4`, storeID, query, limit, offset)
}

func roleCodeTx(ctx context.Context, tx pgx.Tx, storeID, roleID string) (string, error) {
	var code string
	if err := tx.QueryRow(ctx, `SELECT code FROM roles WHERE id=$1 AND store_id=$2 FOR SHARE`, roleID, storeID).Scan(&code); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrRoleNotFound
		}
		return "", err
	}
	return code, nil
}

func userByID(ctx context.Context, db rowQuerier, storeID, userID string) (map[string]any, error) {
	rows, err := maps(ctx, db, adminUserSelect+` WHERE u.id=$1 AND u.store_id=$2`, userID, storeID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, pgx.ErrNoRows
	}
	return rows[0], nil
}

func (r *Repository) CreateUser(ctx context.Context, storeID string, in UserInput) (map[string]any, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = roleCodeTx(ctx, tx, storeID, in.RoleID); err != nil {
		return nil, err
	}

	var id string
	err = tx.QueryRow(ctx, `INSERT INTO users(store_id,role_id,username,full_name,password_hash) VALUES($1,$2,lower($3),$4,$5) RETURNING id`, storeID, in.RoleID, in.Username, in.FullName, string(hash)).Scan(&id)
	if uniqueViolation(err) {
		return nil, ErrUsernameExists
	}
	if err != nil {
		return nil, err
	}
	value, err := userByID(ctx, tx, storeID, id)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return value, nil
}

func (r *Repository) UpdateUser(ctx context.Context, storeID, actorID, id string, in UserUpdate) (map[string]any, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err = lockEmployeeAccountRelationTx(ctx, tx, storeID); err != nil {
		return nil, err
	}

	var currentRoleCode, currentStatus string
	if err = tx.QueryRow(ctx, `SELECT r.code,u.status FROM users u JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id WHERE u.id=$1 AND u.store_id=$2 AND u.version=$3 FOR UPDATE OF u`, id, storeID, in.Version).Scan(&currentRoleCode, &currentStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if checkErr := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND store_id=$2)`, id, storeID).Scan(&exists); checkErr != nil {
				return nil, checkErr
			}
			if exists {
				return nil, ErrUserVersionConflict
			}
		}
		return nil, err
	}
	newRoleCode, err := roleCodeTx(ctx, tx, storeID, in.RoleID)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(id, actorID) && in.Status != "active" {
		return nil, ErrCannotDisableSelf
	}
	if currentRoleCode == "owner" && currentStatus == "active" && (newRoleCode != "owner" || in.Status != "active") {
		var otherActiveOwners int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM users u JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id WHERE u.store_id=$1 AND u.id<>$2 AND u.status='active' AND r.code='owner'`, storeID, id).Scan(&otherActiveOwners); err != nil {
			return nil, err
		}
		if otherActiveOwners == 0 {
			return nil, ErrLastOwner
		}
	}

	var linkedEmployee bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employees WHERE store_id=$1 AND user_id=$2)`, storeID, id).Scan(&linkedEmployee); err != nil {
		return nil, err
	}
	if linkedEmployee && newRoleCode == "owner" {
		return nil, ErrLinkedEmployeeOwnerRole
	}

	tag, err := tx.Exec(ctx, `UPDATE users SET role_id=$3,full_name=$4,status=$5::varchar,
		failed_login_count=CASE WHEN $5::varchar='active' AND status<>'active' THEN 0 ELSE failed_login_count END,
		locked_until=CASE WHEN $5::varchar='active' AND status<>'active' THEN NULL ELSE locked_until END
		WHERE id=$1 AND store_id=$2 AND version=$6`, id, storeID, in.RoleID, in.FullName, in.Status, in.Version)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, ErrUserVersionConflict
	}
	if linkedEmployee {
		if _, err = tx.Exec(ctx, `UPDATE employees SET full_name=$1 WHERE store_id=$2 AND user_id=$3`, in.FullName, storeID, id); err != nil {
			return nil, err
		}
	}
	if in.Status != "active" {
		if _, err = tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
			return nil, err
		}
	}
	value, err := userByID(ctx, tx, storeID, id)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return value, nil
}

func (r *Repository) ResetPassword(ctx context.Context, storeID, id, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE users SET password_hash=$3,failed_login_count=0,locked_until=NULL,session_version=session_version+1 WHERE id=$1 AND store_id=$2`, id, storeID, string(hash))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if _, err = tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) Store(ctx context.Context, storeID string) (map[string]any, error) {
	rows, err := maps(ctx, r.db, `SELECT id,name,business_type,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold,version,created_at,updated_at,CASE WHEN logo_key='' THEN '' ELSE '/api/v1/admin/store/logo?v='||md5(logo_key) END AS logo_url FROM stores WHERE id=$1`, storeID)
	if err != nil || len(rows) == 0 {
		if err == nil {
			err = pgx.ErrNoRows
		}
		return nil, err
	}
	return rows[0], nil
}

func (r *Repository) UpdateStore(ctx context.Context, storeID string, in StoreInput) (map[string]any, error) {
	profile, ok := business.ProfileFor(in.BusinessType)
	if !ok {
		return nil, errors.New("invalid business type")
	}
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var previousType string
	if err = tx.QueryRow(ctx, `SELECT business_type FROM stores WHERE id=$1 FOR UPDATE`, storeID).Scan(&previousType); err != nil {
		return nil, err
	}
	rows, err := maps(ctx, tx, `UPDATE stores SET name=$2,business_type=$3,address=$4,phone=$5,timezone=$6,receipt_footer=$7,allow_negative_stock=$8,require_debt_approval=$9,discount_approval_threshold_bps=$10,debt_approval_threshold=$11 WHERE id=$1 AND version=$12 RETURNING id,name,business_type,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold,version,updated_at,CASE WHEN logo_key='' THEN '' ELSE '/api/v1/admin/store/logo?v='||md5(logo_key) END AS logo_url`, storeID, in.Name, profile.Type, in.Address, in.Phone, in.Timezone, in.ReceiptFooter, in.AllowNegativeStock, in.RequireDebtApproval, in.DiscountApprovalThresholdBPS, in.DebtApprovalThreshold, in.Version)
	if err == nil && len(rows) == 0 {
		err = database.ErrVersionConflict
	}
	if err != nil {
		return nil, err
	}
	// Data bawaan hanya ditambahkan saat jenis usaha berganti.
	if previousType == profile.Type {
		profile.Categories, profile.Units = nil, nil
	}
	for _, category := range profile.Categories {
		if _, err = tx.Exec(ctx, `INSERT INTO categories(store_id,name) VALUES($1,$2) ON CONFLICT(store_id,name) DO NOTHING`, storeID, category); err != nil {
			return nil, err
		}
	}
	for _, unit := range profile.Units {
		if _, err = tx.Exec(ctx, `INSERT INTO units(store_id,code,name,allows_fraction) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,code) DO NOTHING`, storeID, unit.Code, unit.Name, unit.AllowsFraction); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return rows[0], nil
}

func (r *Repository) ApproveDevice(ctx context.Context, storeID, id string) error {
	tag, err := r.db.Exec(ctx, `UPDATE devices SET status='active' WHERE id=$1 AND store_id=$2 AND status='pending'`, id, storeID)
	if err == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return err
}

func (r *Repository) RevokeDevice(ctx context.Context, storeID, id string) error {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE devices SET status='revoked' WHERE id=$1 AND store_id=$2 AND status IN ('active','pending')`, id, storeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	if _, err = tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE device_id=$1 AND revoked_at IS NULL`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RestoreDevice memulihkan perangkat yang salah dicabut.
func (r *Repository) RestoreDevice(ctx context.Context, storeID, id string) error {
	tag, err := r.db.Exec(ctx, `UPDATE devices SET status='active' WHERE id=$1 AND store_id=$2 AND status='revoked'`, id, storeID)
	if err == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return err
}

func (r *Repository) Audit(ctx context.Context, storeID, objectType string, from, to time.Time, limit, offset int) ([]map[string]any, error) {
	return maps(ctx, r.db, `SELECT id,actor_id,device_id,action,object_type,object_id,before_data,after_data,reason,request_id,occurred_at FROM audit_logs WHERE store_id=$1 AND ($2='' OR object_type=$2) AND occurred_at>=$3 AND occurred_at<$4 ORDER BY occurred_at DESC LIMIT $5 OFFSET $6`, storeID, objectType, from, to, limit, offset)
}

type rowQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func maps(ctx context.Context, db rowQuerier, sql string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fd := rows.FieldDescriptions()
	out := []map[string]any{}
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return nil, err
		}
		m := map[string]any{}
		for i, f := range fd {
			m[string(f.Name)] = normalizeDatabaseValue(vals[i], f.DataTypeOID)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func normalizeDatabaseValue(value any, dataTypeOID uint32) any {
	if value == nil {
		return nil
	}

	if dataTypeOID == pgtype.UUIDOID {
		switch typed := value.(type) {
		case string:
			return typed
		case uuid.UUID:
			return typed.String()
		case [16]byte:
			return uuid.UUID(typed).String()
		case []byte:
			if id, err := uuid.FromBytes(typed); err == nil {
				return id.String()
			}
		case pgtype.UUID:
			if typed.Valid {
				return uuid.UUID(typed.Bytes).String()
			}
			return nil
		}
	}

	if bytes, ok := value.([]byte); ok && json.Valid(bytes) {
		var decoded any
		if err := json.Unmarshal(bytes, &decoded); err == nil {
			return decoded
		}
	}

	return value
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// StoreSettings mengembalikan pengaturan toko sekarang tanpa versi.
func (r *Repository) StoreSettings(ctx context.Context, storeID string) (StoreInput, error) {
	var v StoreInput
	err := r.db.QueryRow(ctx, `SELECT name,business_type,address,phone,timezone,receipt_footer,allow_negative_stock,require_debt_approval,discount_approval_threshold_bps,debt_approval_threshold FROM stores WHERE id=$1`, storeID).Scan(&v.Name, &v.BusinessType, &v.Address, &v.Phone, &v.Timezone, &v.ReceiptFooter, &v.AllowNegativeStock, &v.RequireDebtApproval, &v.DiscountApprovalThresholdBPS, &v.DebtApprovalThreshold)
	return v, err
}

// User membaca satu akun toko, dipakai untuk jejak audit.
func (r *Repository) User(ctx context.Context, storeID, id string) (any, error) {
	return userByID(ctx, r.db, storeID, id)
}
