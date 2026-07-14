package auth

import (
	"testing"
	"time"
)

func TestAccessTokenRoundTrip(t *testing.T) {
	m := NewTokenManager("12345678901234567890123456789012", time.Minute, time.Hour)
	u := User{ID: "11111111-1111-1111-1111-111111111111", StoreID: "22222222-2222-2222-2222-222222222222", RoleCode: "owner", Permissions: []string{"*"}}
	raw, _, err := m.Access(u, "33333333-3333-3333-3333-333333333333")
	if err != nil {
		t.Fatal(err)
	}
	claims, err := m.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if claims.Subject != u.ID || claims.StoreID != u.StoreID || claims.Role != "owner" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}

func TestRefreshTokenHashIsDeterministic(t *testing.T) {
	raw, hash := NewRefreshToken()
	if raw == "" || hash == "" {
		t.Fatal("empty token")
	}
	if HashRefreshToken(raw) != hash {
		t.Fatal("hash mismatch")
	}
}
