package employee

import "time"

type Employee struct {
	ID            string    `json:"id"`
	StoreID       string    `json:"store_id"`
	UserID        *string   `json:"user_id"`
	EmployeeCode  string    `json:"employee_code"`
	FullName      string    `json:"full_name"`
	Position      string    `json:"position"`
	Phone         string    `json:"phone"`
	HireDate      time.Time `json:"hire_date"`
	MonthlySalary int64     `json:"monthly_salary"`
	Status        string    `json:"status"`
	Version       int64     `json:"version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type EmployeeInput struct {
	UserID        *string
	EmployeeCode  string
	FullName      string
	Position      string
	Phone         string
	HireDate      time.Time
	MonthlySalary int64
	Status        string
	Version       int64
}

type SalaryPayment struct {
	ID            string    `json:"id"`
	EmployeeID    string    `json:"employee_id"`
	EmployeeName  string    `json:"employee_name"`
	Period        time.Time `json:"period"`
	BaseSalary    int64     `json:"base_salary"`
	Bonus         int64     `json:"bonus"`
	Deductions    int64     `json:"deductions"`
	NetSalary     int64     `json:"net_salary"`
	PaidOn        time.Time `json:"paid_on"`
	PaymentMethod string    `json:"payment_method"`
	Notes         string    `json:"notes"`
	CreatedBy     string    `json:"created_by"`
	CreatedAt     time.Time `json:"created_at"`
}

type SalaryInput struct {
	Period        time.Time
	BaseSalary    int64
	Bonus         int64
	Deductions    int64
	NetSalary     int64
	PaidOn        time.Time
	PaymentMethod string
	Notes         string
}
