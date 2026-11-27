package employee

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrSalaryPeriodExists = errors.New("salary period already exists")
var ErrEmployeeExists = errors.New("employee code already exists")
var ErrEmployeeInUse = errors.New("employee has salary history")
var ErrInvalidUser = errors.New("user does not belong to store")
var ErrInactiveUser = errors.New("user is not active")
var ErrUserAlreadyLinked = errors.New("user is already linked to another employee")
var ErrUserRequired = errors.New("employee user is required")
var ErrOwnerAccountNotAllowed = errors.New("owner account cannot be employee")
var ErrEmployeeVersionConflict = errors.New("employee version conflict")
var ErrInactiveEmployee = errors.New("employee is not active")
var ErrShiftRequired = errors.New("cash salary payment requires active shift")
var ErrSalaryLocked = errors.New("salary payment is audit locked")
var ErrSalaryConfigurationChanged = errors.New("salary configuration changed")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func lockEmployeeAccountRelationTx(ctx context.Context, tx pgx.Tx, storeID string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "employee-account:"+storeID)
	return err
}

type rowQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

const employeeSelect = `SELECT
	e.id,e.store_id,e.user_id,u.username,u.full_name,r.code,u.status,
	e.employee_code,e.full_name,e.position,e.phone,e.hire_date,e.salary_type,
	e.salary_rate,e.monthly_salary,e.status,e.version,e.created_at,e.updated_at
FROM employees e
LEFT JOIN users u ON u.id=e.user_id AND u.store_id=e.store_id
LEFT JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id`

func scanEmployee(row pgx.Row, value *Employee) error {
	return row.Scan(
		&value.ID, &value.StoreID, &value.UserID, &value.UserUsername, &value.UserFullName,
		&value.UserRole, &value.UserStatus, &value.EmployeeCode, &value.FullName,
		&value.Position, &value.Phone, &value.HireDate, &value.SalaryType, &value.SalaryRate,
		&value.MonthlySalary, &value.Status, &value.Version, &value.CreatedAt, &value.UpdatedAt,
	)
}

func getEmployee(ctx context.Context, db rowQueryer, storeID, id string) (Employee, error) {
	var value Employee
	err := scanEmployee(db.QueryRow(ctx, employeeSelect+` WHERE e.id=$1 AND e.store_id=$2`, id, storeID), &value)
	return value, err
}

func validateEmployeeUserTx(ctx context.Context, tx pgx.Tx, storeID string, excludedEmployeeID, currentUserID, targetUserID *string) (string, error) {
	if targetUserID == nil || strings.TrimSpace(*targetUserID) == "" {
		return "", ErrUserRequired
	}

	var status, userFullName, roleCode string
	if err := tx.QueryRow(ctx, `SELECT u.status,u.full_name,r.code
		FROM users u
		JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
		WHERE u.id=$1 AND u.store_id=$2
		FOR UPDATE OF u`, *targetUserID, storeID).Scan(&status, &userFullName, &roleCode); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrInvalidUser
		}
		return "", err
	}
	if roleCode == "owner" {
		return "", ErrOwnerAccountNotAllowed
	}

	isCurrentLink := currentUserID != nil && *currentUserID == *targetUserID
	if !isCurrentLink && status != "active" {
		return "", ErrInactiveUser
	}

	var alreadyLinked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM employees
		WHERE store_id=$1 AND user_id=$2 AND ($3::uuid IS NULL OR id<>$3::uuid)
	)`, storeID, *targetUserID, excludedEmployeeID).Scan(&alreadyLinked); err != nil {
		return "", err
	}
	if alreadyLinked {
		return "", ErrUserAlreadyLinked
	}
	return strings.TrimSpace(userFullName), nil
}

func nextEmployeeCodeTx(ctx context.Context, tx pgx.Tx, storeID string) (string, error) {
	for attempts := 0; attempts < 100; attempts++ {
		var sequence int64
		if err := tx.QueryRow(ctx, `INSERT INTO employee_code_counters(store_id,last_value)
			VALUES($1,1)
			ON CONFLICT(store_id) DO UPDATE
			SET last_value=employee_code_counters.last_value+1
			RETURNING last_value`, storeID).Scan(&sequence); err != nil {
			return "", err
		}
		code := fmt.Sprintf("KK%04d", sequence)
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employees WHERE store_id=$1 AND employee_code=$2)`, storeID, code).Scan(&exists); err != nil {
			return "", err
		}
		if !exists {
			return code, nil
		}
	}
	return "", ErrEmployeeExists
}

