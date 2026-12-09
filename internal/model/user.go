// Package model holds the database tables as Go structs. The schema itself is
// created by the SQL files in /migrations, not by GORM.
package model

import "time"

// Roles. Registration always creates a customer; only an admin can change it.
const (
	RoleCustomer = "customer"
	RoleStaff    = "staff"
	RoleAdmin    = "admin"
)

type User struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Name         string    `gorm:"size:120;not null" json:"name"`
	Email        string    `gorm:"uniqueIndex;not null" json:"email"`
	PasswordHash string    `gorm:"not null" json:"-"`
	Role         string    `gorm:"size:20;not null;default:customer" json:"role"` // customer | staff | admin
	CreatedAt    time.Time `json:"created_at"`
}

// RefreshToken stores only the SHA-256 hash of the token handed to the client.
type RefreshToken struct {
	ID        uint `gorm:"primaryKey"`
	UserID    uint `gorm:"not null;index"`
	TokenHash string
	ExpiresAt time.Time
	CreatedAt time.Time
}
