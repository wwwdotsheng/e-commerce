package order

import (
	"context"
	"net"
	"testing"
	"time"

	"e-commerce/internal/model"
	"e-commerce/pkg/mq"

	"github.com/google/uuid"
)

func TestTimeoutRetryDelay(t *testing.T) {
	for _, tc := range []struct {
		attempt int64
		want    time.Duration
	}{
		{1, time.Second}, {2, 2 * time.Second}, {3, 4 * time.Second},
		{6, 32 * time.Second}, {7, time.Minute}, {100, time.Minute},
	} {
		if got := timeoutRetryDelay(tc.attempt); got != tc.want {
			t.Errorf("attempt %d: delay = %v, want %v", tc.attempt, got, tc.want)
		}
	}
}

func TestTimeoutPublisherBoundsStalledHandshake(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	sockets := make(chan net.Conn, 2)
	go func() {
		for range 2 {
			socket, err := listener.Accept()
			if err != nil {
				return
			}
			sockets <- socket
		}
	}()
	publisher := NewTimeoutPublisher(mq.Config{
		Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port,
		User: "test", Password: "test",
	}, "timeout-test")
	defer publisher.Close()
	event := &model.OrderTimeoutOutbox{ID: uuid.New(), OrderID: uuid.New()}
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		start := time.Now()
		err := publisher.PublishTimeout(ctx, event)
		cancel()
		if err == nil {
			t.Fatal("stalled handshake unexpectedly succeeded")
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("cancellation did not interrupt handshake")
		}
		select {
		case socket := <-sockets:
			_ = socket.Close()
		case <-time.After(time.Second):
			t.Fatal("publisher did not open a new connection")
		}
	}
}
