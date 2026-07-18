package admin

import (
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestNormalizeDatabaseValueConvertsUUIDBytesToString(t *testing.T) {
	raw := [16]byte{
		0x12, 0x3e, 0x45, 0x67,
		0xe8, 0x9b,
		0x12, 0xd3,
		0xa4, 0x56,
		0x42, 0x66, 0x14, 0x17, 0x40, 0x00,
	}

	got := normalizeDatabaseValue(raw, pgtype.UUIDOID)
	const want = "123e4567-e89b-12d3-a456-426614174000"
	if got != want {
		t.Fatalf("expected UUID string %q, got %#v", want, got)
	}
}

func TestNormalizeDatabaseValueKeepsJSONDecoding(t *testing.T) {
	got := normalizeDatabaseValue([]byte(`{"permission":"user.manage"}`), pgtype.JSONBOID)
	want := map[string]any{"permission": "user.manage"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected decoded JSON %#v, got %#v", want, got)
	}
}
