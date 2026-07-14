package employee

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pos/backend/internal/platform/audit"
	"github.com/pos/backend/internal/platform/httpx"
)

type Handler struct {
	repo  *Repository
	audit *audit.Logger
}

func NewHandler(repo *Repository, auditLog *audit.Logger) *Handler {
	return &Handler{repo: repo, audit: auditLog}
}

type employeeRequest struct {
	UserID        *string `json:"user_id" binding:"omitempty,uuid"`
	EmployeeCode  string  `json:"employee_code" binding:"required,max=32"`
	FullName      string  `json:"full_name" binding:"required,max=150"`
	Position      string  `json:"position" binding:"required,max=100"`
	Phone         string  `json:"phone" binding:"max=32"`
	HireDate      string  `json:"hire_date" binding:"required"`
	MonthlySalary int64   `json:"monthly_salary" binding:"gte=0"`
	Status        string  `json:"status" binding:"required,oneof=active inactive"`
	Version       int64   `json:"version"`
}

func (h *Handler) List(c *gin.Context) {
	values, err := h.repo.List(c, c.GetString("store_id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, values)
}

func (h *Handler) Create(c *gin.Context) {
	input, ok := bindEmployee(c, false)
	if !ok {
		return
	}
	value, err := h.repo.Create(c, c.GetString("store_id"), input)
	if errors.Is(err, ErrEmployeeExists) {
		httpx.Fail(c, http.StatusConflict, "employee_exists", "kode karyawan atau akun pengguna sudah digunakan")
		return
	}
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.create", value.ID, nil, value)
	httpx.Created(c, value)
}

func (h *Handler) Update(c *gin.Context) {
	input, ok := bindEmployee(c, true)
	if !ok {
		return
	}
	value, err := h.repo.Update(c, c.GetString("store_id"), c.Param("id"), input)
	if errors.Is(err, ErrEmployeeExists) {
		httpx.Fail(c, http.StatusConflict, "employee_exists", "kode karyawan atau akun pengguna sudah digunakan")
		return
	}
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.update", value.ID, nil, value)
	httpx.OK(c, value)
}

func (h *Handler) Delete(c *gin.Context) {
	before, err := h.repo.Get(c, c.GetString("store_id"), c.Param("id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	if err = h.repo.Delete(c, c.GetString("store_id"), c.Param("id")); err != nil {
		if errors.Is(err, ErrEmployeeInUse) {
			httpx.Fail(c, http.StatusConflict, "employee_in_use", "karyawan memiliki riwayat gaji dan tidak dapat dihapus; ubah status menjadi tidak aktif")
			return
		}
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.delete", before.ID, before, nil)
	httpx.NoContent(c)
}

func bindEmployee(c *gin.Context, requireVersion bool) (EmployeeInput, bool) {
	var request employeeRequest
	if c.ShouldBindJSON(&request) != nil {
		httpx.Validation(c, map[string]string{"body": "data karyawan tidak valid"})
		return EmployeeInput{}, false
	}
	hireDate, err := time.Parse("2006-01-02", request.HireDate)
	request.EmployeeCode = strings.TrimSpace(request.EmployeeCode)
	request.FullName = strings.TrimSpace(request.FullName)
	request.Position = strings.TrimSpace(request.Position)
	if err != nil || requireVersion && request.Version < 1 || request.EmployeeCode == "" || request.FullName == "" || request.Position == "" {
		httpx.Validation(c, map[string]string{"hire_date": "tanggal masuk harus valid", "version": "versi data tidak valid"})
		return EmployeeInput{}, false
	}
	return EmployeeInput{
		UserID: request.UserID, EmployeeCode: strings.TrimSpace(request.EmployeeCode), FullName: strings.TrimSpace(request.FullName),
		Position: strings.TrimSpace(request.Position), Phone: strings.TrimSpace(request.Phone), HireDate: hireDate,
		MonthlySalary: request.MonthlySalary, Status: request.Status, Version: request.Version,
	}, true
}

func (h *Handler) Salaries(c *gin.Context) {
	values, err := h.repo.Salaries(c, c.GetString("store_id"), c.Param("id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, values)
}

func (h *Handler) CreateSalary(c *gin.Context) {
	var request struct {
		Period        string `json:"period" binding:"required"`
		BaseSalary    int64  `json:"base_salary" binding:"gte=0"`
		Bonus         int64  `json:"bonus" binding:"gte=0"`
		Deductions    int64  `json:"deductions" binding:"gte=0"`
		PaidOn        string `json:"paid_on" binding:"required"`
		PaymentMethod string `json:"payment_method" binding:"required,oneof=cash transfer other"`
		Notes         string `json:"notes" binding:"max=500"`
	}
	if c.ShouldBindJSON(&request) != nil {
		httpx.Validation(c, map[string]string{"body": "pembayaran gaji tidak valid"})
		return
	}
	period, periodErr := time.Parse("2006-01", request.Period)
	paidOn, paidErr := time.Parse("2006-01-02", request.PaidOn)
	netSalary := request.BaseSalary + request.Bonus - request.Deductions
	if periodErr != nil || paidErr != nil || netSalary < 0 {
		httpx.Validation(c, map[string]string{"period": "periode harus valid", "paid_on": "tanggal bayar harus valid", "deductions": "potongan tidak boleh melebihi gaji dan bonus"})
		return
	}
	value, err := h.repo.CreateSalary(c, c.GetString("store_id"), c.Param("id"), c.GetString("user_id"), SalaryInput{
		Period: period, BaseSalary: request.BaseSalary, Bonus: request.Bonus, Deductions: request.Deductions,
		NetSalary: netSalary, PaidOn: paidOn, PaymentMethod: request.PaymentMethod, Notes: strings.TrimSpace(request.Notes),
	})
	if errors.Is(err, ErrSalaryPeriodExists) {
		httpx.Fail(c, http.StatusConflict, "salary_period_exists", "gaji untuk periode ini sudah dicatat")
		return
	}
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.salary.create", value.ID, nil, value)
	httpx.Created(c, value)
}

func (h *Handler) DeleteSalary(c *gin.Context) {
	if err := h.repo.DeleteSalary(c, c.GetString("store_id"), c.Param("id"), c.Param("salary_id")); err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.salary.delete", c.Param("salary_id"), nil, nil)
	httpx.NoContent(c)
}

func (h *Handler) log(c *gin.Context, action, id string, before, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "employee", id, before, after, "", c.GetString("request_id"))
}
