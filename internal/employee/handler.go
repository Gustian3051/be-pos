package employee

import (
	"errors"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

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
	UserID        *string `json:"user_id"`
	Position      string  `json:"position"`
	Phone         string  `json:"phone"`
	HireDate      string  `json:"hire_date"`
	SalaryType    string  `json:"salary_type"`
	SalaryRate    int64   `json:"salary_rate"`
	MonthlySalary int64   `json:"monthly_salary"`
	Status        string  `json:"status"`
	Version       int64   `json:"version"`
	// keepNoAccount: data lama tanpa akun tetap bisa diubah.
	keepNoAccount bool
}

func (h *Handler) List(c *gin.Context) {
	page := httpx.Pagination(c)
	values, err := h.repo.List(c, c.GetString("store_id"), c.Query("q"), page.Limit+1, page.Offset)
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OKPage(c, values, page)
}

func (h *Handler) Create(c *gin.Context) {
	input, ok := bindEmployee(c, false)
	if !ok {
		return
	}
	value, err := h.repo.Create(c, c.GetString("store_id"), input)
	if err != nil {
		if handleEmployeeWriteError(c, err) {
			return
		}
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.create", value.ID, nil, value)
	httpx.Created(c, value)
}

func (h *Handler) Update(c *gin.Context) {
	before, _ := h.repo.Get(c, c.GetString("store_id"), c.Param("id"))
	input, ok := h.bindEmployeeUpdate(c)
	if !ok {
		return
	}
	value, err := h.repo.Update(c, c.GetString("store_id"), c.Param("id"), input)
	if err != nil {
		if handleEmployeeWriteError(c, err) {
			return
		}
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.update", value.ID, before, value)
	httpx.OK(c, value)
}

func handleEmployeeWriteError(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, ErrEmployeeExists):
		httpx.Fail(c, http.StatusConflict, "employee_code_generation_failed", "kode karyawan otomatis gagal dibuat; silakan coba kembali")
	case errors.Is(err, ErrUserRequired):
		httpx.Fail(c, http.StatusUnprocessableEntity, "user_required", "buat akun karyawan di Administrasi terlebih dahulu, lalu pilih akun tersebut")
	case errors.Is(err, ErrOwnerAccountNotAllowed):
		httpx.Fail(c, http.StatusConflict, "owner_account_not_allowed", "akun pemilik tidak dapat dijadikan akun karyawan; buat akun pengguna khusus karyawan")
	case errors.Is(err, ErrInvalidUser):
		httpx.Fail(c, http.StatusUnprocessableEntity, "invalid_user", "akun karyawan tidak ditemukan pada toko ini")
	case errors.Is(err, ErrInactiveUser):
		httpx.Fail(c, http.StatusConflict, "inactive_user", "akun karyawan sedang tidak aktif; aktifkan akun terlebih dahulu")
	case errors.Is(err, ErrUserAlreadyLinked):
		httpx.Fail(c, http.StatusConflict, "user_already_linked", "akun tersebut sudah terhubung dengan data karyawan lain")
	case errors.Is(err, ErrEmployeeVersionConflict):
		httpx.Fail(c, http.StatusConflict, "employee_version_conflict", "data karyawan sudah berubah; muat ulang halaman sebelum menyimpan kembali")
	default:
		return false
	}
	return true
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
	if err := c.ShouldBindJSON(&request); err != nil {
		httpx.Validation(c, map[string]string{"body": "format JSON atau tipe data karyawan tidak valid"})
		return EmployeeInput{}, false
	}
	return validated(c, request, requireVersion)
}

func validated(c *gin.Context, request employeeRequest, requireVersion bool) (EmployeeInput, bool) {
	input, fields := validateEmployeeRequest(request, requireVersion)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return EmployeeInput{}, false
	}
	return input, true
}

