package auth

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/pos/backend/internal/business"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) FindUserByUsername(ctx context.Context, username string) (User, error) {
	var user User
	var permissionsJSON []byte
	err := r.db.QueryRow(ctx, `SELECT u.id,u.store_id,u.role_id,ro.code,u.username,u.full_name,u.password_hash,u.status,ro.permissions,u.locked_until,u.session_version
		FROM users u JOIN roles ro ON ro.id=u.role_id WHERE lower(u.username)=lower($1)`, username).
		Scan(&user.ID, &user.StoreID, &user.RoleID, &user.RoleCode, &user.Username, &user.FullName, &user.PasswordHash, &user.Status, &permissionsJSON, &user.LockedUntil, &user.SessionVersion)
	if err != nil {
		return User{}, err
	}
	_ = json.Unmarshal(permissionsJSON, &user.Permissions)
	return user, nil
}

func (r *Repository) FindUserByID(ctx context.Context, id string) (User, error) {
	var user User
	var permissionsJSON []byte
	err := r.db.QueryRow(ctx, `SELECT u.id,u.store_id,u.role_id,ro.code,u.username,u.full_name,u.password_hash,u.status,ro.permissions,u.locked_until,u.session_version
		FROM users u JOIN roles ro ON ro.id=u.role_id WHERE u.id=$1`, id).
		Scan(&user.ID, &user.StoreID, &user.RoleID, &user.RoleCode, &user.Username, &user.FullName, &user.PasswordHash, &user.Status, &permissionsJSON, &user.LockedUntil, &user.SessionVersion)
	if err != nil {
		return User{}, err
	}
	_ = json.Unmarshal(permissionsJSON, &user.Permissions)
	return user, nil
}

// RegisterDevice mendaftarkan perangkat saat login. Setelah toko pernah
// mencabut perangkat, perangkat baru milik selain owner berstatus pending
// sampai disetujui, agar pencabutan tidak bisa dilewati dengan kode baru.
func (r *Repository) RegisterDevice(ctx context.Context, storeID, code, name, fingerprintHash string, isOwner bool) (string, error) {
	var id, status string
	err := r.db.QueryRow(ctx, `INSERT INTO devices(store_id,code,name,fingerprint_hash,status)
		VALUES($1,$2,$3,$4,CASE WHEN $5::boolean OR NOT EXISTS(SELECT 1 FROM devices WHERE store_id=$1 AND status='revoked') THEN 'active' ELSE 'pending' END)
		ON CONFLICT(store_id,code) DO UPDATE SET
			name=CASE WHEN devices.status='revoked' THEN devices.name ELSE EXCLUDED.name END,
			fingerprint_hash=CASE WHEN devices.status='revoked' THEN devices.fingerprint_hash ELSE EXCLUDED.fingerprint_hash END,
			status=CASE WHEN devices.status='pending' AND $5::boolean THEN 'active' ELSE devices.status END
		RETURNING id,status`, storeID, code, name, fingerprintHash, isOwner).Scan(&id, &status)
	if err != nil {
		return "", err
	}
	switch status {
	case "revoked":
		return "", ErrDeviceRevoked
	case "pending":
		return "", ErrDevicePending
	}
	return id, nil
}

func (r *Repository) SaveRefresh(ctx context.Context, userID, deviceID, hash string, expires time.Time) error {
	_, err := r.db.Exec(ctx, `INSERT INTO refresh_tokens(user_id,device_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, userID, deviceID, hash, expires)
	return err
}

func (r *Repository) RotateRefresh(ctx context.Context, hash, newHash string, newExpiry time.Time) (User, string, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return User{}, "", err
	}
	defer tx.Rollback(ctx)
	var userID, deviceID string
	err = tx.QueryRow(ctx, `UPDATE refresh_tokens SET revoked_at=now(),rotated_at=now() WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now() RETURNING user_id,device_id`, hash).Scan(&userID, &deviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Token yang sudah dirotasi dipakai lagi: anggap bocor dan cabut semua
		// token perangkat itu. Pencabutan karena logout atau reset tidak dihitung,
		// begitu juga kiriman ganda dalam masa tenggang singkat.
		_ = tx.Rollback(ctx)
		if _, revokeErr := r.db.Exec(ctx, `UPDATE refresh_tokens t SET revoked_at=now() FROM refresh_tokens used
			WHERE used.token_hash=$1 AND used.rotated_at<now()-interval '10 seconds' AND t.user_id=used.user_id AND t.device_id=used.device_id AND t.revoked_at IS NULL`, hash); revokeErr != nil {
			return User{}, "", revokeErr
		}
		return User{}, "", err
	}
	if err != nil {
		return User{}, "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO refresh_tokens(user_id,device_id,token_hash,expires_at) VALUES($1,$2,$3,$4)`, userID, deviceID, newHash, newExpiry); err != nil {
		return User{}, "", err
	}
	var user User
	var permissionsJSON []byte
	err = tx.QueryRow(ctx, `SELECT u.id,u.store_id,u.role_id,ro.code,u.username,u.full_name,u.password_hash,u.status,ro.permissions,u.locked_until,u.session_version FROM users u JOIN roles ro ON ro.id=u.role_id WHERE u.id=$1 AND u.status='active'`, userID).
		Scan(&user.ID, &user.StoreID, &user.RoleID, &user.RoleCode, &user.Username, &user.FullName, &user.PasswordHash, &user.Status, &permissionsJSON, &user.LockedUntil, &user.SessionVersion)
	if err != nil {
		return User{}, "", err
	}
	_ = json.Unmarshal(permissionsJSON, &user.Permissions)
	if err = tx.Commit(ctx); err != nil {
		return User{}, "", err
	}
	return user, deviceID, nil
}

