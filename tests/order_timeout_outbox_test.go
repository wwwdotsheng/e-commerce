package tests

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"e-commerce/internal/app/identity"
	"e-commerce/internal/config"
	"e-commerce/internal/coupon"
	"e-commerce/internal/model"
	"e-commerce/internal/order"
	"e-commerce/internal/pkg/contextx"
	"e-commerce/internal/product"
	"e-commerce/internal/wallet"
	"e-commerce/pkg/clog"
	"e-commerce/pkg/errno"
	"e-commerce/pkg/mq"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/shopspring/decimal"
	"go.opentelemetry.io/otel"
)

type timeoutPublisherFunc func(context.Context, *model.OrderTimeoutOutbox) error

type recordedOrderCreate struct {
	*order.Service
	createErr error
}

func (s *recordedOrderCreate) CreateOrder(ctx context.Context, userID uuid.UUID, param order.CreateOrderParam) error {
	s.createErr = s.Service.CreateOrder(ctx, userID, param)
	return s.createErr
}

func (publish timeoutPublisherFunc) PublishTimeout(ctx context.Context, event *model.OrderTimeoutOutbox) error {
	return publish(ctx, event)
}

func timeoutTestMQConfig() mq.Config {
	GinkgoHelper()
	u, err := url.Parse(testRabbitMQURL)
	Expect(err).NotTo(HaveOccurred())
	port, err := strconv.Atoi(u.Port())
	Expect(err).NotTo(HaveOccurred())
	password, _ := u.User.Password()
	return mq.Config{Host: u.Hostname(), Port: port, User: u.User.Username(), Password: password}
}

// Forward real AMQP traffic, omitting only server basic.ack frames. The broker
// still accepts the publish, so this models a lost publisher confirmation.
func timeoutConfirmLossProxy(target mq.Config) (mq.Config, <-chan struct{}, func()) {
	GinkgoHelper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	Expect(err).NotTo(HaveOccurred())
	dropped := make(chan struct{}, 1)
	proxyCtx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		client, err := listener.Accept()
		if err != nil {
			return
		}
		defer client.Close()
		server, err := (&net.Dialer{}).DialContext(proxyCtx, "tcp", net.JoinHostPort(target.Host, strconv.Itoa(target.Port)))
		if err != nil {
			return
		}
		defer server.Close()
		interrupt := context.AfterFunc(proxyCtx, func() { _ = client.Close(); _ = server.Close() })
		defer interrupt()
		uploadDone := make(chan struct{})
		go func() { defer close(uploadDone); _, _ = io.Copy(server, client); _ = server.Close() }()
		defer func() { _ = client.Close(); _ = server.Close(); <-uploadDone }()
		for {
			var header [7]byte
			if _, err := io.ReadFull(server, header[:]); err != nil {
				return
			}
			size := binary.BigEndian.Uint32(header[3:])
			if size > 16*1024*1024 {
				return
			}
			payload := make([]byte, int(size)+1)
			if _, err := io.ReadFull(server, payload); err != nil {
				return
			}
			if header[0] == 1 && size >= 4 &&
				binary.BigEndian.Uint16(payload[:2]) == 60 &&
				binary.BigEndian.Uint16(payload[2:4]) == 80 {
				select {
				case dropped <- struct{}{}:
				default:
				}
				continue
			}
			if _, err := client.Write(append(header[:], payload...)); err != nil {
				return
			}
		}
	}()
	proxy := target
	proxy.Host, proxy.Port = "127.0.0.1", listener.Addr().(*net.TCPAddr).Port
	return proxy, dropped, func() { stop(); _ = listener.Close(); <-done }
}

