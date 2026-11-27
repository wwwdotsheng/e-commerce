package mq

import (
	"context"
	"net"
	"net/url"
	"strconv"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// Session owns a connection and channel. Closing the transport also interrupts
// blocked AMQP writes/RPCs; PublishWithContext alone does not bound socket I/O.
type Session struct {
	Channel *amqp.Channel
	socket  net.Conn
}

func OpenSession(ctx context.Context, cfg Config) (*Session, error) {
	u := url.URL{Scheme: "amqp", User: url.UserPassword(cfg.User, cfg.Password),
		Host: net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)), Path: "/"}
	s := &Session{}
	var stop func() bool
	conn, err := amqp.DialConfig(u.String(), amqp.Config{
		Heartbeat: 10 * time.Second,
		Dial: func(network, address string) (net.Conn, error) {
			socket, err := (&net.Dialer{}).DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			s.socket = socket
			stop = context.AfterFunc(ctx, func() { _ = socket.Close() })
			if deadline, ok := ctx.Deadline(); ok {
				if err := socket.SetDeadline(deadline); err != nil {
					_ = socket.Close()
					return nil, err
				}
			}
			return socket, nil
		},
	})
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	if err != nil {
		s.Close()
		return nil, err
	}
	s.Channel, err = conn.Channel()
	if err != nil || ctx.Err() != nil {
		s.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return s, nil
}

func (s *Session) Close() {
	if s != nil && s.socket != nil {
		_ = s.socket.Close()
	}
}

// InterruptOnCancel remains active for the duration of a channel operation.
func (s *Session) InterruptOnCancel(ctx context.Context) func() bool {
	return context.AfterFunc(ctx, s.Close)
}
