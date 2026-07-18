package admin

import "testing"

func TestValidateUserFieldsAcceptsValidInput(t *testing.T) {
	fields := validateUserFields(
		"123e4567-e89b-12d3-a456-426614174000",
		"Siti Aminah",
	)
	if len(fields) != 0 {
		t.Fatalf("expected valid fields, got %#v", fields)
	}
}

func TestValidateUserFieldsReturnsSpecificMessages(t *testing.T) {
	fields := validateUserFields("bukan-uuid", "")
	if fields["role_id"] == "" || fields["full_name"] == "" {
		t.Fatalf("expected role and name validation, got %#v", fields)
	}
}

func TestUsernamePatternRejectsSpacesAndSymbols(t *testing.T) {
	invalid := []string{"kasir utama", "kasir@toko", "pengguna/baru"}
	for _, value := range invalid {
		if usernamePattern.MatchString(value) {
			t.Fatalf("expected username %q to be rejected", value)
		}
	}
}

func TestUsernamePatternAcceptsSupportedCharacters(t *testing.T) {
	if !usernamePattern.MatchString("kasir.utama_01-test") {
		t.Fatal("expected supported username characters to be accepted")
	}
}
