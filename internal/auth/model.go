package auth

import "time"

type User struct {
	ID           string     `json:"id"`
	StoreID      string     `json:"store_id"`
	RoleID       string     `json:"role_id"`
	RoleCode     string     `json:"role"`
	Username     string     `json:"username"`
	FullName     string     `json:"full_name"`
	PasswordHash string     `json:"-"`
	Status       string     `json:"status"`
	Permissions  []string   `json:"permissions"`
	LockedUntil  *time.Time `json:"-"`
}

type LoginInput struct {
	Username          string `json:"username" binding:"required"`
	Password          string `json:"password" binding:"required,min=8"`
	DeviceCode        string `json:"device_code" binding:"omitempty,max=64"`
	DeviceName        string `json:"device_name" binding:"omitempty,max=120"`
	DeviceFingerprint string `json:"device_fingerprint" binding:"omitempty,min=16"`
}

type BootstrapInput struct {
	Username string `json:"username" binding:"required,min=3,max=80"`
	FullName string `json:"full_name" binding:"required,max=150"`
	Password string `json:"password" binding:"required,min=12,max=128"`
}

type TokenResponse struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type"`
	ExpiresAt    time.Time `json:"expires_at"`
	User         User      `json:"user"`
}
