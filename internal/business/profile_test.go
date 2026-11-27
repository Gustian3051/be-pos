package business

import (
	"os"
	"strings"
	"testing"
)

func TestProfilesHaveUniqueStarterData(t *testing.T) {
	for _, businessType := range Types() {
		profile, ok := ProfileFor(businessType)
		if !ok {
			t.Fatalf("profile %q not found", businessType)
		}
		if len(profile.Categories) == 0 || len(profile.Units) == 0 {
			t.Fatalf("profile %q must have starter categories and units", businessType)
		}

		categoryNames := map[string]struct{}{}
		for _, name := range profile.Categories {
			if _, exists := categoryNames[name]; exists {
				t.Fatalf("profile %q has duplicate category %q", businessType, name)
			}
			categoryNames[name] = struct{}{}
		}

		unitCodes := map[string]struct{}{}
		for _, unit := range profile.Units {
			if _, exists := unitCodes[unit.Code]; exists {
				t.Fatalf("profile %q has duplicate unit code %q", businessType, unit.Code)
			}
			unitCodes[unit.Code] = struct{}{}
		}
	}
}

// Kategori dan satuan bawaan diisi saat registrasi dari profil Go; skema hanya
// perlu mengizinkan setiap jenis usaha.
func TestSchemaAllowsEveryBusinessType(t *testing.T) {
	schema, err := os.ReadFile("../../migrations/main.sql")
	if err != nil {
		t.Fatal(err)
	}
	var constraint string
	for _, line := range strings.Split(string(schema), "\n") {
		if strings.Contains(line, "stores_business_type_check") {
			constraint = line
		}
	}
	if constraint == "" {
		t.Fatal("constraint stores_business_type_check tidak ada di main.sql")
	}
	for _, businessType := range Types() {
		if !strings.Contains(constraint, "'"+businessType+"'") {
			t.Fatalf("business type %q is not allowed by the schema", businessType)
		}
	}
}