var _ = Describe("TASK-004 Outbox", func() {
	var buyer, seller model.User
	var p model.Product
	var template model.CouponTemplate
	var couponRecord model.UserCoupon
	var repo *order.Repository
	var svc *order.Service
	var cfg config.OrderMQConfig
	var connection *amqp.Connection
	var channel *amqp.Channel
	var publisher *order.TimeoutPublisher
	var worker *order.TimeoutWorker
	var ctx context.Context
	var cancel context.CancelFunc
	var background sync.WaitGroup
	var router *gin.Engine
	var consumers []*order.MqHandler

	loadEvent := func(id uuid.UUID) model.OrderTimeoutOutbox {
		GinkgoHelper()
		var event model.OrderTimeoutOutbox
		Expect(testDB.Take(&event, "order_id = ?", id).Error).To(Succeed())
		return event
	}
	loadOrder := func(id uuid.UUID) model.Order {
		GinkgoHelper()
		var o model.Order
		Expect(testDB.Take(&o, "id = ?", id).Error).To(Succeed())
		return o
	}
	expectResources := func(stock int, couponStatus model.UserCouponStatus) {
		GinkgoHelper()
		var current model.Product
		var currentCoupon model.UserCoupon
		Expect(testDB.Take(&current, "id = ?", p.ID).Error).To(Succeed())
		Expect(testDB.Take(&currentCoupon, "id = ?", couponRecord.ID).Error).To(Succeed())
		Expect(current.Stock).To(Equal(stock))
		Expect(currentCoupon.Status).To(Equal(couponStatus))
	}
	create := func(key string, quantity int) (Response, *model.Order) {
		GinkgoHelper()
		body, err := json.Marshal(map[string]any{
			"product_id": p.ID.String(), "quantity": quantity,
			"coupon_id": couponRecord.ID.String(), "idempotency_key": key,
		})
		Expect(err).NotTo(HaveOccurred())
		request := httptest.NewRequest(http.MethodPost, "/orders", bytes.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		Expect(recorder.Code).To(Equal(http.StatusOK))
		var response Response
		Expect(json.Unmarshal(recorder.Body.Bytes(), &response)).To(Succeed())
		var orders []model.Order
		Expect(testDB.Where("idempotency_key = ?", key).Find(&orders).Error).To(Succeed())
		if len(orders) == 0 {
			return response, nil
		}
		Expect(orders).To(HaveLen(1))
		return response, &orders[0]
	}
	createOrder := func() model.Order {
		GinkgoHelper()
		response, o := create(uuid.NewString(), 2)
		Expect(response.Code).To(Equal(errno.OK.FullCode()))
		Expect(o).NotTo(BeNil())
		return *o
	}
	makeDue := func(o model.Order) {
		GinkgoHelper()
		// Keep the fixture's persisted order and event schedule consistent.
		Expect(testDB.Exec("UPDATE orders SET payment_deadline = clock_timestamp() - interval '1 second' WHERE id = ?", o.ID).Error).To(Succeed())
		Expect(testDB.Exec("UPDATE order_timeout_outbox SET due_at = (SELECT payment_deadline FROM orders WHERE id = ?), next_attempt_at = clock_timestamp() - interval '1 second', lease_until = NULL, lease_token = NULL WHERE order_id = ?", o.ID, o.ID).Error).To(Succeed())
	}
	startConsumer := func() *order.MqHandler {
		GinkgoHelper()
		handler := order.NewMqHandler(svc)
		Expect(handler.StartTimeoutConsumer(ctx, timeoutTestMQConfig(), cfg)).To(Succeed())
		consumers = append(consumers, handler)
		return handler
	}
	startWorker := func() {
		background.Add(1)
		go func() { defer background.Done(); worker.Run(ctx) }()
	}
	waitClosed := func(id uuid.UUID) {
		GinkgoHelper()
		Eventually(func() (model.OrderStatus, error) {
			var current model.Order
			err := testDB.Take(&current, "id = ?", id).Error
			return current.Status, err
		}, 8*time.Second, 25*time.Millisecond).Should(Equal(model.OrderStatusTimeout))
		closed := loadOrder(id)
		Expect(closed.ClosedAt).NotTo(BeNil())
		Expect(closed.CloseReason).NotTo(BeNil())
		Expect(*closed.CloseReason).To(Equal(model.OrderCloseReasonPaymentTimeout))
		Expect(loadEvent(id).CompletedAt).NotTo(BeNil())
		expectResources(10, model.UserCouponStatusUnused)
	}
	rejectUpdate := func(table, predicate string) func() {
		GinkgoHelper()
		name := "task004_fault_" + uuid.NewString()[:8]
		Expect(testDB.Exec(fmt.Sprintf("CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'task004 injected failure'; END $$", name)).Error).To(Succeed())
		Expect(testDB.Exec(fmt.Sprintf("CREATE TRIGGER %s BEFORE UPDATE ON %s FOR EACH ROW WHEN (%s) EXECUTE FUNCTION %s()", name, table, predicate, name)).Error).To(Succeed())
		cleanup := func() {
			Expect(testDB.Exec(fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON %s", name, table)).Error).To(Succeed())
			Expect(testDB.Exec("DROP FUNCTION IF EXISTS " + name + "()").Error).To(Succeed())
		}
		DeferCleanup(cleanup)
		return cleanup
	}

	BeforeEach(func() {
		consumers = nil
		ctx, cancel = context.WithCancel(clog.WithLogger(context.Background(), logger))
		buyer = model.User{ID: uuid.New(), UserName: "outbox-" + uuid.NewString()[:8], Email: uuid.NewString() + "@example.test", UserType: model.UserTypeBuyer, Status: model.UserStatusActive}
		seller = model.User{ID: uuid.New(), UserName: "seller-" + uuid.NewString()[:8], Email: uuid.NewString() + "@example.test", UserType: model.UserTypeSeller, Status: model.UserStatusActive}
		Expect(testDB.Create(&buyer).Error).To(Succeed())
		Expect(testDB.Create(&seller).Error).To(Succeed())
		Expect(testDB.Create(&model.UserWallet{UserID: buyer.ID, Balance: decimal.NewFromInt(500)}).Error).To(Succeed())
		Expect(testDB.Create(&model.UserWallet{UserID: seller.ID, Balance: decimal.Zero}).Error).To(Succeed())
		p = model.Product{ID: uuid.New(), SellerID: seller.ID, Name: "Outbox", Description: "fixture", Price: decimal.NewFromInt(100), Stock: 10, Status: model.ProductStatusActive, Version: 1}
		Expect(testDB.Create(&p).Error).To(Succeed())
		template = model.CouponTemplate{ID: uuid.New(), Name: "Outbox", Type: model.CouponTypeFixed, DiscountValue: decimal.NewFromInt(10), TotalQty: 10, RemainingQty: 10, PerUserLimit: 1, StartTime: time.Now().Add(-time.Hour), EndTime: time.Now().Add(time.Hour), Status: model.CouponStatusActive}
		Expect(testDB.Create(&template).Error).To(Succeed())
		couponRecord = model.UserCoupon{ID: uuid.New(), UserID: buyer.ID, TemplateID: template.ID, Status: model.UserCouponStatusUnused, ExpireTime: time.Now().Add(time.Hour)}
		Expect(testDB.Create(&couponRecord).Error).To(Succeed())
		var err error
		connection, err = amqp.Dial(testRabbitMQURL)
		Expect(err).NotTo(HaveOccurred())
		channel, err = connection.Channel()
		Expect(err).NotTo(HaveOccurred())
		cfg = testOrderMQConfig
		prefix := "task004-" + uuid.NewString()
		cfg.Exchange, cfg.ConsumerQueue, cfg.DelayQueue = prefix+"-exchange", prefix+"-consumer", prefix+"-delay"
		cfg.TTLMs = 60000
		repo = order.NewRepository(testDB, channel, &cfg)
		Expect(repo.SetupMQ(&cfg)).To(Succeed())
		metrics, err := order.NewMetrics(otel.Meter("task004"))
		Expect(err).NotTo(HaveOccurred())
		svc = order.NewService(testDB, repo, product.NewRepository(testDB), coupon.NewRepository(testDB), wallet.NewRepository(testDB, testRedis), metrics)
		publisher = order.NewTimeoutPublisher(timeoutTestMQConfig(), cfg.ConsumerQueue)
		worker = order.NewTimeoutWorker(repo, publisher, metrics)
		router = gin.New()
		router.Use(contextx.SetConfig(&config.AppConfig{}))
		router.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(identity.SetAccountInfo(ctx, &identity.AccountInfo{AccountId: buyer.ID, SessionID: "task004"}))
		})
		router.POST("/orders", order.NewHandler(svc).CreateOrder)
	})

	AfterEach(func() {
		cancel()
		background.Wait()
		for _, consumer := range consumers {
			Eventually(consumer.Ready, 6*time.Second).Should(BeFalse())
		}
		publisher.Close()
		// Separate admin connection remains usable even if the test closed its channel.
		admin, err := amqp.Dial(testRabbitMQURL)
		Expect(err).NotTo(HaveOccurred())
		adminCh, err := admin.Channel()
		Expect(err).NotTo(HaveOccurred())
		_, _ = adminCh.QueueDelete(cfg.ConsumerQueue, false, false, false)
		_, _ = adminCh.QueueDelete(cfg.DelayQueue, false, false, false)
		_ = adminCh.ExchangeDelete(cfg.Exchange, false, false)
		_ = admin.Close()
		_ = connection.Close()
		Expect(testDB.Exec("DELETE FROM order_timeout_outbox WHERE order_id IN (SELECT id FROM orders WHERE user_id = ?)", buyer.ID).Error).To(Succeed())
		Expect(testDB.Where("user_id = ?", buyer.ID).Delete(&model.Order{}).Error).To(Succeed())
		Expect(testDB.Where("product_id = ?", p.ID).Delete(&model.StockChangeLog{}).Error).To(Succeed())
		Expect(testDB.Delete(&p).Error).To(Succeed())
		Expect(testDB.Delete(&couponRecord).Error).To(Succeed())
		Expect(testDB.Delete(&template).Error).To(Succeed())
		Expect(testDB.Where("user_id IN ?", []uuid.UUID{buyer.ID, seller.ID}).Delete(&model.WalletLog{}).Error).To(Succeed())
		Expect(testDB.Where("user_id IN ?", []uuid.UUID{buyer.ID, seller.ID}).Delete(&model.UserWallet{}).Error).To(Succeed())
		Expect(testDB.Unscoped().Where("id IN ?", []uuid.UUID{buyer.ID, seller.ID}).Delete(&model.User{}).Error).To(Succeed())
	})

	It("TASK003Legacy 发布失败后订单已提交，同键重试不补发且到期仍占资源", func() {
		if os.Getenv("TASK003_LEGACY_BASELINE") != "1" {
			Skip("historical reproduction requires the documented legacy CreateOrder overlay")
		}
		// Shorten only this fixture's queue TTL and order deadline.
		_, err := channel.QueueDelete(cfg.DelayQueue, false, false, false)
		Expect(err).NotTo(HaveOccurred())
		cfg.TTLMs = 300
		Expect(repo.SetupMQ(&cfg)).To(Succeed())
		recorded := &recordedOrderCreate{Service: svc}
		router = gin.New()
		router.Use(contextx.SetConfig(&config.AppConfig{}))
		router.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(identity.SetAccountInfo(ctx, &identity.AccountInfo{AccountId: buyer.ID, SessionID: "task003"}))
		})
		router.POST("/orders", order.NewHandler(recorded).CreateOrder)
		Expect(channel.Close()).To(Succeed())
		key := uuid.NewString()
		response, o := create(key, 2)
		Expect(response.Code).To(Equal(errno.ErrInternalServer.FullCode()))
		Expect(recorded.createErr).To(HaveOccurred())
		Expect(recorded.createErr.Error()).To(ContainSubstring("订单已创建但超时调度失败"))
		Expect(o).NotTo(BeNil())
		Expect(o.Status).To(Equal(model.OrderStatusProcessing))
		expectResources(8, model.UserCouponStatusUsed)
		var used model.UserCoupon
		Expect(testDB.Take(&used, "id = ?", couponRecord.ID).Error).To(Succeed())
		Expect(used.UsedOrderID).NotTo(BeNil())
		Expect(*used.UsedOrderID).To(Equal(o.ID))
		channel, err = connection.Channel()
		Expect(err).NotTo(HaveOccurred())
		probeQueues := func() {
			for _, name := range []string{cfg.DelayQueue, cfg.ConsumerQueue} {
				q, err := channel.QueueInspect(name)
				Expect(err).NotTo(HaveOccurred())
				Expect(q.Messages).To(BeZero())
			}
		}
		probeQueues()
		repo = order.NewRepository(testDB, channel, &cfg)
		metrics, err := order.NewMetrics(otel.Meter("task003"))
		Expect(err).NotTo(HaveOccurred())
		svc = order.NewService(testDB, repo, product.NewRepository(testDB), coupon.NewRepository(testDB), wallet.NewRepository(testDB, testRedis), metrics)
		retryRouter := gin.New()
		retryRouter.Use(contextx.SetConfig(&config.AppConfig{}))
		retryRouter.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(identity.SetAccountInfo(ctx, &identity.AccountInfo{AccountId: buyer.ID, SessionID: "task003"}))
		})
		retryRouter.POST("/orders", order.NewHandler(svc).CreateOrder)
		router = retryRouter
		retry, repeated := create(key, 2)
		Expect(retry.Code).To(Equal(errno.OK.FullCode()))
		Expect(repeated.ID).To(Equal(o.ID))
		Expect(repeated.PaymentDeadline).To(Equal(o.PaymentDeadline))
		probeQueues()
		handler := order.NewMqHandler(svc)
		Expect(handler.ListenTimeout(ctx, channel, cfg.ConsumerQueue)).To(Succeed())
		Eventually(func() bool { return time.Now().After(o.PaymentDeadline) }, 3*time.Second).Should(BeTrue())
		Consistently(func() model.OrderStatus { return loadOrder(o.ID).Status }, time.Second, 25*time.Millisecond).Should(Equal(model.OrderStatusProcessing))
		Expect(loadOrder(o.ID).ClosedAt).To(BeNil())
		expectResources(8, model.UserCouponStatusUsed)
		probeQueues()
		GinkgoWriter.Printf("TASK003 HTTP first=%s retry=%s order=%s stock=8 coupon=used queues=0 overdue_order=processing\n", response.Code, retry.Code, o.ID)
	})

	It("MQ 发布通道关闭时 HTTP 下单仍成功并原子保存事件", func() {
		Expect(channel.Close()).To(Succeed())
		o := createOrder()
		event := loadEvent(o.ID)
		Expect(event.DueAt.Equal(o.PaymentDeadline)).To(BeTrue())
		Expect(event.NextAttemptAt.Equal(o.PaymentDeadline)).To(BeTrue())
		Expect(event.CompletedAt).To(BeNil())
		expectResources(8, model.UserCouponStatusUsed)
		response, repeated := create(o.IdempotencyKey, 2)
		Expect(response.Code).To(Equal(errno.OK.FullCode()))
		Expect(repeated.ID).To(Equal(o.ID))
		Expect(repeated.PaymentDeadline.Equal(o.PaymentDeadline)).To(BeTrue())
		var count int64
		Expect(testDB.Model(&model.OrderTimeoutOutbox{}).Where("order_id = ?", o.ID).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(1)))
	})

	It("Outbox 插入失败时订单库存和优惠券一起回滚", func() {
		constraint := "reject_outbox_" + uuid.NewString()[:8]
		// NOT VALID exempts existing rows, while rejecting newly inserted events.
		Expect(testDB.Exec("ALTER TABLE order_timeout_outbox ADD CONSTRAINT " + constraint + " CHECK (false) NOT VALID").Error).To(Succeed())
		DeferCleanup(func() {
			Expect(testDB.Exec("ALTER TABLE order_timeout_outbox DROP CONSTRAINT IF EXISTS " + constraint).Error).To(Succeed())
		})
		response, o := create(uuid.NewString(), 2)
		Expect(response.Code).To(Equal(errno.ErrInternalServer.FullCode()))
		Expect(o).To(BeNil())
		expectResources(10, model.UserCouponStatusUnused)
		var logs int64
		Expect(testDB.Model(&model.StockChangeLog{}).Where("product_id = ?", p.ID).Count(&logs).Error).To(Succeed())
		Expect(logs).To(BeZero())
	})

	It("并发同键请求只提交一个订单和事件，参数冲突被拒绝", func() {
		key := uuid.NewString()
		results := make(chan Response, 5)
		var requests sync.WaitGroup
		for range cap(results) {
			requests.Add(1)
			go func() { defer requests.Done(); defer GinkgoRecover(); r, _ := create(key, 2); results <- r }()
		}
		requests.Wait()
		Expect(results).To(HaveLen(5))
		close(results)
		for response := range results {
			Expect(response.Code).To(Equal(errno.OK.FullCode()))
		}
		var orders []model.Order
		Expect(testDB.Where("idempotency_key = ?", key).Find(&orders).Error).To(Succeed())
		Expect(orders).To(HaveLen(1))
		var count int64
		Expect(testDB.Model(&model.OrderTimeoutOutbox{}).Where("order_id = ?", orders[0].ID).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(1)))
		response, _ := create(key, 1)
		Expect(response.Code).To(Equal(errno.ErrInvalidParam.FullCode()))
		expectResources(8, model.UserCouponStatusUsed)
	})

	It("未到期不投递，到期后直接收到稳定 ID 的持久消息", func() {
		o := createOrder()
		count, err := worker.ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(count).To(BeZero())
		makeDue(o)
		_, err = worker.ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		delivery, ok, err := channel.Get(cfg.ConsumerQueue, false)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeTrue())
		Expect(string(delivery.Body)).To(Equal(o.ID.String()))
		event := loadEvent(o.ID)
		Expect(delivery.MessageId).To(Equal(event.ID.String()))
		Expect(delivery.DeliveryMode).To(Equal(uint8(amqp.Persistent)))
		Expect(event.LastPublishedAt).NotTo(BeNil())
		Expect(event.CompletedAt).To(BeNil())
		Expect(delivery.Nack(false, true)).To(Succeed())
		startConsumer()
		waitClosed(o.ID)
	})

	It("自然到期后由重新创建的 Worker 自动关单，截止前资源不释放", func() {
		cfg.TTLMs = 3000
		// RabbitMQ queue arguments are immutable; recreate this fixture's empty queue.
		_, err := channel.QueueDelete(cfg.DelayQueue, false, false, false)
		Expect(err).NotTo(HaveOccurred())
		Expect(repo.SetupMQ(&cfg)).To(Succeed())
		o := createOrder()
		startConsumer()
		// A fresh worker reads persisted work without a client replay or in-memory notification.
		restartedPublisher := order.NewTimeoutPublisher(timeoutTestMQConfig(), cfg.ConsumerQueue)
		defer restartedPublisher.Close()
		restarted := order.NewTimeoutWorker(repo, restartedPublisher, nil)
		runCtx, stop := context.WithCancel(ctx)
		var done sync.WaitGroup
		done.Add(1)
		go func() { defer done.Done(); restarted.Run(runCtx) }()
		defer func() { stop(); done.Wait() }()
		Consistently(func() model.OrderStatus {
			return loadOrder(o.ID).Status
		}, 300*time.Millisecond, 25*time.Millisecond).Should(Equal(model.OrderStatusProcessing))
		expectResources(8, model.UserCouponStatusUsed)
		waitClosed(o.ID)
		Expect(loadOrder(o.ID).ClosedAt.Before(o.PaymentDeadline)).To(BeFalse())
	})

	It("不可路由持续失败后恢复，无需客户端重试即可自动关单", func() {
		o := createOrder()
		makeDue(o)
		_, err := channel.QueueDelete(cfg.ConsumerQueue, false, false, false)
		Expect(err).NotTo(HaveOccurred())
		_, err = worker.ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		failed := loadEvent(o.ID)
		Expect(failed.LastError).To(ContainSubstring("unroutable"))
		Expect(failed.CompletedAt).To(BeNil())
		Expect(failed.LeaseToken).To(BeNil())
		expectResources(8, model.UserCouponStatusUsed)
		startConsumer()
		startWorker()
		waitClosed(o.ID)
	})

	It("消费者耗尽本次重试后，未完成 Outbox 仍能恢复关单", func() {
		o := createOrder()
		makeDue(o)
		removeFault := rejectUpdate("user_coupon", fmt.Sprintf("OLD.id = '%s'::uuid", couponRecord.ID))
		failures := make(chan error, 8)
		processor := observedTimeoutProcessor(func(opCtx context.Context, id uuid.UUID) error {
			err := svc.HandleOrderTimeout(opCtx, id)
			if err != nil {
				failures <- err
			}
			return err
		})
		consumerCh, err := connection.Channel()
		Expect(err).NotTo(HaveOccurred())
		defer consumerCh.Close()
		Expect(order.NewMqHandler(processor).ListenTimeout(ctx, consumerCh, cfg.ConsumerQueue)).To(Succeed())
		_, err = worker.ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		// One initial attempt and three retries all fail before recovery.
		for range 4 {
			Eventually(failures, 5*time.Second).Should(Receive(HaveOccurred()))
		}
		Expect(loadOrder(o.ID).Status).To(Equal(model.OrderStatusProcessing))
		Expect(loadEvent(o.ID).CompletedAt).To(BeNil())
		expectResources(8, model.UserCouponStatusUsed)
		removeFault()
		// Make the persisted retry due without creating another event or calling CreateOrder.
		Expect(testDB.Exec("UPDATE order_timeout_outbox SET next_attempt_at = clock_timestamp() WHERE order_id = ?", o.ID).Error).To(Succeed())
		startWorker()
		waitClosed(o.ID)
	})

	It("真实 broker 接收但发布确认丢失时事件保留，恢复后幂等关单", func() {
		o := createOrder()
		makeDue(o)
		proxyConfig, dropped, stopProxy := timeoutConfirmLossProxy(timeoutTestMQConfig())
		defer stopProxy()
		lostConfirmPublisher := order.NewTimeoutPublisher(proxyConfig, cfg.ConsumerQueue)
		defer lostConfirmPublisher.Close()
		_, err := order.NewTimeoutWorker(repo, lostConfirmPublisher, nil).ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		Eventually(dropped, time.Second).Should(Receive(), "真实 RabbitMQ 已发出本次发布确认")
		event := loadEvent(o.ID)
		Expect(event.LastError).NotTo(BeEmpty())
		Expect(event.LastPublishedAt).To(BeNil())
		Expect(event.CompletedAt).To(BeNil())
		queued, err := channel.QueueInspect(cfg.ConsumerQueue)
		Expect(err).NotTo(HaveOccurred())
		Expect(queued.Messages).To(Equal(1))
		// A normal publisher retries the same stable event, producing duplicates.
		Expect(testDB.Exec("UPDATE order_timeout_outbox SET next_attempt_at = clock_timestamp() WHERE order_id = ?", o.ID).Error).To(Succeed())
		_, err = worker.ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		startConsumer()
		waitClosed(o.ID)
		Expect(svc.HandleOrderTimeout(ctx, o.ID)).To(Succeed())
		expectResources(10, model.UserCouponStatusUnused)
	})

	It("消费队列被删除后自动重建订阅并继续消费", func() {
		handler := startConsumer()
		Expect(handler.Ready()).To(BeTrue())
		_, err := channel.QueueDelete(cfg.ConsumerQueue, false, false, false)
		Expect(err).NotTo(HaveOccurred())
		Eventually(func() int {
			probe, err := connection.Channel()
			if err != nil {
				return 0
			}
			defer probe.Close()
			q, err := probe.QueueInspect(cfg.ConsumerQueue)
			if err != nil {
				return 0
			}
			return q.Consumers
		}, 5*time.Second, 100*time.Millisecond).Should(BeNumerically(">", 0))
		Expect(handler.Ready()).To(BeTrue())
		o := createOrder()
		makeDue(o)
		startWorker()
		waitClosed(o.ID)
	})

	It("并发 Worker 只能领取一次，租约过期接管后拒绝旧回写", func() {
		o := createOrder()
		makeDue(o)
		results := make(chan *model.OrderTimeoutOutbox, 2)
		errs := make(chan error, 2)
		var claims sync.WaitGroup
		for range 2 {
			claims.Add(1)
			go func() { defer claims.Done(); event, err := repo.ClaimTimeoutOutbox(ctx); results <- event; errs <- err }()
		}
		claims.Wait()
		close(results)
		close(errs)
		for err := range errs {
			Expect(err).NotTo(HaveOccurred())
		}
		var claimed []*model.OrderTimeoutOutbox
		for event := range results {
			if event != nil {
				claimed = append(claimed, event)
			}
		}
		Expect(claimed).To(HaveLen(1))
		old := claimed[0]
		Expect(testDB.Exec("UPDATE order_timeout_outbox SET lease_until = clock_timestamp() - interval '1 second' WHERE id = ?", old.ID).Error).To(Succeed())
		takeover, err := repo.ClaimTimeoutOutbox(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(takeover).NotTo(BeNil())
		Expect(takeover.LeaseToken).NotTo(Equal(old.LeaseToken))
		before := loadEvent(o.ID)
		Expect(repo.RecordTimeoutPublish(ctx, old, errors.New("late failure"))).To(Succeed())
		Expect(loadEvent(o.ID)).To(Equal(before))
		Expect(repo.RecordTimeoutPublish(ctx, takeover, nil)).To(Succeed())
		Expect(loadEvent(o.ID).LastPublishedAt).NotTo(BeNil())
	})

	It("提前消息撤销旧租约，迟到的成功回写不推迟原截止时间", func() {
		o := createOrder()
		event := loadEvent(o.ID)
		token := uuid.New()
		Expect(testDB.Model(&event).Updates(map[string]any{"lease_token": token, "lease_until": time.Now().Add(time.Minute), "next_attempt_at": time.Now().Add(time.Hour)}).Error).To(Succeed())
		event = loadEvent(o.ID)
		Expect(svc.HandleOrderTimeout(ctx, o.ID)).To(Succeed())
		rearmed := loadEvent(o.ID)
		Expect(rearmed.LeaseToken).To(BeNil())
		Expect(rearmed.NextAttemptAt.Equal(o.PaymentDeadline)).To(BeTrue())
		Expect(repo.RecordTimeoutPublish(ctx, &event, nil)).To(Succeed())
		Expect(loadEvent(o.ID)).To(Equal(rearmed))
		Expect(loadOrder(o.ID).Status).To(Equal(model.OrderStatusProcessing))
		expectResources(8, model.UserCouponStatusUsed)
	})

	DescribeTable("关单任一步写入失败时整体回滚",
		func(table string) {
			o := createOrder()
			makeDue(o)
			predicate := fmt.Sprintf("OLD.id = '%s'::uuid", o.ID)
			switch table {
			case "products":
				predicate = fmt.Sprintf("OLD.id = '%s'::uuid", p.ID)
			case "user_coupon":
				predicate = fmt.Sprintf("OLD.id = '%s'::uuid", couponRecord.ID)
			case "order_timeout_outbox":
				predicate = fmt.Sprintf("OLD.order_id = '%s'::uuid AND NEW.completed_at IS NOT NULL", o.ID)
			}
			removeFault := rejectUpdate(table, predicate)
			Expect(svc.HandleOrderTimeout(ctx, o.ID)).NotTo(Succeed())
			Expect(loadOrder(o.ID).Status).To(Equal(model.OrderStatusProcessing))
			Expect(loadOrder(o.ID).ClosedAt).To(BeNil())
			Expect(loadEvent(o.ID).CompletedAt).To(BeNil())
			expectResources(8, model.UserCouponStatusUsed)
			removeFault()
			startConsumer()
			startWorker()
			waitClosed(o.ID)
		},
		Entry("订单状态", "orders"), Entry("库存", "products"),
		Entry("优惠券", "user_coupon"), Entry("事件完成", "order_timeout_outbox"),
	)

	It("发布成功后回写失败，租约到期再次发送仍只返资源一次", func() {
		o := createOrder()
		makeDue(o)
		removeFault := rejectUpdate("order_timeout_outbox", fmt.Sprintf("OLD.order_id = '%s'::uuid AND NEW.last_published_at IS NOT NULL", o.ID))
		_, err := worker.ProcessTimeoutEvents(ctx)
		Expect(err).To(HaveOccurred())
		pending := loadEvent(o.ID)
		Expect(pending.LeaseToken).NotTo(BeNil())
		Expect(pending.LastPublishedAt).To(BeNil())
		removeFault()
		Expect(testDB.Exec("UPDATE order_timeout_outbox SET lease_until = clock_timestamp() - interval '1 second' WHERE order_id = ?", o.ID).Error).To(Succeed())
		_, err = worker.ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		q, err := channel.QueueInspect(cfg.ConsumerQueue)
		Expect(err).NotTo(HaveOccurred())
		Expect(q.Messages).To(Equal(2))
		startConsumer()
		waitClosed(o.ID)
		closed := loadOrder(o.ID)
		Expect(svc.HandleOrderTimeout(ctx, o.ID)).To(Succeed())
		Expect(loadOrder(o.ID).ClosedAt).To(Equal(closed.ClosedAt))
		expectResources(10, model.UserCouponStatusUnused)
		var logs int64
		Expect(testDB.Model(&model.StockChangeLog{}).Where("product_id = ? AND reason = ?", p.ID, model.StockChangeTimeout).Count(&logs).Error).To(Succeed())
		Expect(logs).To(Equal(int64(1)))
	})

	It("发布期间不持数据库行锁，消费者完成后旧回写无效", func() {
		o := createOrder()
		makeDue(o)
		custom := timeoutPublisherFunc(func(_ context.Context, event *model.OrderTimeoutOutbox) error {
			opCtx, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			return svc.HandleOrderTimeout(opCtx, event.OrderID)
		})
		_, err := order.NewTimeoutWorker(repo, custom, nil).ProcessTimeoutEvents(ctx)
		Expect(err).NotTo(HaveOccurred())
		waitClosed(o.ID)
		Expect(loadEvent(o.ID).LastPublishedAt).To(BeNil())
	})

	It("支付和事件完成原子提交，完成事件失败时资金流水回滚", func() {
		o := createOrder()
		removeFault := rejectUpdate("order_timeout_outbox", fmt.Sprintf("OLD.order_id = '%s'::uuid AND NEW.completed_at IS NOT NULL", o.ID))
		_, err := svc.PayOrder(ctx, buyer.ID, "task004", o.ID)
		Expect(err).To(HaveOccurred())
		Expect(loadOrder(o.ID).Status).To(Equal(model.OrderStatusProcessing))
		var wallets []model.UserWallet
		Expect(testDB.Where("user_id IN ?", []uuid.UUID{buyer.ID, seller.ID}).Order("balance DESC").Find(&wallets).Error).To(Succeed())
		Expect(wallets).To(HaveLen(2))
		Expect(wallets[0].Balance.String()).To(Equal("500"))
		Expect(wallets[1].Balance.IsZero()).To(BeTrue())
		var logs int64
		Expect(testDB.Model(&model.WalletLog{}).Where("user_id IN ?", []uuid.UUID{buyer.ID, seller.ID}).Count(&logs).Error).To(Succeed())
		Expect(logs).To(BeZero())
		removeFault()
		_, err = svc.PayOrder(ctx, buyer.ID, "task004", o.ID)
		Expect(err).NotTo(HaveOccurred())
		Expect(loadEvent(o.ID).CompletedAt).NotTo(BeNil())
		Expect(svc.HandleOrderTimeout(ctx, o.ID)).To(Succeed())
		expectResources(8, model.UserCouponStatusUsed)
	})

	DescribeTable("缺少关单事件时支付或关单失败并回滚全部业务状态",
		func(closeOrder bool) {
			o := createOrder()
			if closeOrder {
				makeDue(o)
			}
			event := loadEvent(o.ID)
			Expect(testDB.Delete(&event).Error).To(Succeed())
			var err error
			if closeOrder {
				err = svc.HandleOrderTimeout(ctx, o.ID)
			} else {
				_, err = svc.PayOrder(ctx, buyer.ID, "task004-missing-event", o.ID)
			}
			Expect(err).To(HaveOccurred())
			stored := loadOrder(o.ID)
			Expect(stored.Status).To(Equal(model.OrderStatusProcessing))
			Expect(stored.PaidAt).To(BeNil())
			Expect(stored.ClosedAt).To(BeNil())
			expectResources(8, model.UserCouponStatusUsed)
			var buyerWallet, sellerWallet model.UserWallet
			Expect(testDB.Take(&buyerWallet, "user_id = ?", buyer.ID).Error).To(Succeed())
			Expect(testDB.Take(&sellerWallet, "user_id = ?", seller.ID).Error).To(Succeed())
			Expect(buyerWallet.Balance.Equal(decimal.NewFromInt(500))).To(BeTrue())
			Expect(sellerWallet.Balance.IsZero()).To(BeTrue())
			var logs int64
			Expect(testDB.Model(&model.WalletLog{}).Where("user_id IN ?", []uuid.UUID{buyer.ID, seller.ID}).Count(&logs).Error).To(Succeed())
			Expect(logs).To(BeZero())
			Expect(testDB.Model(&model.StockChangeLog{}).Where("product_id = ? AND reason = ?", p.ID, model.StockChangeTimeout).Count(&logs).Error).To(Succeed())
			Expect(logs).To(BeZero())
		},
		Entry("支付缺少事件", false), Entry("关单缺少事件", true),
	)

	It("等待订单锁后按数据库当前时间拒绝过期支付", func() {
		o := createOrder()
		tx := testDB.Begin()
		Expect(tx.Error).NotTo(HaveOccurred())
		defer tx.Rollback()
		Expect(tx.Exec("UPDATE orders SET payment_deadline = clock_timestamp() + interval '300 milliseconds' WHERE id = ?", o.ID).Error).To(Succeed())
		done := make(chan error, 1)
		go func() { _, err := svc.PayOrder(ctx, buyer.ID, "task004", o.ID); done <- err }()
		// PostgreSQL reports lock waiting, so the payment transaction has started.
		var pid int
		Expect(tx.Raw("SELECT pg_backend_pid()").Scan(&pid).Error).To(Succeed())
		Eventually(func() bool {
			var blocked bool
			_ = testDB.Raw("SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid)))", pid).Scan(&blocked).Error
			return blocked
		}, 2*time.Second, 10*time.Millisecond).Should(BeTrue())
		Expect(tx.Exec("SELECT pg_sleep(0.4)").Error).To(Succeed())
		Expect(tx.Commit().Error).To(Succeed())
		Eventually(done, 2*time.Second).Should(Receive(MatchError(errno.ErrOrderPaymentExpired)))
		Expect(loadOrder(o.ID).PaidAt).To(BeNil())
	})

	DescribeTable("支付和关单并发时按截止时间和订单行锁提交一致结果",
		func(expired bool) {
			o := createOrder()
			if expired {
				makeDue(o)
			}
			start := make(chan struct{})
			payment := make(chan error, 1)
			timeout := make(chan error, 1)
			go func() { <-start; _, err := svc.PayOrder(ctx, buyer.ID, "task004-race", o.ID); payment <- err }()
			go func() { <-start; timeout <- svc.HandleOrderTimeout(ctx, o.ID) }()
			close(start)
			var paymentErr error
			Eventually(payment, 5*time.Second).Should(Receive(&paymentErr))
			Eventually(timeout, 5*time.Second).Should(Receive(BeNil()))
			buyerBalance, sellerBalance := "310", "190"
			if expired {
				Expect(paymentErr).To(Or(MatchError(errno.ErrOrderPaymentExpired), MatchError(errno.ErrOrderPaymentStatusInvalid)))
				waitClosed(o.ID)
				buyerBalance, sellerBalance = "500", "0"
			} else {
				Expect(paymentErr).NotTo(HaveOccurred())
				Expect(loadOrder(o.ID).Status).To(Equal(model.OrderStatusPaid))
				Expect(loadEvent(o.ID).CompletedAt).NotTo(BeNil())
				expectResources(8, model.UserCouponStatusUsed)
			}
			var buyerWallet, sellerWallet model.UserWallet
			Expect(testDB.Take(&buyerWallet, "user_id = ?", buyer.ID).Error).To(Succeed())
			Expect(testDB.Take(&sellerWallet, "user_id = ?", seller.ID).Error).To(Succeed())
			Expect(buyerWallet.Balance.String()).To(Equal(buyerBalance))
			Expect(sellerWallet.Balance.String()).To(Equal(sellerBalance))
		},
		Entry("截止前支付成功", false), Entry("截止后拒绝支付并关单", true),
	)

})
