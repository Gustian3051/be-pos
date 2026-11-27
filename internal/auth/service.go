package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
)

var ErrInvalidCredentials = errors.New("invalid credentials")
var ErrInactive = errors.New("inactive account")
var ErrLocked = errors.New("account temporarily locked")
var ErrUsernameTaken = errors.New("username already used")
var ErrDeviceRevoked = errors.New("device revoked")
var ErrDevicePending = errors.New("device awaiting approval")

type Service struct {
	repo       *Repository
	tokens     *TokenManager
	refreshTTL time.Duration
}

func NewService(repo *Repository, tokens *TokenManager, refreshTTL time.Duration) *Service {
	return &Service{repo: repo, tokens: tokens, refreshTTL: refreshTTL}
}

func (s *Service) Login(ctx context.Context, input LoginInput) (TokenResponse, string, error) {
	user, err := s.repo.FindUserByUsername(ctx, strings.TrimSpace(input.Username))
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenResponse{}, "", ErrInvalidCredentials
	}
	if err != nil {
		return TokenResponse{}, "", err
	}
	locked := user.LockedUntil != nil && user.LockedUntil.After(time.Now())
	// Kata sandi diperiksa lebih dulu: status akun hanya diberitahukan kepada
	// yang mengetahuinya.
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(input.Password)) != nil {
		if !locked && user.Status == "active" {
			s.repo.RecordLoginFailure(ctx, user.ID)
		}
		return TokenResponse{}, "", ErrInvalidCredentials
	}
	if user.Status != "active" {
		return TokenResponse{}, "", ErrInactive
	}
	if locked {
		return TokenResponse{}, "", ErrLocked
	}
	fp := sha256.Sum256([]byte(input.DeviceFingerprint))
	deviceID, err := s.repo.RegisterDevice(ctx, user.StoreID, input.DeviceCode, input.DeviceName, hex.EncodeToString(fp[:]), user.RoleCode == "owner")
	if err != nil {
		return TokenResponse{}, "", err
	}
	access, expires, err := s.tokens.Access(user, deviceID)
	if err != nil {
		return TokenResponse{}, "", err
	}
	refresh, hash := NewRefreshToken()
	if err = s.repo.SaveRefresh(ctx, user.ID, deviceID, hash, time.Now().Add(s.refreshTTL)); err != nil {
		return TokenResponse{}, "", err
	}
	s.repo.RecordLoginSuccess(ctx, user.ID)
	return TokenResponse{AccessToken: access, RefreshToken: refresh, TokenType: "Bearer", ExpiresAt: expires, User: user}, deviceID, nil
}

func (s *Service) Refresh(ctx context.Context, raw string) (TokenResponse, error) {
	newRaw, newHash := NewRefreshToken()
	user, deviceID, err := s.repo.RotateRefresh(ctx, HashRefreshToken(raw), newHash, time.Now().Add(s.refreshTTL))
	if err != nil {
		return TokenResponse{}, ErrInvalidCredentials
	}
	access, expires, err := s.tokens.Access(user, deviceID)
	if err != nil {
		return TokenResponse{}, err
	}
	return TokenResponse{AccessToken: access, RefreshToken: newRaw, TokenType: "Bearer", ExpiresAt: expires, User: user}, nil
}

func (s *Service) Register(ctx context.Context, input RegisterInput) (User, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, err
	}
	return s.repo.RegisterStoreOwner(ctx, input.StoreName, input.BusinessType, input.Username, input.FullName, string(hash))
}

func (s *Service) OfflineGrant(ctx context.Context, userID, deviceID string) (map[string]any, error) {
	user, err := s.repo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	token, expires, err := s.tokens.OfflineGrant(user, deviceID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"offline_grant": token, "expires_at": expires, "user": user}, nil
}
