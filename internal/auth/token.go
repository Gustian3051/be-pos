package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type Claims struct {
	StoreID     string   `json:"store_id"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	DeviceID    string   `json:"device_id"`
	TokenUse    string   `json:"token_use"`
	jwt.RegisteredClaims
}

type TokenManager struct {
	secret                []byte
	accessTTL, offlineTTL time.Duration
}

func NewTokenManager(secret string, accessTTL, offlineTTL time.Duration) *TokenManager {
	return &TokenManager{secret: []byte(secret), accessTTL: accessTTL, offlineTTL: offlineTTL}
}

func (m *TokenManager) Access(user User, deviceID string) (string, time.Time, error) {
	return m.sign(user, deviceID, "access", m.accessTTL)
}

func (m *TokenManager) OfflineGrant(user User, deviceID string) (string, time.Time, error) {
	return m.sign(user, deviceID, "offline", m.offlineTTL)
}

func (m *TokenManager) sign(user User, deviceID, use string, ttl time.Duration) (string, time.Time, error) {
	now := time.Now().UTC()
	expires := now.Add(ttl)
	claims := Claims{StoreID: user.StoreID, Role: user.RoleCode, Permissions: user.Permissions, DeviceID: deviceID, TokenUse: use,
		RegisteredClaims: jwt.RegisteredClaims{Subject: user.ID, Issuer: "warungkasir-api", Audience: jwt.ClaimStrings{"warungkasir"}, IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(expires), ID: randomToken(16)}}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(m.secret)
	return signed, expires, err
}

func (m *TokenManager) Parse(raw string) (Claims, error) {
	parsed, err := jwt.ParseWithClaims(raw, &Claims{}, func(token *jwt.Token) (any, error) {
		if token.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("unexpected signing method")
		}
		return m.secret, nil
	}, jwt.WithIssuer("warungkasir-api"), jwt.WithAudience("warungkasir"), jwt.WithExpirationRequired())
	if err != nil || !parsed.Valid {
		return Claims{}, errors.New("invalid token")
	}
	claims, ok := parsed.Claims.(*Claims)
	if !ok || claims.TokenUse != "access" {
		return Claims{}, errors.New("invalid token use")
	}
	return *claims, nil
}

func NewRefreshToken() (raw, hash string) {
	raw = randomToken(48)
	sum := sha256.Sum256([]byte(raw))
	return raw, hex.EncodeToString(sum[:])
}

func HashRefreshToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomToken(size int) string {
	buf := make([]byte, size)
	_, _ = rand.Read(buf)
	return base64.RawURLEncoding.EncodeToString(buf)
}
