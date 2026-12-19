package model

import (
	"time"

	"github.com/google/uuid"
)

// OrderTimeoutOutbox persists the timeout trigger until the order transition commits.
// Publishing is at least once; completion belongs to the order transaction.
type OrderTimeoutOutbox struct {
	ID              uuid.UUID  `gorm:"column:id;type:uuid;primaryKey"`
	OrderID         uuid.UUID  `gorm:"column:order_id;type:uuid;not null;uniqueIndex:uni_order_timeout_outbox_order"`
	DueAt           time.Time  `gorm:"column:due_at;type:timestamptz;not null"`
	NextAttemptAt   time.Time  `gorm:"column:next_attempt_at;type:timestamptz;not null;index:idx_order_timeout_outbox_pending,where:completed_at IS NULL"`
	LeaseToken      *uuid.UUID `gorm:"column:lease_token;type:uuid"`
	LeaseUntil      *time.Time `gorm:"column:lease_until;type:timestamptz"`
	Attempts        int64      `gorm:"column:attempts;not null;default:0"`
	LastPublishedAt *time.Time `gorm:"column:last_published_at;type:timestamptz"`
	LastError       string     `gorm:"column:last_error;type:varchar(500);not null;default:''"`
	CompletedAt     *time.Time `gorm:"column:completed_at;type:timestamptz"`
	CreatedAt       time.Time  `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt       time.Time  `gorm:"column:updated_at;autoUpdateTime"`
}

func (OrderTimeoutOutbox) TableName() string { return "order_timeout_outbox" }