// bindEmployeeUpdate mempertahankan field yang tidak dikirim.
func (h *Handler) bindEmployeeUpdate(c *gin.Context) (EmployeeInput, bool) {
	current, err := h.repo.Get(c, c.GetString("store_id"), c.Param("id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return EmployeeInput{}, false
	}
	stored, err := h.repo.EditableFields(c, c.GetString("store_id"), current.ID)
	if err != nil {
		httpx.DatabaseError(c, err)
		return EmployeeInput{}, false
	}
	request := stored
	sent, err := httpx.BindMerged(c, &request)
	if err != nil {
		httpx.Validation(c, map[string]string{"body": "format JSON atau tipe data karyawan tidak valid"})
		return EmployeeInput{}, false
	}
	if sent["monthly_salary"] && !sent["salary_rate"] {
		request.SalaryRate = request.MonthlySalary
	}
	// monthly_salary hanya alias lama; nilai akhirnya diturunkan dari tarif.
	request.MonthlySalary = 0
	request.keepNoAccount = stored.UserID == nil && !sent["user_id"]
	return validated(c, request, true)
}

func validateEmployeeRequest(request employeeRequest, requireVersion bool) (EmployeeInput, map[string]string) {
	request.Position = strings.TrimSpace(request.Position)
	request.Phone = strings.TrimSpace(request.Phone)
	request.HireDate = strings.TrimSpace(request.HireDate)
	request.SalaryType = strings.ToLower(strings.TrimSpace(request.SalaryType))
	request.Status = strings.ToLower(strings.TrimSpace(request.Status))

	fields := make(map[string]string)
	if request.UserID == nil || strings.TrimSpace(*request.UserID) == "" {
		if !request.keepNoAccount {
			fields["user_id"] = "akun karyawan wajib dipilih; buat akun di Administrasi terlebih dahulu"
		}
		request.UserID = nil
	} else {
		value := strings.TrimSpace(*request.UserID)
		if _, err := uuid.Parse(value); err != nil {
			fields["user_id"] = "akun karyawan tidak valid"
		} else {
			request.UserID = &value
		}
	}
	if request.Position == "" {
		fields["position"] = "jabatan wajib diisi"
	} else if utf8.RuneCountInString(request.Position) > 100 {
		fields["position"] = "jabatan maksimal 100 karakter"
	}
	if utf8.RuneCountInString(request.Phone) > 32 {
		fields["phone"] = "nomor telepon maksimal 32 karakter"
	}
	hireDate, err := time.Parse("2006-01-02", request.HireDate)
	if err != nil {
		fields["hire_date"] = "tanggal masuk harus berformat YYYY-MM-DD"
	}
	if request.SalaryType == "" {
		request.SalaryType = SalaryTypeMonthly
	}
	if request.SalaryType != SalaryTypeMonthly && request.SalaryType != SalaryTypeDaily && request.SalaryType != SalaryTypeHourly {
		fields["salary_type"] = "jenis gaji harus bulanan, harian, atau per jam"
	}
	if request.MonthlySalary < 0 {
		fields["monthly_salary"] = "gaji bulanan tidak boleh negatif"
	}
	if request.SalaryRate == 0 && request.MonthlySalary > 0 {
		request.SalaryRate = request.MonthlySalary
	}
	if request.SalaryRate < 0 {
		fields["salary_rate"] = "tarif gaji tidak boleh negatif"
	}
	if request.Status == "" && !requireVersion {
		request.Status = "active"
	}
	if request.Status != "active" && request.Status != "inactive" {
		fields["status"] = "status harus active atau inactive"
	}
	if requireVersion && request.Version < 1 {
		fields["version"] = "versi data tidak valid; muat ulang data karyawan"
	}
	if len(fields) > 0 {
		return EmployeeInput{}, fields
	}
	monthlySalary := int64(0)
	if request.SalaryType == SalaryTypeMonthly {
		monthlySalary = request.SalaryRate
	}
	return EmployeeInput{
		UserID: request.UserID, Position: request.Position, Phone: request.Phone,
		HireDate: hireDate, SalaryType: request.SalaryType, SalaryRate: request.SalaryRate,
		MonthlySalary: monthlySalary, Status: request.Status, Version: request.Version,
	}, nil
}

func (h *Handler) Salaries(c *gin.Context) {
	values, err := h.repo.Salaries(c, c.GetString("store_id"), c.Param("id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	httpx.OK(c, values)
}

type salaryRequest struct {
	Period            string  `json:"period"`
	PeriodStart       string  `json:"period_start"`
	PeriodEnd         string  `json:"period_end"`
	SalaryType        string  `json:"salary_type"`
	UnitRate          int64   `json:"unit_rate" binding:"gte=0"`
	WorkQuantityMilli int64   `json:"work_quantity_milli" binding:"gte=0"`
	BaseSalary        int64   `json:"base_salary" binding:"gte=0"` // kompatibilitas klien lama
	Bonus             int64   `json:"bonus" binding:"gte=0"`
	Deductions        int64   `json:"deductions" binding:"gte=0"`
	PaidOn            string  `json:"paid_on" binding:"required"`
	PaymentMethod     string  `json:"payment_method" binding:"required,oneof=cash transfer other"`
	Notes             string  `json:"notes" binding:"max=500"`
	ShiftID           *string `json:"shift_id"`
}

func (h *Handler) CreateSalary(c *gin.Context) {
	var request salaryRequest
	if c.ShouldBindJSON(&request) != nil {
		httpx.Validation(c, map[string]string{"body": "pembayaran gaji tidak valid"})
		return
	}
	employeeValue, err := h.repo.Get(c, c.GetString("store_id"), c.Param("id"))
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	input, fields := normalizeSalaryRequest(request, employeeValue)
	if len(fields) > 0 {
		httpx.Validation(c, fields)
		return
	}
	value, err := h.repo.CreateSalary(c, c.GetString("store_id"), c.Param("id"), c.GetString("user_id"), input)
	if errors.Is(err, ErrSalaryPeriodExists) {
		httpx.Fail(c, http.StatusConflict, "salary_period_exists", "gaji untuk periode atau rentang kerja ini sudah dicatat")
		return
	}
	if errors.Is(err, ErrShiftRequired) {
		httpx.Fail(c, http.StatusConflict, "shift_required", "pembayaran gaji tunai wajib memakai sif aktif")
		return
	}
	if errors.Is(err, ErrInactiveEmployee) {
		httpx.Fail(c, http.StatusConflict, "inactive_employee", "gaji hanya dapat dibayarkan kepada karyawan aktif")
		return
	}
	if errors.Is(err, ErrSalaryConfigurationChanged) {
		httpx.Fail(c, http.StatusConflict, "salary_configuration_changed", "sistem atau tarif gaji karyawan sudah berubah; muat ulang halaman sebelum membayar")
		return
	}
	if err != nil {
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.salary.create", value.ID, nil, value)
	httpx.Created(c, value)
}

func normalizeSalaryRequest(request salaryRequest, employeeValue Employee) (SalaryInput, map[string]string) {
	fields := map[string]string{}
	configuredType := strings.ToLower(strings.TrimSpace(employeeValue.SalaryType))
	if configuredType == "" {
		configuredType = SalaryTypeMonthly
	}
	salaryType := strings.ToLower(strings.TrimSpace(request.SalaryType))
	if salaryType == "" {
		salaryType = configuredType
	}
	if salaryType != SalaryTypeMonthly && salaryType != SalaryTypeDaily && salaryType != SalaryTypeHourly {
		fields["salary_type"] = "jenis gaji harus bulanan, harian, atau per jam"
	} else if salaryType != configuredType {
		fields["salary_type"] = "sistem gaji pembayaran harus sama dengan sistem gaji pada data karyawan"
	}

	configuredRate := employeeValue.SalaryRate
	if configuredRate == 0 && configuredType == SalaryTypeMonthly && employeeValue.MonthlySalary > 0 {
		configuredRate = employeeValue.MonthlySalary
	}
	unitRate := request.UnitRate
	if unitRate == 0 && request.BaseSalary > 0 && salaryType == SalaryTypeMonthly {
		// Klien lama mengirim base_salary sebagai tarif bulanan.
		unitRate = request.BaseSalary
	}
	if unitRate > 0 && unitRate != configuredRate {
		fields["unit_rate"] = "tarif pembayaran harus sesuai dengan tarif pada data karyawan"
	}
	unitRate = configuredRate
	if unitRate < 0 {
		fields["unit_rate"] = "tarif gaji tidak boleh negatif"
	}

	paidOn, paidErr := time.Parse("2006-01-02", strings.TrimSpace(request.PaidOn))
	if paidErr != nil {
		fields["paid_on"] = "tanggal pembayaran harus valid"
	}
	if request.ShiftID != nil {
		shiftID := strings.TrimSpace(*request.ShiftID)
		if shiftID == "" {
			request.ShiftID = nil
		} else if _, err := uuid.Parse(shiftID); err != nil {
			fields["shift_id"] = "sif pembayaran tidak valid"
		} else {
			request.ShiftID = &shiftID
		}
	}

	var periodStart, periodEnd time.Time
	quantityMilli := request.WorkQuantityMilli
	if salaryType == SalaryTypeMonthly {
		periodText := strings.TrimSpace(request.Period)
		if periodText == "" && len(strings.TrimSpace(request.PeriodStart)) >= 7 {
			periodText = strings.TrimSpace(request.PeriodStart)[:7]
		}
		periodValue, periodErr := time.Parse("2006-01", periodText)
		if periodErr != nil {
			fields["period"] = "periode bulanan harus valid"
		} else {
			periodStart = periodValue
			periodEnd = periodValue.AddDate(0, 1, -1)
		}
		quantityMilli = 1000
	} else {
		var startErr, endErr error
		periodStart, startErr = time.Parse("2006-01-02", strings.TrimSpace(request.PeriodStart))
		periodEnd, endErr = time.Parse("2006-01-02", strings.TrimSpace(request.PeriodEnd))
		if startErr != nil {
			fields["period_start"] = "tanggal awal periode kerja harus valid"
		}
		if endErr != nil {
			fields["period_end"] = "tanggal akhir periode kerja harus valid"
		}
		if startErr == nil && endErr == nil {
			if periodEnd.Before(periodStart) {
				fields["period_end"] = "tanggal akhir tidak boleh sebelum tanggal awal"
			} else {
				days := int64(periodEnd.Sub(periodStart).Hours()/24) + 1
				maximumQuantity := days * 1000
				if salaryType == SalaryTypeHourly {
					maximumQuantity *= 24
				}
				if quantityMilli > maximumQuantity {
					label := "jumlah hari"
					if salaryType == SalaryTypeHourly {
						label = "jumlah jam"
					}
					fields["work_quantity_milli"] = label + " melebihi rentang tanggal kerja"
				}
			}
		}
		if quantityMilli <= 0 {
			label := "jumlah hari"
			if salaryType == SalaryTypeHourly {
				label = "jumlah jam"
			}
			fields["work_quantity_milli"] = label + " harus lebih dari nol"
		}
	}
	baseSalary, baseErr := salaryBase(unitRate, quantityMilli)
	if baseErr != nil {
		fields["unit_rate"] = "tarif atau jumlah kerja terlalu besar"
	}
	if request.Bonus > math.MaxInt64-baseSalary {
		fields["bonus"] = "bonus terlalu besar"
	}
	netSalary := int64(0)
	if len(fields) == 0 {
		gross := baseSalary + request.Bonus
		if request.Deductions > gross {
			fields["deductions"] = "potongan tidak boleh melebihi gaji dan bonus"
		} else {
			netSalary = gross - request.Deductions
		}
	}
	if len(fields) > 0 {
		return SalaryInput{}, fields
	}
	period := time.Date(periodStart.Year(), periodStart.Month(), 1, 0, 0, 0, 0, time.UTC)
	return SalaryInput{
		ShiftID: request.ShiftID, Period: period, PeriodStart: periodStart, PeriodEnd: periodEnd,
		SalaryType: salaryType, UnitRate: unitRate, WorkQuantityMilli: quantityMilli,
		BaseSalary: baseSalary, Bonus: request.Bonus, Deductions: request.Deductions,
		NetSalary: netSalary, PaidOn: paidOn, PaymentMethod: request.PaymentMethod,
		Notes: strings.TrimSpace(request.Notes),
	}, nil
}

func salaryBase(rate, quantityMilli int64) (int64, error) {
	if rate < 0 || quantityMilli <= 0 {
		return 0, errors.New("invalid salary base")
	}
	value := new(big.Int).Mul(big.NewInt(rate), big.NewInt(quantityMilli))
	value.Quo(value, big.NewInt(1000))
	if !value.IsInt64() || value.Sign() < 0 {
		return 0, errors.New("salary base overflow")
	}
	return value.Int64(), nil
}

func (h *Handler) DeleteSalary(c *gin.Context) {
	if err := h.repo.DeleteSalary(c, c.GetString("store_id"), c.Param("id"), c.Param("salary_id")); err != nil {
		if errors.Is(err, ErrSalaryLocked) {
			httpx.Fail(c, http.StatusConflict, "salary_locked", "catatan pembayaran gaji tidak boleh dihapus; buat koreksi kas bila ada kesalahan")
			return
		}
		httpx.DatabaseError(c, err)
		return
	}
	h.log(c, "employee.salary.delete", c.Param("salary_id"), nil, nil)
	httpx.NoContent(c)
}

func (h *Handler) log(c *gin.Context, action, id string, before, after any) {
	h.audit.Write(c, c.GetString("store_id"), c.GetString("user_id"), c.GetString("device_id"), action, "employee", id, before, after, "", c.GetString("request_id"))
}
