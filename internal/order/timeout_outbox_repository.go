package order

import (
	"context"
	"errors"
	"fmt"
	"time"

	"e-commerce/internal/model"
	"e-commerce/internal/pkg/database"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errTimeoutOutboxMissing = errors.New("order timeout outbox is missing")

// DatabaseNow is read after acquiring the order lock. Transaction start time
// (PostgreSQL now()) can precede a long lock wait, so use clock_timestamp().
func (repo *Repository) DatabaseNow(ctx context.Context) (time.Time, error) {
	var now time.Time
	err := repo.GetDB(ctx).Raw("SELECT clock_timestamp()").Scan(&now).Error
	return now, err
}

func (repo *Repository) CreateTimeoutOutbox(ctx context.Context, order *model.Order) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	return repo.GetDB(ctx).Create(&model.OrderTimeoutOutbox{
		ID: id, OrderID: order.ID, DueAt: order.PaymentDeadline,
		NextAttemptAt: order.PaymentDeadline,
	}).Error
}

// CompleteTimeoutOutbox must follow the order lock in the same transaction.
func (repo *Repository) CompleteTimeoutOutbox(ctx context.Context, orderID uuid.UUID) error {
	result := repo.GetDB(ctx).Model(&model.OrderTimeoutOutbox{}).
		Where("order_id = ?", orderID).
		Updates(map[string]any{
			"completed_at": gorm.Expr("COALESCE(completed_at, clock_timestamp())"),
			"lease_token":  nil, "lease_until": nil,
			"updated_at": gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("%w: %s", errTimeoutOutboxMissing, orderID)
	}
	return nil
}

// RearmTimeoutOutbox keeps the original deadline and invalidates an in-flight
// publisher's lease, preventing its late result from postponing this schedule.
func (repo *Repository) RearmTimeoutOutbox(ctx context.Context, order *model.Order) error {
	result := repo.GetDB(ctx).Model(&model.OrderTimeoutOutbox{}).
		Where("order_id = ? AND completed_at IS NULL", order.ID).
		Updates(map[string]any{
			"next_attempt_at": gorm.Expr("LEAST(next_attempt_at, ?)", order.PaymentDeadline),
			"lease_token":     nil, "lease_until": nil,
			"updated_at": gorm.Expr("clock_timestamp()"),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("active %w: %s", errTimeoutOutboxMissing, order.ID)
	}
	return nil
}

func (repo *Repository) ClaimTimeoutOutbox(ctx context.Context) (*model.OrderTimeoutOutbox, error) {
	var event model.OrderTimeoutOutbox
	err := database.ExecuteTransaction(ctx, repo.GetDB(ctx), func(txCtx context.Context) error {
		db := repo.GetDB(txCtx)
		if err := db.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("completed_at IS NULL AND due_at <= clock_timestamp() AND next_attempt_at <= clock_timestamp() AND (lease_until IS NULL OR lease_until <= clock_timestamp())").
			Order("next_attempt_at, id").First(&event).Error; err != nil {
			return err
		}
		token := uuid.New()
		attempts := event.Attempts + 1
		if err := db.Model(&event).Updates(map[string]any{
			"lease_token": token,
			"lease_until": gorm.Expr("clock_timestamp() + interval '15 seconds'"),
			"attempts":    gorm.Expr("attempts + 1"),
			"updated_at":  gorm.Expr("clock_timestamp()"),
		}).Error; err != nil {
			return err
		}
		event.LeaseToken = &token
		event.Attempts = attempts
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Reload the claimed fields through RETURNING is unnecessary: only this
	// token and the incremented attempt count are needed outside the transaction.
	return &event, nil
}

func (repo *Repository) RecordTimeoutPublish(ctx context.Context, event *model.OrderTimeoutOutbox, publishErr error) error {
	delay := timeoutRepublishInterval
	updates := map[string]any{
		"lease_token": nil, "lease_until": nil,
		"updated_at": gorm.Expr("clock_timestamp()"),
		"last_error": "",
	}
	if publishErr == nil {
		updates["last_published_at"] = gorm.Expr("clock_timestamp()")
	} else {
		delay = timeoutRetryDelay(event.Attempts)
		summary := []rune(publishErr.Error())
		if len(summary) > 500 {
			summary = summary[:500]
		}
		updates["last_error"] = string(summary)
	}
	updates["next_attempt_at"] = gorm.Expr("clock_timestamp() + (? * interval '1 millisecond')", delay.Milliseconds())
	return repo.GetDB(ctx).Model(&model.OrderTimeoutOutbox{}).
		Where("id = ? AND lease_token = ? AND completed_at IS NULL", event.ID, event.LeaseToken).
		Updates(updates).Error
}
