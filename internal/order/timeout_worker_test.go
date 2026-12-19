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
	const attempts = 2
	sockets := make(chan net.Conn, attempts)
	defer func() {
		// 先解除 Accept 的阻塞，再回收测试提前退出时尚未取走的连接。
		_ = listener.Close()
		for socket := range sockets {
			_ = socket.Close()
		}
	}()
	go func() {
		defer close(sockets)
		for range attempts {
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
	for range attempts {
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
		case socket, ok := <-sockets:
			if !ok {
				t.Fatal("listener stopped before accepting the expected connection")
			}
			_ = socket.Close()
		case <-time.After(time.Second):
			t.Fatal("publisher did not open a new connection")
		}
	}
}
