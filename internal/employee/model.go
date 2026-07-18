package employee

import "time"

const (
	SalaryTypeMonthly = "monthly"
	SalaryTypeDaily   = "daily"
	SalaryTypeHourly  = "hourly"
)

type Employee struct {
	ID            string    `json:"id"`
	StoreID       string    `json:"store_id"`
	UserID        *string   `json:"user_id"`
	UserUsername  *string   `json:"user_username,omitempty"`
	UserFullName  *string   `json:"user_full_name,omitempty"`
	UserRole      *string   `json:"user_role,omitempty"`
	UserStatus    *string   `json:"user_status,omitempty"`
	EmployeeCode  string    `json:"employee_code"`
	FullName      string    `json:"full_name"`
	Position      string    `json:"position"`
	Phone         string    `json:"phone"`
	HireDate      time.Time `json:"hire_date"`
	SalaryType    string    `json:"salary_type"`
	SalaryRate    int64     `json:"salary_rate"`
	MonthlySalary int64     `json:"monthly_salary"` // kompatibilitas klien lama
	Status        string    `json:"status"`
	Version       int64     `json:"version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type EmployeeInput struct {
	UserID        *string
	Position      string
	Phone         string
	HireDate      time.Time
	SalaryType    string
	SalaryRate    int64
	MonthlySalary int64
	Status        string
	Version       int64
}

type SalaryPayment struct {
	ID                string    `json:"id"`
	EmployeeID        string    `json:"employee_id"`
	EmployeeName      string    `json:"employee_name"`
	Period            time.Time `json:"period"`
	PeriodStart       time.Time `json:"period_start"`
	PeriodEnd         time.Time `json:"period_end"`
	SalaryType        string    `json:"salary_type"`
	UnitRate          int64     `json:"unit_rate"`
	WorkQuantityMilli int64     `json:"work_quantity_milli"`
	BaseSalary        int64     `json:"base_salary"`
	Bonus             int64     `json:"bonus"`
	Deductions        int64     `json:"deductions"`
	NetSalary         int64     `json:"net_salary"`
	PaidOn            time.Time `json:"paid_on"`
	PaymentMethod     string    `json:"payment_method"`
	Notes             string    `json:"notes"`
	CreatedBy         string    `json:"created_by"`
	CreatedAt         time.Time `json:"created_at"`
}

type SalaryInput struct {
	ShiftID           *string
	Period            time.Time
	PeriodStart       time.Time
	PeriodEnd         time.Time
	SalaryType        string
	UnitRate          int64
	WorkQuantityMilli int64
	BaseSalary        int64
	Bonus             int64
	Deductions        int64
	NetSalary         int64
	PaidOn            time.Time
	PaymentMethod     string
	Notes             string
}
