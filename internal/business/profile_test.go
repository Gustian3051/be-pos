package business

import (
	"fmt"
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

func TestMigrationsContainEveryBusinessProfile(t *testing.T) {
	initialSchema, err := os.ReadFile("../../migrations/001_initial_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	profileMigration, err := os.ReadFile("../../migrations/004_business_profiles.sql")
	if err != nil {
		t.Fatal(err)
	}
	initialSQL := string(initialSchema)
	profileSQL := string(profileMigration)

	for _, businessType := range Types() {
		profile, _ := ProfileFor(businessType)
		if !strings.Contains(initialSQL, "'"+businessType+"'") || !strings.Contains(profileSQL, "'"+businessType+"'") {
			t.Fatalf("business type %q is missing from migrations", businessType)
		}
		for _, category := range profile.Categories {
			tuple := fmt.Sprintf("('%s', '%s')", businessType, category)
			if !strings.Contains(profileSQL, tuple) {
				t.Fatalf("starter category tuple %s is missing from migration", tuple)
			}
		}
		for _, unit := range profile.Units {
			tuple := fmt.Sprintf("('%s', '%s', '%s', %t)", businessType, unit.Code, unit.Name, unit.AllowsFraction)
			if !strings.Contains(profileSQL, tuple) {
				t.Fatalf("starter unit tuple %s is missing from migration", tuple)
			}
		}
	}
}
