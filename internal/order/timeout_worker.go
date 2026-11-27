package order

import (
	"context"
	"time"

	"e-commerce/internal/model"
	"e-commerce/pkg/clog"

	"go.uber.org/zap"
)

const (
	timeoutScanInterval      = time.Second
	timeoutBatchSize         = 20
	timeoutRepublishInterval = 30 * time.Second
	timeoutDBWait            = 5 * time.Second
)

type TimeoutMessagePublisher interface {
	PublishTimeout(context.Context, *model.OrderTimeoutOutbox) error
}

type TimeoutWorker struct {
	repo      *Repository
	publisher TimeoutMessagePublisher
	metrics   *Metrics
}

func NewTimeoutWorker(repo *Repository, publisher TimeoutMessagePublisher, metrics *Metrics) *TimeoutWorker {
	return &TimeoutWorker{repo: repo, publisher: publisher, metrics: metrics}
}

func (w *TimeoutWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(timeoutScanInterval)
	defer ticker.Stop()
	monitor := time.NewTicker(30 * time.Second)
	defer monitor.Stop()
	for {
		if _, err := w.ProcessTimeoutEvents(ctx); err != nil && ctx.Err() == nil {
			clog.L(ctx).Error("订单超时 Outbox 扫描失败", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-monitor.C:
			w.observe(ctx)
		case <-ticker.C:
		}
	}
}

// ProcessTimeoutEvents claims one event immediately before each send. No
// database transaction is kept open while communicating with the broker.
func (w *TimeoutWorker) ProcessTimeoutEvents(ctx context.Context) (int, error) {
	for processed := 0; processed < timeoutBatchSize; processed++ {
		dbCtx, cancel := context.WithTimeout(ctx, timeoutDBWait)
		event, err := w.repo.ClaimTimeoutOutbox(dbCtx)
		cancel()
		if err != nil || event == nil {
			return processed, err
		}
		err = w.publisher.PublishTimeout(ctx, event)
		if w.metrics != nil {
			status := "confirmed"
			if err != nil {
				status = "failed"
			}
			w.metrics.AddTimeoutPublishTotal(ctx, status)
		}
		if err != nil {
			// Log every failure, including persistent failures beyond five
			// attempts. Recovery never depends on the log being delivered.
			clog.L(ctx).Error("订单超时消息发布未确认，将重试",
				zap.String("order_id", event.OrderID.String()), zap.String("event_id", event.ID.String()),
				zap.Int64("attempts", event.Attempts), zap.Error(err))
		}
		dbCtx, cancel = context.WithTimeout(ctx, timeoutDBWait)
		writeErr := w.repo.RecordTimeoutPublish(dbCtx, event, err)
		cancel()
		if writeErr != nil {
			return processed + 1, writeErr // Lease expiry recovers this event.
		}
	}
	return timeoutBatchSize, nil
}

func timeoutRetryDelay(attempt int64) time.Duration {
	delay := time.Second
	for i := int64(1); i < attempt && delay < time.Minute; i++ {
		delay *= 2
	}
	if delay > time.Minute {
		return time.Minute
	}
	return delay
}

func (w *TimeoutWorker) observe(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, timeoutDBWait)
	defer cancel()
	var stats struct {
		Count         int64
		OldestSeconds float64
	}
	err := w.repo.GetDB(ctx).Raw(`SELECT count(*) AS count,
COALESCE(EXTRACT(EPOCH FROM (clock_timestamp() - min(due_at))), 0) AS oldest_seconds
FROM order_timeout_outbox WHERE completed_at IS NULL AND due_at <= clock_timestamp()`).Scan(&stats).Error
	if err != nil {
		clog.L(ctx).Error("读取订单超时 Outbox 积压失败", zap.Error(err))
		return
	}
	if w.metrics != nil {
		w.metrics.TimeoutOutboxOverdue.Record(ctx, stats.Count)
		w.metrics.TimeoutOutboxOldest.Record(ctx, stats.OldestSeconds)
	}
	if stats.OldestSeconds >= 60 {
		clog.L(ctx).Warn("订单超时 Outbox 持续积压", zap.Int64("overdue_count", stats.Count), zap.Float64("oldest_seconds", stats.OldestSeconds))
	}
}
