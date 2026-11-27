package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Claims struct {
	StoreID     string   `json:"store_id"`
	Role        string   `json:"role"`
	Permissions []string `json:"permissions"`
	DeviceID    string   `json:"device_id"`
	TokenUse    string   `json:"token_use"`
	Session     int      `json:"sv,omitempty"`
	jwt.RegisteredClaims
}

var ErrInactiveSession = errors.New("inactive session")

type TokenManager struct {
	secret                []byte
	accessTTL, offlineTTL time.Duration
	db                    *pgxpool.Pool
}

func NewTokenManager(secret string, accessTTL, offlineTTL time.Duration) *TokenManager {
	return &TokenManager{secret: []byte(secret), accessTTL: accessTTL, offlineTTL: offlineTTL}
}

func (m *TokenManager) WithDatabase(db *pgxpool.Pool) *TokenManager {
	m.db = db
	return m
}

// ResolveActiveSession verifies account and device status on every protected
// request. It also refreshes role and permissions from the database so changes
// in Administration take effect immediately, not only after the JWT expires.
func (m *TokenManager) ResolveActiveSession(ctx context.Context, claims Claims) (Claims, error) {
	if m.db == nil {
		return claims, nil
	}
	var roleCode, userStatus, deviceStatus string
	var permissionsJSON []byte
	var sessionVersion int
	err := m.db.QueryRow(ctx, `SELECT r.code,r.permissions,u.status,d.status,u.session_version
		FROM users u
		JOIN roles r ON r.id=u.role_id AND r.store_id=u.store_id
		JOIN devices d ON d.id=$3 AND d.store_id=u.store_id
		WHERE u.id=$1 AND u.store_id=$2`, claims.Subject, claims.StoreID, claims.DeviceID).
		Scan(&roleCode, &permissionsJSON, &userStatus, &deviceStatus, &sessionVersion)
	if errors.Is(err, pgx.ErrNoRows) {
		return Claims{}, ErrInactiveSession
	}
	if err != nil {
		return Claims{}, err
	}
	if userStatus != "active" || deviceStatus != "active" || claims.Session != sessionVersion {
		return Claims{}, ErrInactiveSession
	}
	var permissions []string
	if err = json.Unmarshal(permissionsJSON, &permissions); err != nil {
		return Claims{}, err
	}
	claims.Role = roleCode
	claims.Permissions = permissions
	return claims, nil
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
	claims := Claims{StoreID: user.StoreID, Role: user.RoleCode, Permissions: user.Permissions, DeviceID: deviceID, TokenUse: use, Session: user.SessionVersion,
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
