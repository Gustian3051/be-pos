package app_test

import (
	"testing"

	"github.com/pos/backend/internal/testkit"
)

func TestHealth(t *testing.T) {
	a := testkit.NewApp(t)
	if r := a.Anonymous().Do("GET", "/health/live", nil); r.Status != 200 {
		t.Fatalf("live %d %s", r.Status, r.Body)
	}
	if r := a.Anonymous().Do("GET", "/health/ready", nil); r.Status != 200 {
		t.Fatalf("ready %d %s", r.Status, r.Body)
	}
	if _, err := a.Owner.Exec(t.Context(), `DELETE FROM schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if r := a.Anonymous().Do("GET", "/health/ready", nil); r.Status != 503 {
		t.Fatalf("ready tanpa skema %d %s", r.Status, r.Body)
	}
}