func (r *Repository) RevokeRefresh(ctx context.Context, hash string) error {
	_, err := r.db.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE token_hash=$1 AND revoked_at IS NULL`, hash)
	return err
}
func (r *Repository) RecordLoginSuccess(ctx context.Context, userID string) {
	_, _ = r.db.Exec(ctx, `UPDATE users SET failed_login_count=0,locked_until=NULL,last_login_at=now() WHERE id=$1`, userID)
}
func (r *Repository) RecordLoginFailure(ctx context.Context, userID string) {
	_, _ = r.db.Exec(ctx, `UPDATE users SET
		failed_login_count=CASE WHEN locked_until<=now() THEN 1 ELSE failed_login_count+1 END,
		locked_until=CASE WHEN locked_until<=now() THEN NULL WHEN failed_login_count+1>=5 THEN now()+interval '15 minutes' ELSE locked_until END
		WHERE id=$1`, userID)
}

func (r *Repository) RegisterStoreOwner(ctx context.Context, storeName, businessType, username, fullName, passwordHash string) (User, error) {
	tx, err := r.db.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)

	profile, ok := business.ProfileFor(businessType)
	if !ok {
		return User{}, errors.New("invalid business type")
	}

	var storeID string
	if err = tx.QueryRow(ctx, `INSERT INTO stores(name,business_type) VALUES($1,$2) RETURNING id`, storeName, profile.Type).Scan(&storeID); err != nil {
		return User{}, err
	}

	if _, err = tx.Exec(ctx, `INSERT INTO roles(store_id,code,name,permissions) VALUES
		($1,'owner','Pemilik','["*"]'::jsonb),
		($1,'cashier','Kasir','["sale.read","sale.create","customer.read","debt.read","debt.pay","shift.manage"]'::jsonb),
		($1,'stock_admin','Admin Stok','["product.manage","inventory.manage","purchase.manage","supplier.manage","report.operational"]'::jsonb),
		($1,'supervisor','Supervisor','["sale.*","customer.read","debt.*","shift.*","cash.manage","report.operational","report.financial","approval.*"]'::jsonb)`, storeID); err != nil {
		return User{}, err
	}

	for _, category := range profile.Categories {
		if _, err = tx.Exec(ctx, `INSERT INTO categories(store_id,name) VALUES($1,$2) ON CONFLICT(store_id,name) DO NOTHING`, storeID, category); err != nil {
			return User{}, err
		}
	}

	for _, unit := range profile.Units {
		if _, err = tx.Exec(ctx, `INSERT INTO units(store_id,code,name,allows_fraction) VALUES($1,$2,$3,$4) ON CONFLICT(store_id,code) DO NOTHING`, storeID, unit.Code, unit.Name, unit.AllowsFraction); err != nil {
			return User{}, err
		}
	}

	var roleID string
	if err = tx.QueryRow(ctx, `SELECT id FROM roles WHERE store_id=$1 AND code='owner'`, storeID).Scan(&roleID); err != nil {
		return User{}, err
	}

	var userID string
	if err = tx.QueryRow(ctx, `INSERT INTO users(store_id,role_id,username,full_name,password_hash)
		VALUES($1,$2,$3,$4,$5) RETURNING id`, storeID, roleID, username, fullName, passwordHash).Scan(&userID); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return User{}, ErrUsernameTaken
		}
		return User{}, err
	}

	if err = tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return r.FindUserByID(ctx, userID)
}
