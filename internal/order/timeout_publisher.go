package order

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"e-commerce/internal/model"
	"e-commerce/pkg/mq"

	amqp "github.com/rabbitmq/amqp091-go"
)

const timeoutPublishWait = 5 * time.Second

// TimeoutPublisher uses its own connection, with one outstanding message per
// channel so a Return and a Confirm can always be associated with that message.
type TimeoutPublisher struct {
	mu       sync.Mutex
	config   mq.Config
	queue    string
	session  *mq.Session
	confirms <-chan amqp.Confirmation
	returns  <-chan amqp.Return
	closed   <-chan *amqp.Error
}

func NewTimeoutPublisher(cfg mq.Config, queue string) *TimeoutPublisher {
	return &TimeoutPublisher{config: cfg, queue: queue}
}

func (p *TimeoutPublisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reset()
}

func (p *TimeoutPublisher) reset() {
	p.session.Close()
	p.session = nil
	p.confirms = nil
	p.returns = nil
	p.closed = nil
}

func (p *TimeoutPublisher) PublishTimeout(ctx context.Context, event *model.OrderTimeoutOutbox) (err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, timeoutPublishWait)
	defer cancel()
	if p.session == nil || p.session.Channel.IsClosed() {
		p.reset()
		p.session, err = mq.OpenSession(ctx, p.config)
		if err != nil {
			return err
		}
	}
	session := p.session
	stop := session.InterruptOnCancel(ctx)
	defer func() {
		stop()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil {
			// Includes timeouts: late confirms must never satisfy the next send.
			p.reset()
		}
	}()
	if p.confirms == nil {
		p.confirms = session.Channel.NotifyPublish(make(chan amqp.Confirmation, 1))
		p.returns = session.Channel.NotifyReturn(make(chan amqp.Return, 1))
		p.closed = session.Channel.NotifyClose(make(chan *amqp.Error, 1))
		if err := session.Channel.Confirm(false); err != nil {
			return err
		}
	}
	seq := session.Channel.GetNextPublishSeqNo()
	if err := session.Channel.PublishWithContext(ctx, "", p.queue, true, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent,
		ContentType:  "text/plain",
		MessageId:    event.ID.String(),
		Body:         []byte(event.OrderID.String()),
	}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.closed:
			return errors.New("timeout publisher channel closed")
		case returned, ok := <-p.returns:
			if !ok {
				return errors.New("timeout publisher return listener closed")
			}
			return fmt.Errorf("timeout message unroutable: %d %s", returned.ReplyCode, returned.ReplyText)
		case confirm, ok := <-p.confirms:
			if !ok || confirm.DeliveryTag != seq || !confirm.Ack {
				return errors.New("timeout message not acknowledged by broker")
			}
			// RabbitMQ sends basic.return before its confirm. Both listeners are
			// buffered; the reader dispatches the Return before this Ack.
			select {
			case returned, ok := <-p.returns:
				if !ok {
					return errors.New("timeout publisher return listener closed")
				}
				return fmt.Errorf("timeout message unroutable: %d %s", returned.ReplyCode, returned.ReplyText)
			default:
				return nil
			}
		}
	}
}
