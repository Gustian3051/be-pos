package auth

import "testing"

func TestNormalizeAndValidateRegisterInput(t *testing.T) {
	input := RegisterInput{
		StoreName:    "  Toko Sumber Rezeki  ",
		BusinessType: " GROCERY ",
		Username:     "  pemilik  ",
		FullName:     "  Siti Aminah  ",
		Password:     "RahasiaKuat123!",
	}

	fields := normalizeAndValidateRegisterInput(&input)
	if len(fields) != 0 {
		t.Fatalf("expected valid input, got fields: %#v", fields)
	}
	if input.StoreName != "Toko Sumber Rezeki" {
		t.Fatalf("store name was not normalized: %q", input.StoreName)
	}
	if input.BusinessType != "grocery" {
		t.Fatalf("business type was not normalized: %q", input.BusinessType)
	}
	if input.Username != "pemilik" {
		t.Fatalf("username was not normalized: %q", input.Username)
	}
	if input.FullName != "Siti Aminah" {
		t.Fatalf("full name was not normalized: %q", input.FullName)
	}
}

func TestNormalizeAndValidateRegisterInputRequiresStoreName(t *testing.T) {
	input := RegisterInput{
		StoreName:    "   ",
		BusinessType: "grocery",
		Username:     "pemilik",
		FullName:     "Siti Aminah",
		Password:     "RahasiaKuat123!",
	}

	fields := normalizeAndValidateRegisterInput(&input)
	if fields["store_name"] == "" {
		t.Fatalf("expected store_name validation, got %#v", fields)
	}
}

func TestNormalizeAndValidateRegisterInputRejectsUnknownBusinessType(t *testing.T) {
	input := RegisterInput{
		StoreName:    "Toko Uji",
		BusinessType: "unknown",
		Username:     "pemilik",
		FullName:     "Siti Aminah",
		Password:     "RahasiaKuat123!",
	}

	fields := normalizeAndValidateRegisterInput(&input)
	if fields["business_type"] == "" {
		t.Fatalf("expected business_type validation, got %#v", fields)
	}
}