func requireOpenShiftTx(ctx context.Context, tx pgx.Tx, storeID string, shiftID *string) error {
	if shiftID == nil || *shiftID == "" {
		return ErrShiftRequired
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM cash_shifts WHERE id=$1 AND store_id=$2 AND status='open' FOR SHARE`, *shiftID, storeID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrShiftRequired
	}
	return err
}

func (r *Repository) List(ctx context.Context, storeID, query string, limit, offset int) ([]Employee, error) {
	rows, err := r.db.Query(ctx, employeeSelect+` WHERE e.store_id=$1 AND ($2='' OR e.full_name ILIKE '%'||$2||'%' OR e.employee_code ILIKE '%'||$2||'%' OR e.position ILIKE '%'||$2||'%' OR u.username ILIKE '%'||$2||'%') ORDER BY e.status,e.full_name,e.id LIMIT $3 OFFSET $4`, storeID, query, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Employee{}
	for rows.Next() {
		var value Employee
		if err = scanEmployee(rows, &value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func (r *Repository) Create(ctx context.Context, storeID string, input EmployeeInput) (Employee, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Employee{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockEmployeeAccountRelationTx(ctx, tx, storeID); err != nil {
		return Employee{}, err
	}

	fullName, err := validateEmployeeUserTx(ctx, tx, storeID, nil, nil, input.UserID)
	if err != nil {
		return Employee{}, err
	}
	employeeCode, err := nextEmployeeCodeTx(ctx, tx, storeID)
	if err != nil {
		return Employee{}, err
	}

	var id string
	err = tx.QueryRow(ctx, `INSERT INTO employees(store_id,user_id,employee_code,full_name,position,phone,hire_date,salary_type,salary_rate,monthly_salary,status)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING id`,
		storeID, input.UserID, employeeCode, fullName, input.Position, input.Phone,
		input.HireDate, input.SalaryType, input.SalaryRate, input.MonthlySalary, input.Status).Scan(&id)
	if uniqueViolation(err) {
		return Employee{}, ErrEmployeeExists
	}
	if err != nil {
		return Employee{}, err
	}

	value, err := getEmployee(ctx, tx, storeID, id)
	if err != nil {
		return Employee{}, err
	}
	if input.Status == "inactive" {
		if err = disableAccountTx(ctx, tx, storeID, input.UserID); err != nil {
			return Employee{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Employee{}, err
	}
	return value, nil
}

func (r *Repository) Update(ctx context.Context, storeID, id string, input EmployeeInput) (Employee, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Employee{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockEmployeeAccountRelationTx(ctx, tx, storeID); err != nil {
		return Employee{}, err
	}

	var currentUserID *string
	var currentStatus string
	if err = tx.QueryRow(ctx, `SELECT user_id,status FROM employees WHERE id=$1 AND store_id=$2 AND version=$3 FOR UPDATE`, id, storeID, input.Version).Scan(&currentUserID, &currentStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			var exists bool
			if checkErr := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employees WHERE id=$1 AND store_id=$2)`, id, storeID).Scan(&exists); checkErr != nil {
				return Employee{}, checkErr
			}
			if exists {
				return Employee{}, ErrEmployeeVersionConflict
			}
		}
		return Employee{}, err
	}
	var fullName string
	if currentUserID == nil && input.UserID == nil {
		err = tx.QueryRow(ctx, `SELECT full_name FROM employees WHERE id=$1`, id).Scan(&fullName)
	} else {
		fullName, err = validateEmployeeUserTx(ctx, tx, storeID, &id, currentUserID, input.UserID)
	}
	if err != nil {
		return Employee{}, err
	}

	tag, err := tx.Exec(ctx, `UPDATE employees SET
		user_id=$3,full_name=$4,position=$5,phone=$6,hire_date=$7,salary_type=$8,
		salary_rate=$9,monthly_salary=$10,status=$11
		WHERE id=$1 AND store_id=$2 AND version=$12`,
		id, storeID, input.UserID, fullName, input.Position, input.Phone, input.HireDate,
		input.SalaryType, input.SalaryRate, input.MonthlySalary, input.Status, input.Version)
	if uniqueViolation(err) {
		return Employee{}, ErrUserAlreadyLinked
	}
	if err != nil {
		return Employee{}, err
	}
	if tag.RowsAffected() != 1 {
		return Employee{}, ErrEmployeeVersionConflict
	}

	if input.Status == "inactive" && currentStatus != "inactive" {
		for _, account := range []*string{currentUserID, input.UserID} {
			if err = disableAccountTx(ctx, tx, storeID, account); err != nil {
				return Employee{}, err
			}
		}
	}
	value, err := getEmployee(ctx, tx, storeID, id)
	if err != nil {
		return Employee{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Employee{}, err
	}
	return value, nil
}

