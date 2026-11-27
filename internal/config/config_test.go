package config

import "testing"

func TestPlaceholderSecretsAreRejected(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://x")
	for _, secret := range []string{"CHANGE_ME_MINIMUM_32_CHAR_RANDOM_SECRET", "development-secret-change-before-production"} {
		t.Setenv("JWT_SECRET", secret)
		if _, err := Load(); err == nil {
			t.Errorf("secret contoh %q diterima", secret)
		}
	}
	t.Setenv("JWT_SECRET", "k9F3mQ7xVb2LpZ8sWc4TnY6hRd1JgA5eUo0i")
	if _, err := Load(); err != nil {
		t.Errorf("secret acak ditolak: %v", err)
	}
}
