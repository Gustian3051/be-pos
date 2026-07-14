package employee

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrSalaryPeriodExists = errors.New("salary period already exists")
var ErrEmployeeExists = errors.New("employee code already exists")
var ErrEmployeeInUse = errors.New("employee has salary history")

type Repository struct{ db *pgxpool.Pool }

func NewRepository(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) List(ctx context.Context, storeID string) ([]Employee, error) {
	rows, err := r.db.Query(ctx, `SELECT id,store_id,user_id,employee_code,full_name,position,phone,hire_date,monthly_salary,status,version,created_at,updated_at FROM employees WHERE store_id=$1 ORDER BY status,full_name`, storeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Employee{}
	for rows.Next() {
		var value Employee
		if err = rows.Scan(&value.ID, &value.StoreID, &value.UserID, &value.EmployeeCode, &value.FullName, &value.Position, &value.Phone, &value.HireDate, &value.MonthlySalary, &value.Status, &value.Version, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func (r *Repository) Create(ctx context.Context, storeID string, input EmployeeInput) (Employee, error) {
	var value Employee
	err := r.db.QueryRow(ctx, `INSERT INTO employees(store_id,user_id,employee_code,full_name,position,phone,hire_date,monthly_salary,status) VALUES($1,$2,upper($3),$4,$5,$6,$7,$8,$9) RETURNING id,store_id,user_id,employee_code,full_name,position,phone,hire_date,monthly_salary,status,version,created_at,updated_at`, storeID, input.UserID, input.EmployeeCode, input.FullName, input.Position, input.Phone, input.HireDate, input.MonthlySalary, input.Status).Scan(&value.ID, &value.StoreID, &value.UserID, &value.EmployeeCode, &value.FullName, &value.Position, &value.Phone, &value.HireDate, &value.MonthlySalary, &value.Status, &value.Version, &value.CreatedAt, &value.UpdatedAt)
	if uniqueViolation(err) {
		return Employee{}, ErrEmployeeExists
	}
	return value, err
}

func (r *Repository) Update(ctx context.Context, storeID, id string, input EmployeeInput) (Employee, error) {
	var value Employee
	err := r.db.QueryRow(ctx, `UPDATE employees SET user_id=$3,employee_code=upper($4),full_name=$5,position=$6,phone=$7,hire_date=$8,monthly_salary=$9,status=$10 WHERE id=$1 AND store_id=$2 AND version=$11 RETURNING id,store_id,user_id,employee_code,full_name,position,phone,hire_date,monthly_salary,status,version,created_at,updated_at`, id, storeID, input.UserID, input.EmployeeCode, input.FullName, input.Position, input.Phone, input.HireDate, input.MonthlySalary, input.Status, input.Version).Scan(&value.ID, &value.StoreID, &value.UserID, &value.EmployeeCode, &value.FullName, &value.Position, &value.Phone, &value.HireDate, &value.MonthlySalary, &value.Status, &value.Version, &value.CreatedAt, &value.UpdatedAt)
	if uniqueViolation(err) {
		return Employee{}, ErrEmployeeExists
	}
	return value, err
}

func (r *Repository) Get(ctx context.Context, storeID, id string) (Employee, error) {
	var value Employee
	err := r.db.QueryRow(ctx, `SELECT id,store_id,user_id,employee_code,full_name,position,phone,hire_date,monthly_salary,status,version,created_at,updated_at FROM employees WHERE id=$1 AND store_id=$2`, id, storeID).Scan(&value.ID, &value.StoreID, &value.UserID, &value.EmployeeCode, &value.FullName, &value.Position, &value.Phone, &value.HireDate, &value.MonthlySalary, &value.Status, &value.Version, &value.CreatedAt, &value.UpdatedAt)
	return value, err
}

func (r *Repository) Delete(ctx context.Context, storeID, id string) error {
	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var hasSalary bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM employee_salary_payments sp JOIN employees e ON e.id=sp.employee_id WHERE e.id=$1 AND e.store_id=$2)`, id, storeID).Scan(&hasSalary); err != nil {
		return err
	}
	if hasSalary {
		return ErrEmployeeInUse
	}
	tag, err := tx.Exec(ctx, `DELETE FROM employees WHERE id=$1 AND store_id=$2`, id, storeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return tx.Commit(ctx)
}

func (r *Repository) Salaries(ctx context.Context, storeID, employeeID string) ([]SalaryPayment, error) {
	rows, err := r.db.Query(ctx, `SELECT sp.id,sp.employee_id,e.full_name,sp.period,sp.base_salary,sp.bonus,sp.deductions,sp.net_salary,sp.paid_on,sp.payment_method,sp.notes,sp.created_by,sp.created_at FROM employee_salary_payments sp JOIN employees e ON e.id=sp.employee_id WHERE sp.store_id=$1 AND sp.employee_id=$2 AND e.store_id=$1 ORDER BY sp.period DESC`, storeID, employeeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SalaryPayment{}
	for rows.Next() {
		var value SalaryPayment
		if err = rows.Scan(&value.ID, &value.EmployeeID, &value.EmployeeName, &value.Period, &value.BaseSalary, &value.Bonus, &value.Deductions, &value.NetSalary, &value.PaidOn, &value.PaymentMethod, &value.Notes, &value.CreatedBy, &value.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}

func (r *Repository) CreateSalary(ctx context.Context, storeID, employeeID, actorID string, input SalaryInput) (SalaryPayment, error) {
	var value SalaryPayment
	err := r.db.QueryRow(ctx, `WITH inserted AS (
		INSERT INTO employee_salary_payments(store_id,employee_id,period,base_salary,bonus,deductions,net_salary,paid_on,payment_method,notes,created_by)
		SELECT $1,e.id,$3,$4,$5,$6,$7,$8,$9,$10,$11 FROM employees e WHERE e.id=$2 AND e.store_id=$1
		RETURNING id,employee_id,period,base_salary,bonus,deductions,net_salary,paid_on,payment_method,notes,created_by,created_at
	) SELECT i.id,i.employee_id,e.full_name,i.period,i.base_salary,i.bonus,i.deductions,i.net_salary,i.paid_on,i.payment_method,i.notes,i.created_by,i.created_at FROM inserted i JOIN employees e ON e.id=i.employee_id`, storeID, employeeID, input.Period, input.BaseSalary, input.Bonus, input.Deductions, input.NetSalary, input.PaidOn, input.PaymentMethod, input.Notes, actorID).Scan(&value.ID, &value.EmployeeID, &value.EmployeeName, &value.Period, &value.BaseSalary, &value.Bonus, &value.Deductions, &value.NetSalary, &value.PaidOn, &value.PaymentMethod, &value.Notes, &value.CreatedBy, &value.CreatedAt)
	if err != nil {
		if uniqueViolation(err) {
			return SalaryPayment{}, ErrSalaryPeriodExists
		}
	}
	return value, err
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (r *Repository) DeleteSalary(ctx context.Context, storeID, employeeID, salaryID string) error {
	tag, err := r.db.Exec(ctx, `DELETE FROM employee_salary_payments WHERE id=$1 AND employee_id=$2 AND store_id=$3`, salaryID, employeeID, storeID)
	if err == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return err
}
