package cash

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) Open(ctx context.Context, storeID, userID, deviceID string, amount int64) (Shift, error) {
	var v Shift
	e := r.db.QueryRow(ctx, `
		INSERT INTO cash_shifts(store_id,device_id,opened_by,opening_amount)
		VALUES($1::uuid,$2::uuid,$3::uuid,$4)
		RETURNING id,store_id,device_id,opened_by,closed_by,opening_amount,
		          expected_amount,actual_amount,difference_amount,status,opened_at,closed_at`,
		storeID, deviceID, userID, amount,
	).Scan(
		&v.ID, &v.StoreID, &v.DeviceID, &v.OpenedBy, &v.ClosedBy,
		&v.OpeningAmount, &v.ExpectedAmount, &v.ActualAmount,
		&v.DifferenceAmount, &v.Status, &v.OpenedAt, &v.ClosedAt,
	)
	return v, e
}

func (r *Repository) Current(ctx context.Context, storeID, deviceID string) (Shift, error) {
	var v Shift
	e := r.db.QueryRow(ctx, `
		SELECT id,store_id,device_id,opened_by,closed_by,opening_amount,
		       expected_amount,actual_amount,difference_amount,status,opened_at,closed_at
		FROM cash_shifts
		WHERE store_id=$1::uuid AND device_id=$2::uuid AND status='open'`,
		storeID, deviceID,
	).Scan(
		&v.ID, &v.StoreID, &v.DeviceID, &v.OpenedBy, &v.ClosedBy,
		&v.OpeningAmount, &v.ExpectedAmount, &v.ActualAmount,
		&v.DifferenceAmount, &v.Status, &v.OpenedAt, &v.ClosedAt,
	)
	return v, e
}

func (r *Repository) Close(ctx context.Context, storeID, userID, deviceID, shiftID string, actual int64) (Shift, error) {
	tx, e := r.db.BeginTx(ctx, pgx.TxOptions{})
	if e != nil {
		return Shift{}, e
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var v Shift
	e = tx.QueryRow(ctx, `
		SELECT id,store_id,device_id,opened_by,closed_by,opening_amount,
		       expected_amount,actual_amount,difference_amount,status,opened_at,closed_at
		FROM cash_shifts
		WHERE id=$1::uuid AND store_id=$2::uuid AND device_id=$3::uuid AND status='open'
		FOR UPDATE`,
		shiftID, storeID, deviceID,
	).Scan(
		&v.ID, &v.StoreID, &v.DeviceID, &v.OpenedBy, &v.ClosedBy,
		&v.OpeningAmount, &v.ExpectedAmount, &v.ActualAmount,
		&v.DifferenceAmount, &v.Status, &v.OpenedAt, &v.ClosedAt,
	)
	if e != nil {
		return Shift{}, e
	}

	var paymentNet, movementNet int64
	if e = tx.QueryRow(ctx, `
		SELECT COALESCE(sum(CASE WHEN direction='in' THEN amount ELSE -amount END),0)::bigint
		FROM payments
		WHERE shift_id=$1::uuid AND method='cash'`, shiftID,
	).Scan(&paymentNet); e != nil {
		return Shift{}, e
	}
	if e = tx.QueryRow(ctx, `
		SELECT COALESCE(sum(CASE WHEN direction='in' THEN amount ELSE -amount END),0)::bigint
		FROM cash_movements
		WHERE shift_id=$1::uuid AND fund_source='cashier'`, shiftID,
	).Scan(&movementNet); e != nil {
		return Shift{}, e
	}

	expected := v.OpeningAmount + paymentNet + movementNet
	difference := actual - expected
	e = tx.QueryRow(ctx, `
		UPDATE cash_shifts
		SET closed_by=$2::uuid,expected_amount=$3,actual_amount=$4,difference_amount=$5,
		    status='closed',closed_at=now()
		WHERE id=$1::uuid
		RETURNING closed_by,expected_amount,actual_amount,difference_amount,status,closed_at`,
		shiftID, userID, expected, actual, difference,
	).Scan(&v.ClosedBy, &v.ExpectedAmount, &v.ActualAmount, &v.DifferenceAmount, &v.Status, &v.ClosedAt)
	if e != nil {
		return Shift{}, e
	}
	if e = tx.Commit(ctx); e != nil {
		return Shift{}, e
	}
	return v, nil
}

func (r *Repository) AddMovement(ctx context.Context, storeID, userID string, in MovementInput) (Movement, error) {
	if in.FundSource == "" {
		in.FundSource = "cashier"
	}

	shiftID := ""
	if in.ShiftID != nil {
		shiftID = *in.ShiftID
	}
	if in.FundSource == "cashier" && shiftID == "" {
		return Movement{}, ErrShiftRequired
	}

	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Movement{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// A cashier cash movement must belong to an open shift from the same store.
	// The explicit validation avoids ambiguous INSERT ... SELECT failures and
	// prevents a race with shift closing by holding a row lock until commit.
	if shiftID != "" {
		var validatedShiftID string
		err = tx.QueryRow(ctx, `
			SELECT id::text
			FROM cash_shifts
			WHERE id=$1::uuid AND store_id=$2::uuid
			  AND ($3 <> 'cashier' OR status='open')
			FOR SHARE`, shiftID, storeID, in.FundSource,
		).Scan(&validatedShiftID)
		if errors.Is(err, pgx.ErrNoRows) {
			return Movement{}, ErrShiftNotOpen
		}
		if err != nil {
			return Movement{}, err
		}
		shiftID = validatedShiftID
	}

	var v Movement
	err = tx.QueryRow(ctx, `
		INSERT INTO cash_movements(
			store_id,shift_id,movement_type,fund_source,direction,
			amount,category,notes,created_by
		)
		VALUES(
			$1::uuid,NULLIF($2,'')::uuid,$3,$4,$5,$6,$7,$8,$9::uuid
		)
		RETURNING id,shift_id,movement_type,fund_source,direction,
		          amount,category,notes,created_by,created_at`,
		storeID, shiftID, in.MovementType, in.FundSource, in.Direction,
		in.Amount, in.Category, in.Notes, userID,
	).Scan(
		&v.ID, &v.ShiftID, &v.MovementType, &v.FundSource, &v.Direction,
		&v.Amount, &v.Category, &v.Notes, &v.CreatedBy, &v.CreatedAt,
	)
	if err != nil {
		return Movement{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Movement{}, err
	}
	return v, nil
}