func (r *Repository) Get(ctx context.Context, storeID, id string) (Employee, error) {
	return getEmployee(ctx, r.db, storeID, id)
}

func (r *Repository) Delete(ctx context.Context, storeID, id string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = lockEmployeeAccountRelationTx(ctx, tx, storeID); err != nil {
		return err
	}
	var hasSalary bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employee_salary_payments sp JOIN employees e ON e.id=sp.employee_id WHERE e.id=$1 AND e.store_id=$2)`, id, storeID).Scan(&hasSalary); err != nil {
		return err
	}
	if hasSalary {
		return ErrEmployeeInUse
	}
	var userID *string
	if err = tx.QueryRow(ctx, `DELETE FROM employees WHERE id=$1 AND store_id=$2 RETURNING user_id`, id, storeID).Scan(&userID); err != nil {
		return err
	}
	if err = disableAccountTx(ctx, tx, storeID, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *Repository) Salaries(ctx context.Context, storeID, employeeID string) ([]SalaryPayment, error) {
	rows, err := r.db.Query(ctx, `SELECT sp.id,sp.employee_id,e.full_name,sp.period,sp.period_start,sp.period_end,sp.salary_type,sp.unit_rate,sp.work_quantity_milli,sp.base_salary,sp.bonus,sp.deductions,sp.net_salary,sp.paid_on,sp.payment_method,sp.notes,sp.created_by,sp.created_at FROM employee_salary_payments sp JOIN employees e ON e.id=sp.employee_id WHERE sp.store_id=$1 AND sp.employee_id=$2 AND e.store_id=$1 ORDER BY sp.period_start DESC,sp.created_at DESC`, storeID, employeeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SalaryPayment{}
	for rows.Next() {
		var value SalaryPayment
		if err = rows.Scan(
			&value.ID, &value.EmployeeID, &value.EmployeeName, &value.Period,
			&value.PeriodStart, &value.PeriodEnd, &value.SalaryType, &value.UnitRate,
			&value.WorkQuantityMilli, &value.BaseSalary, &value.Bonus, &value.Deductions,
			&value.NetSalary, &value.PaidOn, &value.PaymentMethod, &value.Notes,
			&value.CreatedBy, &value.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func (r *Repository) CreateSalary(ctx context.Context, storeID, employeeID, actorID string, input SalaryInput) (SalaryPayment, error) {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SalaryPayment{}, err
	}
	defer tx.Rollback(ctx)

	// Serialisasi pembayaran per karyawan mencegah dua permintaan bersamaan
	// mencatat periode yang sama atau rentang kerja yang saling bertumpuk.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, employeeID); err != nil {
		return SalaryPayment{}, err
	}

	var employeeName, employeeStatus, configuredSalaryType string
	var configuredSalaryRate, configuredMonthlySalary int64
	if err = tx.QueryRow(ctx, `SELECT full_name,status,salary_type,salary_rate,monthly_salary FROM employees WHERE id=$1 AND store_id=$2 FOR UPDATE`, employeeID, storeID).Scan(&employeeName, &employeeStatus, &configuredSalaryType, &configuredSalaryRate, &configuredMonthlySalary); err != nil {
		return SalaryPayment{}, err
	}
	if employeeStatus != "active" {
		return SalaryPayment{}, ErrInactiveEmployee
	}
	if configuredSalaryType == "" {
		configuredSalaryType = SalaryTypeMonthly
	}
	if configuredSalaryRate == 0 && configuredSalaryType == SalaryTypeMonthly && configuredMonthlySalary > 0 {
		configuredSalaryRate = configuredMonthlySalary
	}
	if input.SalaryType != configuredSalaryType || input.UnitRate != configuredSalaryRate {
		return SalaryPayment{}, ErrSalaryConfigurationChanged
	}
	if input.PaymentMethod == "cash" {
		if err = requireOpenShiftTx(ctx, tx, storeID, input.ShiftID); err != nil {
			return SalaryPayment{}, err
		}
	}

	var conflict bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM employee_salary_payments
		WHERE employee_id=$1
		  AND NOT(period_end < $2 OR period_start > $3)
	)`, employeeID, input.PeriodStart, input.PeriodEnd).Scan(&conflict)
	if err != nil {
		return SalaryPayment{}, err
	}
	if conflict {
		return SalaryPayment{}, ErrSalaryPeriodExists
	}

	var value SalaryPayment
	err = tx.QueryRow(ctx, `INSERT INTO employee_salary_payments(store_id,employee_id,period,period_start,period_end,salary_type,unit_rate,work_quantity_milli,base_salary,bonus,deductions,net_salary,paid_on,payment_method,notes,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING id,employee_id,$17::text,period,period_start,period_end,salary_type,unit_rate,work_quantity_milli,base_salary,bonus,deductions,net_salary,paid_on,payment_method,notes,created_by,created_at`,
		storeID, employeeID, input.Period, input.PeriodStart, input.PeriodEnd, input.SalaryType,
		input.UnitRate, input.WorkQuantityMilli, input.BaseSalary, input.Bonus, input.Deductions,
		input.NetSalary, input.PaidOn, input.PaymentMethod, input.Notes, actorID, employeeName,
	).Scan(
		&value.ID, &value.EmployeeID, &value.EmployeeName, &value.Period,
		&value.PeriodStart, &value.PeriodEnd, &value.SalaryType, &value.UnitRate,
		&value.WorkQuantityMilli, &value.BaseSalary, &value.Bonus, &value.Deductions,
		&value.NetSalary, &value.PaidOn, &value.PaymentMethod, &value.Notes,
		&value.CreatedBy, &value.CreatedAt,
	)
	if err != nil {
		if uniqueViolation(err) {
			return SalaryPayment{}, ErrSalaryPeriodExists
		}
		return SalaryPayment{}, err
	}
	if input.PaymentMethod == "cash" && input.NetSalary > 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO cash_movements(store_id,shift_id,movement_type,fund_source,direction,amount,category,notes,reference_id,created_by) VALUES($1,$2,'expense','cashier','out',$3,'Gaji',$4,$5,$6)`, storeID, input.ShiftID, input.NetSalary, "Pembayaran gaji "+value.EmployeeName, value.ID, actorID); err != nil {
			return SalaryPayment{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return SalaryPayment{}, err
	}
	return value, nil
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (r *Repository) DeleteSalary(ctx context.Context, storeID, employeeID, salaryID string) error {
	return ErrSalaryLocked
}

// EditableFields mengembalikan data karyawan yang dapat diubah, tanpa versi.
func (r *Repository) EditableFields(ctx context.Context, storeID, id string) (employeeRequest, error) {
	var v employeeRequest
	err := r.db.QueryRow(ctx, `SELECT user_id::text,position,phone,to_char(hire_date,'YYYY-MM-DD'),salary_type,salary_rate,status FROM employees WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&v.UserID, &v.Position, &v.Phone, &v.HireDate, &v.SalaryType, &v.SalaryRate, &v.Status)
	return v, err
}

// disableAccountTx menutup akses akun karyawan yang tidak lagi bekerja.
func disableAccountTx(ctx context.Context, tx pgx.Tx, storeID string, userID *string) error {
	if userID == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status='inactive' WHERE id=$1 AND store_id=$2 AND status<>'inactive'`, *userID, storeID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, *userID)
	return err
}
