package employee

import (
	"testing"
	"time"
)

func TestValidateEmployeeRequestNormalizesCreatePayload(t *testing.T) {
	userID := " 123e4567-e89b-12d3-a456-426614174000 "
	input, fields := validateEmployeeRequest(employeeRequest{
		UserID:        &userID,
		Position:      "  Kasir  ",
		Phone:         "  08123456789  ",
		HireDate:      "2026-07-14",
		MonthlySalary: 3_000_000,
	}, false)

	if len(fields) != 0 {
		t.Fatalf("expected valid request, got fields: %#v", fields)
	}
	if input.UserID == nil || *input.UserID != "123e4567-e89b-12d3-a456-426614174000" {
		t.Fatalf("unexpected normalized user id: %#v", input.UserID)
	}
	if input.Status != "active" {
		t.Fatalf("expected default active status, got %q", input.Status)
	}
	if input.Position != "Kasir" || input.Phone != "08123456789" {
		t.Fatalf("request was not normalized: %#v", input)
	}
	if input.SalaryType != SalaryTypeMonthly || input.SalaryRate != 3_000_000 {
		t.Fatalf("unexpected salary normalization: %#v", input)
	}
	if !input.HireDate.Equal(time.Date(2026, 7, 14, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected hire date: %v", input.HireDate)
	}
}

func TestValidateEmployeeRequestRequiresAccount(t *testing.T) {
	_, fields := validateEmployeeRequest(employeeRequest{
		Position:   "Kasir",
		HireDate:   "2026-07-14",
		SalaryRate: 100_000,
	}, false)

	if fields["user_id"] == "" {
		t.Fatalf("expected account requirement, got %#v", fields)
	}
}

func TestValidateEmployeeRequestReturnsSpecificFields(t *testing.T) {
	invalidUserID := "not-a-uuid"
	_, fields := validateEmployeeRequest(employeeRequest{
		UserID:        &invalidUserID,
		Position:      "",
		Phone:         "123456789012345678901234567890123",
		HireDate:      "14/07/2026",
		MonthlySalary: -1,
		Status:        "unknown",
	}, false)

	expected := []string{"user_id", "position", "phone", "hire_date", "monthly_salary", "status"}
	for _, field := range expected {
		if fields[field] == "" {
			t.Errorf("expected validation message for %s, got %#v", field, fields)
		}
	}
}

func TestValidateEmployeeRequestRequiresVersionOnUpdate(t *testing.T) {
	userID := "123e4567-e89b-12d3-a456-426614174000"
	_, fields := validateEmployeeRequest(employeeRequest{
		UserID:        &userID,
		Position:      "Kasir",
		HireDate:      "2026-07-14",
		MonthlySalary: 3_000_000,
		Status:        "active",
	}, true)

	if fields["version"] == "" {
		t.Fatalf("expected version validation, got %#v", fields)
	}
}

func TestNormalizeSalaryRequestCalculatesDailySalary(t *testing.T) {
	input, fields := normalizeSalaryRequest(salaryRequest{
		SalaryType:        SalaryTypeDaily,
		PeriodStart:       "2026-07-01",
		PeriodEnd:         "2026-07-03",
		UnitRate:          100_000,
		WorkQuantityMilli: 2_500,
		Bonus:             25_000,
		Deductions:        10_000,
		PaidOn:            "2026-07-03",
		PaymentMethod:     "transfer",
	}, Employee{SalaryType: SalaryTypeDaily, SalaryRate: 100_000})

	if len(fields) != 0 {
		t.Fatalf("expected valid salary request, got fields: %#v", fields)
	}
	if input.BaseSalary != 250_000 {
		t.Fatalf("base salary = %d, want 250000", input.BaseSalary)
	}
	if input.NetSalary != 265_000 {
		t.Fatalf("net salary = %d, want 265000", input.NetSalary)
	}
	if input.SalaryType != SalaryTypeDaily || input.WorkQuantityMilli != 2_500 {
		t.Fatalf("unexpected normalized salary: %#v", input)
	}
}

func TestNormalizeSalaryRequestUsesEmployeeHourlyRate(t *testing.T) {
	input, fields := normalizeSalaryRequest(salaryRequest{
		SalaryType:        SalaryTypeHourly,
		PeriodStart:       "2026-07-18",
		PeriodEnd:         "2026-07-18",
		WorkQuantityMilli: 8_000,
		PaidOn:            "2026-07-18",
		PaymentMethod:     "transfer",
	}, Employee{SalaryType: SalaryTypeHourly, SalaryRate: 25_000})

	if len(fields) != 0 {
		t.Fatalf("expected valid salary request, got fields: %#v", fields)
	}
	if input.UnitRate != 25_000 || input.BaseSalary != 200_000 {
		t.Fatalf("unexpected hourly calculation: %#v", input)
	}
}

func TestNormalizeSalaryRequestRejectsDifferentSalarySystem(t *testing.T) {
	_, fields := normalizeSalaryRequest(salaryRequest{
		SalaryType:        SalaryTypeHourly,
		PeriodStart:       "2026-07-18",
		PeriodEnd:         "2026-07-18",
		WorkQuantityMilli: 8_000,
		PaidOn:            "2026-07-18",
		PaymentMethod:     "transfer",
	}, Employee{SalaryType: SalaryTypeDaily, SalaryRate: 100_000})

	if fields["salary_type"] == "" {
		t.Fatalf("expected salary type mismatch, got %#v", fields)
	}
}

func TestNormalizeSalaryRequestRejectsWorkQuantityBeyondDateRange(t *testing.T) {
	_, fields := normalizeSalaryRequest(salaryRequest{
		SalaryType:        SalaryTypeDaily,
		PeriodStart:       "2026-07-18",
		PeriodEnd:         "2026-07-19",
		WorkQuantityMilli: 3_000,
		PaidOn:            "2026-07-19",
		PaymentMethod:     "transfer",
	}, Employee{SalaryType: SalaryTypeDaily, SalaryRate: 100_000})

	if fields["work_quantity_milli"] == "" {
		t.Fatalf("expected work quantity validation, got %#v", fields)
	}
}
