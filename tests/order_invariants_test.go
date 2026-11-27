package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"

	"e-commerce/internal/coupon"
	"e-commerce/internal/model"
	"e-commerce/internal/order"
	"e-commerce/internal/product"
	"e-commerce/internal/wallet"
	"e-commerce/pkg/errno"
	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/shopspring/decimal"
	"go.opentelemetry.io/otel"
	"golang.org/x/crypto/bcrypt"
)

func invariantRequest(method, path, token string, body any) Response {
	GinkgoHelper()
	raw, err := json.Marshal(body)
	Expect(err).NotTo(HaveOccurred())
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", token)
	// Login rate limits must not couple independently generated fixtures.
	req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", int(uuid.New()[0])+1)
	w := httptest.NewRecorder()
	testRouter.ServeHTTP(w, req)
	Expect(w.Code).To(Equal(http.StatusOK))
	var resp Response
	Expect(json.Unmarshal(w.Body.Bytes(), &resp)).To(Succeed())
	return resp
}

type observedTimeoutProcessor func(context.Context, uuid.UUID) error

func (process observedTimeoutProcessor) HandleOrderTimeout(ctx context.Context, orderID uuid.UUID) error {
	return process(ctx, orderID)
}

var _ = Describe("Order invariants", func() {
	var buyer, other model.User
	var p model.Product
	var token, otherToken string
	var template model.CouponTemplate
	var uc model.UserCoupon

	BeforeEach(func() {
		hash, err := bcrypt.GenerateFromPassword([]byte("test123456"), bcrypt.MinCost)
		Expect(err).NotTo(HaveOccurred())
		buyer = model.User{ID: uuid.New(), UserName: "inv-buyer-" + uuid.NewString()[:8], Email: uuid.NewString() + "@example.test", Password: string(hash)}
		other = model.User{ID: uuid.New(), UserName: "inv-other-" + uuid.NewString()[:8], Email: uuid.NewString() + "@example.test", Password: string(hash)}
		Expect(testDB.Create(&buyer).Error).To(Succeed())
		Expect(testDB.Create(&other).Error).To(Succeed())
		p = model.Product{ID: uuid.New(), SellerID: other.ID, Name: "Invariant product", Description: "fixture", Price: decimal.NewFromInt(100), Stock: 5, Status: model.ProductStatusActive, Version: 1}
		Expect(testDB.Create(&p).Error).To(Succeed())
		template = model.CouponTemplate{ID: uuid.New(), Name: "Invariant coupon", Type: model.CouponTypeFixed, DiscountValue: decimal.NewFromInt(10), TotalQty: 10, RemainingQty: 10, PerUserLimit: 1, StartTime: time.Now().Add(-time.Hour), EndTime: time.Now().Add(time.Hour), Status: model.CouponStatusActive}
		Expect(testDB.Create(&template).Error).To(Succeed())
		uc = model.UserCoupon{ID: uuid.New(), UserID: buyer.ID, TemplateID: template.ID, Status: model.UserCouponStatusUnused, ExpireTime: time.Now().Add(time.Hour)}
		Expect(testDB.Create(&uc).Error).To(Succeed())
		login := func(email string) string {
			r := invariantRequest(http.MethodPost, "/api/v1/auth/login", "", map[string]string{"email": email, "password": "test123456"})
			Expect(r.Code).To(Equal(errno.OK.FullCode()))
			var data loginData
			Expect(json.Unmarshal(r.Data, &data)).To(Succeed())
			Expect(data.AccessToken).NotTo(BeEmpty())
			return data.AccessToken
		}
		token, otherToken = login(buyer.Email), login(other.Email)
	})

	AfterEach(func() {
		// Only delete IDs created by this spec, never shared fixtures.
		Expect(testDB.Exec("DELETE FROM order_timeout_outbox WHERE order_id IN (SELECT id FROM orders WHERE user_id IN ?)", []uuid.UUID{buyer.ID, other.ID}).Error).To(Succeed())
		Expect(testDB.Where("user_id IN ?", []uuid.UUID{buyer.ID, other.ID}).Delete(&model.Order{}).Error).To(Succeed())
		Expect(testDB.Where("product_id = ?", p.ID).Delete(&model.StockChangeLog{}).Error).To(Succeed())
		Expect(testDB.Where("id = ?", p.ID).Delete(&model.Product{}).Error).To(Succeed())
		Expect(testDB.Where("id = ?", uc.ID).Delete(&model.UserCoupon{}).Error).To(Succeed())
		Expect(testDB.Unscoped().Where("id = ?", template.ID).Delete(&model.CouponTemplate{}).Error).To(Succeed())
		Expect(testDB.Where("user_id IN ?", []uuid.UUID{buyer.ID, other.ID}).Delete(&model.WalletLog{}).Error).To(Succeed())
		Expect(testDB.Where("user_id IN ?", []uuid.UUID{buyer.ID, other.ID}).Delete(&model.UserWallet{}).Error).To(Succeed())
		Expect(testDB.Unscoped().Where("id IN ?", []uuid.UUID{buyer.ID, other.ID}).Delete(&model.User{}).Error).To(Succeed())
	})

	create := func(key string, qty int, couponID string) Response {
		return invariantRequest(http.MethodPost, "/api/v1/order/create", token, map[string]any{"product_id": p.ID.String(), "quantity": qty, "idempotency_key": key, "coupon_id": couponID})
	}
	stock := func() int {
		GinkgoHelper()
		var current model.Product
		Expect(testDB.First(&current, "id = ?", p.ID).Error).To(Succeed())
		return current.Stock
	}
	findOrder := func(key string) model.Order {
		GinkgoHelper()
		var o model.Order
		Expect(testDB.First(&o, "idempotency_key = ?", key).Error).To(Succeed())
		return o
	}
	expireOrder := func(id uuid.UUID) {
		GinkgoHelper()
		Expect(testDB.Model(&model.Order{}).Where("id = ?", id).
			Update("payment_deadline", time.Now().Add(-time.Second)).Error).To(Succeed())
	}

	It("returns order details only to the owning user", func() {
		key := uuid.NewString()
		Expect(create(key, 2, "").Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)

		resp := invariantRequest(http.MethodGet, "/api/v1/order/"+o.ID.String(), token, nil)
		Expect(resp.Code).To(Equal(errno.OK.FullCode()))
		var detail struct {
			ID             string  `json:"id"`
			ProductID      string  `json:"product_id"`
			Quantity       int     `json:"quantity"`
			SnapshotTitle  string  `json:"snapshot_title"`
			SnapshotPrice  float64 `json:"snapshot_price"`
			DiscountAmount float64 `json:"discount_amount"`
			TotalAmount    float64 `json:"total_amount"`
			Status         int     `json:"status"`
			CreatedAt      string  `json:"created_at"`
			UpdatedAt      string  `json:"updated_at"`
			Refund         *any    `json:"refund"`
		}
		Expect(json.Unmarshal(resp.Data, &detail)).To(Succeed())
		Expect(detail.ID).To(Equal(o.ID.String()))
		Expect(detail.ProductID).To(Equal(p.ID.String()))
		Expect(detail.Quantity).To(Equal(2))
		Expect(detail.SnapshotTitle).To(Equal(p.Name))
		Expect(detail.SnapshotPrice).To(Equal(p.Price.InexactFloat64()))
		Expect(detail.DiscountAmount).To(BeZero())
		Expect(detail.TotalAmount).To(Equal(p.Price.Mul(decimal.NewFromInt(2)).InexactFloat64()))
		Expect(detail.Status).To(Equal(int(o.Status)))
		Expect(detail.CreatedAt).NotTo(BeEmpty())
		Expect(detail.UpdatedAt).NotTo(BeEmpty())
		Expect(detail.Refund).To(BeNil())

		otherUserResp := invariantRequest(http.MethodGet, "/api/v1/order/"+o.ID.String(), otherToken, nil)
		Expect(otherUserResp.Code).To(Equal(errno.ErrNotFoundRecord.FullCode()))
		missingOrderResp := invariantRequest(http.MethodGet, "/api/v1/order/"+uuid.NewString(), token, nil)
		Expect(missingOrderResp.Code).To(Equal(errno.ErrNotFoundRecord.FullCode()))
	})

	It("replays an exhausted-stock order without deducting twice", func() {
		key := uuid.NewString()
		Expect(create(key, 5, "").Code).To(Equal(errno.OK.FullCode()))
		Expect(create(key, 5, "").Code).To(Equal(errno.OK.FullCode()))
		Expect(stock()).To(Equal(0))
		var count int64
		Expect(testDB.Model(&model.Order{}).Where("idempotency_key = ?", key).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(1)))
	})

	It("does not oversell under simultaneous requests", func() {
		const attempts = 16
		results := make(chan error, attempts)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < attempts; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				results <- testOrderService.CreateOrder(context.Background(), buyer.ID, order.CreateOrderParam{ProductID: p.ID, Quantity: 1, IdempotencyKey: uuid.NewString()})
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		succeeded := 0
		for err := range results {
			if err == nil {
				succeeded++
			} else {
				Expect(errors.Is(err, errno.ErrProductStockInsufficient)).To(BeTrue(), "unexpected error: %v", err)
			}
		}
		Expect(succeeded).To(Equal(5))
		Expect(stock()).To(Equal(0))
		var count int64
		Expect(testDB.Model(&model.Order{}).Where("product_id = ?", p.ID).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(5)))
	})

	It("rolls inventory back when the coupon belongs to another user", func() {
		Expect(testDB.Model(&uc).Update("user_id", other.ID).Error).To(Succeed())
		Expect(create(uuid.NewString(), 2, uc.ID.String()).Code).NotTo(Equal(errno.OK.FullCode()))
		Expect(stock()).To(Equal(5))
		var count int64
		Expect(testDB.Model(&model.Order{}).Where("product_id = ?", p.ID).Count(&count).Error).To(Succeed())
		Expect(count).To(BeZero())
	})

	It("links the used coupon to the real order and replays coupon orders", func() {
		key := uuid.NewString()
		Expect(create(key, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)
		var used model.UserCoupon
		Expect(testDB.First(&used, "id = ?", uc.ID).Error).To(Succeed())
		Expect(used.UsedOrderID).NotTo(BeNil())
		Expect(*used.UsedOrderID).To(Equal(o.ID))
		Expect(o.DiscountAmount.Equal(decimal.NewFromInt(10))).To(BeTrue())
		Expect(create(key, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		Expect(stock()).To(Equal(3))
	})

	It("returns stock and coupon exactly once on repeated timeout", func() {
		key := uuid.NewString()
		Expect(create(key, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)
		expireOrder(o.ID)
		for i := 0; i < 3; i++ {
			Expect(testOrderService.HandleOrderTimeout(context.Background(), o.ID)).To(Succeed())
		}
		Expect(stock()).To(Equal(5))
		Expect(findOrder(key).Status).To(Equal(model.OrderStatusTimeout))
		var returned model.UserCoupon
		Expect(testDB.First(&returned, "id = ?", uc.ID).Error).To(Succeed())
		Expect(returned.Status).To(Equal(model.UserCouponStatusUnused))
		Expect(returned.UsedOrderID).To(BeNil())
		var count int64
		Expect(testDB.Model(&model.StockChangeLog{}).Where("product_id = ? AND reason = ?", p.ID, model.StockChangeTimeout).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(1)))
	})

	It("超时消息早于截止时间到达时不会提前关单", func() {
		key := uuid.NewString()
		Expect(create(key, 2, "").Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)

		// 截止时间未到：消息提前到达时不能关单，库存保持原状。
		Expect(testOrderService.HandleOrderTimeout(context.Background(), o.ID)).To(Succeed())
		Expect(findOrder(key).Status).To(Equal(model.OrderStatusProcessing))
		Expect(stock()).To(Equal(3))

		// 截止时间过后再次投递，正常关闭并释放库存。
		expireOrder(o.ID)
		Expect(testOrderService.HandleOrderTimeout(context.Background(), o.ID)).To(Succeed())
		Expect(findOrder(key).Status).To(Equal(model.OrderStatusTimeout))
		Expect(stock()).To(Equal(5))
	})

	It("已支付订单收到超时消息不关闭也不返还资源", func() {
		key := uuid.NewString()
		Expect(create(key, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)
		paidAt := time.Now().Add(-time.Minute)
		Expect(testDB.Model(&model.Order{}).Where("id = ?", o.ID).
			Updates(map[string]any{"status": model.OrderStatusPaid, "paid_at": paidAt}).Error).To(Succeed())
		expireOrder(o.ID)

		Expect(testOrderService.HandleOrderTimeout(context.Background(), o.ID)).To(Succeed())

		var stored model.Order
		Expect(testDB.First(&stored, "id = ?", o.ID).Error).To(Succeed())
		Expect(stored.Status).To(Equal(model.OrderStatusPaid))
		Expect(stored.PaidAt).NotTo(BeNil())
		Expect(stored.ClosedAt).To(BeNil())
		Expect(stock()).To(Equal(3))
		var used model.UserCoupon
		Expect(testDB.First(&used, "id = ?", uc.ID).Error).To(Succeed())
		Expect(used.Status).To(Equal(model.UserCouponStatusUsed))
	})

	It("提前超时消息重新安排 Outbox 后到期自动关单", func() {
		Expect(testDB.Model(&model.Product{}).Where("id = ?", p.ID).
			Update("stock", 3).Error).To(Succeed())
		o := model.Order{
			ID: uuid.New(), UserID: buyer.ID, SellerID: other.ID, ProductId: p.ID,
			Quantity: 2, SnapshotTitle: p.Name, SnapshotPrice: p.Price,
			PayableAmount: p.Price.Mul(decimal.NewFromInt(2)),
			Status:        model.OrderStatusProcessing,
			// 先于队列 30s TTL 到期，确保消费时是提前消息。
			PaymentDeadline: time.Now().Add(10 * time.Second),
			IdempotencyKey:  uuid.NewString(),
		}
		Expect(testDB.Create(&o).Error).To(Succeed())
		outboxRepo := order.NewRepository(testDB, mqCh, &testOrderMQConfig)
		Expect(outboxRepo.CreateTimeoutOutbox(context.Background(), &o)).To(Succeed())
		outboxPublisher := order.NewTimeoutPublisher(timeoutTestMQConfig(), testOrderMQConfig.ConsumerQueue)
		defer outboxPublisher.Close()
		workerCtx, stopWorker := context.WithCancel(context.Background())
		var workerDone sync.WaitGroup
		workerDone.Add(1)
		go func() {
			defer workerDone.Done()
			order.NewTimeoutWorker(outboxRepo, outboxPublisher, nil).Run(workerCtx)
		}()
		defer func() { stopWorker(); workerDone.Wait() }()

		consumerConn, err := amqp.Dial(testRabbitMQURL)
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = consumerConn.Close() }()
		consumerCh, err := consumerConn.Channel()
		Expect(err).NotTo(HaveOccurred())
		consumerCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		Expect(order.NewMqHandler(testOrderService).ListenTimeout(consumerCtx, consumerCh, testOrderMQConfig.ConsumerQueue)).
			To(Succeed())

		pubConn, err := amqp.Dial(testRabbitMQURL)
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = pubConn.Close() }()
		pubCh, err := pubConn.Channel()
		Expect(err).NotTo(HaveOccurred())
		Expect(pubCh.PublishWithContext(context.Background(), "", testOrderMQConfig.ConsumerQueue,
			false, false, amqp.Publishing{
				DeliveryMode: amqp.Persistent,
				Body:         []byte(o.ID.String()),
			})).To(Succeed())

		Eventually(func() model.OrderStatus {
			var current model.Order
			if err := testDB.First(&current, "id = ?", o.ID).Error; err != nil {
				return -1
			}
			return current.Status
		}, 2*time.Second, 100*time.Millisecond).Should(Equal(model.OrderStatusProcessing))

		Eventually(func() model.OrderStatus {
			var current model.Order
			if err := testDB.First(&current, "id = ?", o.ID).Error; err != nil {
				return -1
			}
			return current.Status
		}, 40*time.Second, 500*time.Millisecond).Should(Equal(model.OrderStatusTimeout))

		var stored model.Order
		Expect(testDB.First(&stored, "id = ?", o.ID).Error).To(Succeed())
		Expect(stored.ClosedAt).NotTo(BeNil())
		Expect(stored.PaidAt).To(BeNil())
		Expect(stock()).To(Equal(5))
	})

	It("提前消息没有延迟队列时通过 Outbox 恢复关单", func() {
		Expect(testDB.Model(&model.Product{}).Where("id = ?", p.ID).Update("stock", 3).Error).To(Succeed())
		o := model.Order{
			ID: uuid.New(), UserID: buyer.ID, SellerID: other.ID, ProductId: p.ID,
			Quantity: 2, SnapshotTitle: p.Name, SnapshotPrice: p.Price,
			PayableAmount: p.Price.Mul(decimal.NewFromInt(2)),
			Status:        model.OrderStatusProcessing, PaymentDeadline: time.Now().Add(time.Hour),
			IdempotencyKey: uuid.NewString(),
		}
		Expect(testDB.Create(&o).Error).To(Succeed())

		conn, err := amqp.Dial(testRabbitMQURL)
		Expect(err).NotTo(HaveOccurred())
		defer func() { _ = conn.Close() }()
		ch, err := conn.Channel()
		Expect(err).NotTo(HaveOccurred())
		cfg := testOrderMQConfig
		prefix := "unroutable-timeout-" + uuid.NewString()
		cfg.ConsumerQueue, cfg.DelayQueue = prefix+"-consumer", prefix+"-delay"
		// Only the exclusive consumer queue exists, so the early republish is unroutable.
		_, err = ch.QueueDeclare(cfg.ConsumerQueue, false, true, true, false, nil)
		Expect(err).NotTo(HaveOccurred())
		metrics, err := order.NewMetrics(otel.Meter("mq-invariants"))
		Expect(err).NotTo(HaveOccurred())
		repo := order.NewRepository(testDB, ch, &cfg)
		Expect(repo.CreateTimeoutOutbox(context.Background(), &o)).To(Succeed())
		svc := order.NewService(testDB, repo, product.NewRepository(testDB), coupon.NewRepository(testDB), wallet.NewRepository(testDB, testRedis), metrics)

		firstAttempt := make(chan struct{})
		var first sync.Once
		processor := observedTimeoutProcessor(func(ctx context.Context, id uuid.UUID) error {
			err := svc.HandleOrderTimeout(ctx, id)
			first.Do(func() { close(firstAttempt) })
			return err
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		Expect(order.NewMqHandler(processor).ListenTimeout(ctx, ch, cfg.ConsumerQueue)).To(Succeed())
		Expect(ch.PublishWithContext(ctx, "", cfg.ConsumerQueue, false, false, amqp.Publishing{
			Body: []byte(o.ID.String()),
		})).To(Succeed())

		Eventually(firstAttempt, 5*time.Second).Should(BeClosed(), "提前消息必须实际被消费")
		Expect(findOrder(o.IdempotencyKey).Status).To(Equal(model.OrderStatusProcessing))
		Expect(stock()).To(Equal(3))

		expireOrder(o.ID)
		Expect(testDB.Exec("UPDATE order_timeout_outbox SET due_at = clock_timestamp() - interval '1 second', next_attempt_at = clock_timestamp() - interval '1 second' WHERE order_id = ?", o.ID).Error).To(Succeed())
		publisher := order.NewTimeoutPublisher(timeoutTestMQConfig(), cfg.ConsumerQueue)
		defer publisher.Close()
		workerCtx, stopWorker := context.WithCancel(ctx)
		var workerDone sync.WaitGroup
		workerDone.Add(1)
		go func() { defer workerDone.Done(); order.NewTimeoutWorker(repo, publisher, metrics).Run(workerCtx) }()
		defer func() { stopWorker(); workerDone.Wait() }()
		Eventually(func() (model.OrderStatus, error) {
			var current model.Order
			err := testDB.First(&current, "id = ?", o.ID).Error
			return current.Status, err
		}, 5*time.Second, 25*time.Millisecond).Should(Equal(model.OrderStatusTimeout),
			"提前消息应保存关单任务，由 Outbox 到期恢复，不能依赖延迟队列")
		Expect(stock()).To(Equal(5))
	})

	It("does not return a completed order's coupon or inventory", func() {
		key := uuid.NewString()
		Expect(create(key, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)
		Expect(testDB.Model(&model.Order{}).Where("id = ?", o.ID).Update("status", model.OrderStatusCompleted).Error).To(Succeed())
		Expect(testOrderService.HandleOrderTimeout(context.Background(), o.ID)).To(Succeed())
		Expect(stock()).To(Equal(3))
		var used model.UserCoupon
		Expect(testDB.First(&used, "id = ?", uc.ID).Error).To(Succeed())
		Expect(used.Status).To(Equal(model.UserCouponStatusUsed))
	})

	It("does not expose another user's orders", func() {
		Expect(create(uuid.NewString(), 1, "").Code).To(Equal(errno.OK.FullCode()))
		r := invariantRequest(http.MethodGet, "/api/v1/order/list?page_num=1&page_size=20", otherToken, nil)
		Expect(r.Code).To(Equal(errno.OK.FullCode()))
		var list listOrdersResponse
		Expect(json.Unmarshal(r.Data, &list)).To(Succeed())
		Expect(list.Total).To(BeZero())
		Expect(list.Orders).To(BeEmpty())
	})

	It("订单列表只返回当前账号的订单", func() {
		keyA1, keyA2, keyB := uuid.NewString(), uuid.NewString(), uuid.NewString()
		Expect(create(keyA1, 1, "").Code).To(Equal(errno.OK.FullCode()))
		Expect(create(keyA2, 1, "").Code).To(Equal(errno.OK.FullCode()))
		Expect(invariantRequest(http.MethodPost, "/api/v1/order/create", otherToken, map[string]any{
			"product_id": p.ID.String(), "quantity": 1, "idempotency_key": keyB,
		}).Code).To(Equal(errno.OK.FullCode()))

		wantBuyer := map[uuid.UUID]bool{findOrder(keyA1).ID: true, findOrder(keyA2).ID: true}
		wantOther := map[uuid.UUID]bool{findOrder(keyB).ID: true}

		assertList := func(token string, want map[uuid.UUID]bool) {
			GinkgoHelper()
			r := invariantRequest(http.MethodGet, "/api/v1/order/list?page_num=1&page_size=20", token, nil)
			Expect(r.Code).To(Equal(errno.OK.FullCode()))
			var list listOrdersResponse
			Expect(json.Unmarshal(r.Data, &list)).To(Succeed())
			Expect(list.Total).To(Equal(int64(len(want))))
			Expect(list.Orders).To(HaveLen(len(want)))
			for _, o := range list.Orders {
				id, err := uuid.Parse(o.ID)
				Expect(err).NotTo(HaveOccurred())
				Expect(want[id]).To(BeTrue(), "列表返回了不属于当前账号的订单 %s", o.ID)
			}
		}
		assertList(token, wantBuyer)
		assertList(otherToken, wantOther)
	})

	It("非买家账号不能调用订单详情", func() {
		key := uuid.NewString()
		Expect(create(key, 1, "").Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)

		hash, err := bcrypt.GenerateFromPassword([]byte("seller-gate-pass"), bcrypt.MinCost)
		Expect(err).NotTo(HaveOccurred())
		seller := model.User{
			ID: uuid.New(), UserName: "gate-seller-" + uuid.NewString()[:8],
			Email: uuid.NewString() + "@example.com", Password: string(hash),
			UserType: model.UserTypeSeller, Status: model.UserStatusActive, SellerName: "门禁商家",
		}
		Expect(testDB.Create(&seller).Error).To(Succeed())
		DeferCleanup(func() {
			Expect(testDB.Unscoped().Where("id = ?", seller.ID).Delete(&model.User{}).Error).To(Succeed())
		})

		login := invariantRequest(http.MethodPost, "/api/v1/auth/login", "", map[string]string{
			"email": seller.Email, "password": "seller-gate-pass",
		})
		Expect(login.Code).To(Equal(errno.OK.FullCode()))
		var pair struct {
			Token string `json:"access_token"`
		}
		Expect(json.Unmarshal(login.Data, &pair)).To(Succeed())
		Expect(pair.Token).NotTo(BeEmpty())

		detail := invariantRequest(http.MethodGet, "/api/v1/order/"+o.ID.String(), pair.Token, nil)
		Expect(detail.Code).To(Equal(errno.ErrAuthNotPermission.FullCode()))
	})

	DescribeTable("rejects unauthenticated requests",
		func(tokenValue string) {
			r := invariantRequest(http.MethodPost, "/api/v1/order/create", tokenValue, map[string]any{"product_id": p.ID.String(), "quantity": 1, "idempotency_key": uuid.NewString()})
			Expect(r.Code).To(Equal(errno.ErrAuthInvalidToken.FullCode()))
			Expect(stock()).To(Equal(5))
		}, Entry("missing token", ""), Entry("malformed token", "invalid-token"),
	)

	It("rejects an expired opaque access token", func() {
		ctx := context.Background()
		sessions, err := testRedis.SMembers(ctx, fmt.Sprintf("ident:u_sess:%s", buyer.ID)).Result()
		Expect(err).NotTo(HaveOccurred())
		Expect(sessions).To(HaveLen(1))
		Expect(testRedis.HSet(ctx, "ident:sess:"+sessions[0], "at_exp", time.Now().Add(-time.Minute).Unix()).Err()).To(Succeed())
		r := invariantRequest(http.MethodGet, "/api/v1/order/list?page_num=1&page_size=20", token, nil)
		Expect(r.Code).To(Equal(errno.ErrAuthTokenExpired.FullCode()))
	})
	It("revokes order access when the session is logged out", func() {
		Expect(invariantRequest(http.MethodPost, "/api/v1/auth/logout", token, nil).Code).To(Equal(errno.OK.FullCode()))
		Expect(invariantRequest(http.MethodGet, "/api/v1/order/list?page_num=1&page_size=20", token, nil).Code).NotTo(Equal(errno.OK.FullCode()))
	})

	It("credits a repeated concurrent deposit only once", func() {
		metrics, err := wallet.NewMetrics(otel.Meter("wallet-invariants"))
		Expect(err).NotTo(HaveOccurred())
		svc := wallet.NewService(wallet.NewRepository(testDB, testRedis), metrics)
		key := uuid.NewString()
		results := make(chan error, 12)
		var wg sync.WaitGroup
		for i := 0; i < 12; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results <- svc.Deposit(context.Background(), buyer.ID, "test-session", &wallet.DepositInput{Amount: decimal.NewFromInt(100), IdempotencyKey: key})
			}()
		}
		wg.Wait()
		close(results)
		for err := range results {
			Expect(err).NotTo(HaveOccurred())
		}
		var balance model.UserWallet
		Expect(testDB.First(&balance, "user_id = ?", buyer.ID).Error).To(Succeed())
		Expect(balance.Balance.Equal(decimal.NewFromInt(100))).To(BeTrue())
		var count int64
		Expect(testDB.Model(&model.WalletLog{}).Where("user_id = ?", buyer.ID).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(1)))
	})

	It("rolls the entire timeout back when returning the coupon fails", func() {
		key := uuid.NewString()
		Expect(create(key, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)
		expireOrder(o.ID)
		name := "fail_coupon_" + uuid.NewString()[:8]
		Expect(testDB.Exec(fmt.Sprintf("CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected coupon failure'; END $$", name)).Error).To(Succeed())
		Expect(testDB.Exec(fmt.Sprintf("CREATE TRIGGER %s BEFORE UPDATE ON user_coupon FOR EACH ROW WHEN (OLD.id = '%s'::uuid) EXECUTE FUNCTION %s()", name, uc.ID, name)).Error).To(Succeed())
		DeferCleanup(func() {
			Expect(testDB.Exec("DROP TRIGGER " + name + " ON user_coupon").Error).To(Succeed())
			Expect(testDB.Exec("DROP FUNCTION " + name + "()").Error).To(Succeed())
		})
		Expect(testOrderService.HandleOrderTimeout(context.Background(), o.ID)).NotTo(Succeed())
		Expect(findOrder(key).Status).To(Equal(model.OrderStatusProcessing))
		Expect(stock()).To(Equal(3))
	})

	It("releases inventory once under concurrent timeout deliveries", func() {
		key := uuid.NewString()
		Expect(create(key, 2, "").Code).To(Equal(errno.OK.FullCode()))
		o := findOrder(key)
		expireOrder(o.ID)
		results := make(chan error, 10)
		var wg sync.WaitGroup
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); results <- testOrderService.HandleOrderTimeout(context.Background(), o.ID) }()
		}
		wg.Wait()
		close(results)
		for err := range results {
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(stock()).To(Equal(5))
		var count int64
		Expect(testDB.Model(&model.StockChangeLog{}).Where("product_id = ? AND reason = ?", p.ID, model.StockChangeTimeout).Count(&count).Error).To(Succeed())
		Expect(count).To(Equal(int64(1)))
	})

	It("does not return a reused coupon when an old timeout is delivered again", func() {
		firstKey := uuid.NewString()
		Expect(create(firstKey, 2, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		first := findOrder(firstKey)
		expireOrder(first.ID)
		Expect(testOrderService.HandleOrderTimeout(context.Background(), first.ID)).To(Succeed())
		secondKey := uuid.NewString()
		Expect(create(secondKey, 1, uc.ID.String()).Code).To(Equal(errno.OK.FullCode()))
		second := findOrder(secondKey)
		Expect(testOrderService.HandleOrderTimeout(context.Background(), first.ID)).To(Succeed())
		var current model.UserCoupon
		Expect(testDB.First(&current, "id = ?", uc.ID).Error).To(Succeed())
		Expect(current.Status).To(Equal(model.UserCouponStatusUsed))
		Expect(current.UsedOrderID).NotTo(BeNil())
		Expect(*current.UsedOrderID).To(Equal(second.ID))
		Expect(stock()).To(Equal(4))
	})

	It("rejects a key reused by another account or with another quantity", func() {
		key := uuid.NewString()
		Expect(create(key, 1, "").Code).To(Equal(errno.OK.FullCode()))
		Expect(create(key, 2, "").Code).To(Equal(errno.ErrInvalidParam.FullCode()))
		r := invariantRequest(http.MethodPost, "/api/v1/order/create", otherToken, map[string]any{"product_id": p.ID.String(), "quantity": 1, "idempotency_key": key})
		Expect(r.Code).To(Equal(errno.ErrInvalidParam.FullCode()))
		Expect(stock()).To(Equal(4))
	})

	It("Outbox 到期直接投递并释放库存", func() {
		conn, err := amqp.Dial(testRabbitMQURL)
		Expect(err).NotTo(HaveOccurred())
		ch, err := conn.Channel()
		Expect(err).NotTo(HaveOccurred())
		ctx, cancel := context.WithCancel(context.Background())
		cfg := testOrderMQConfig
		prefix := "inv-" + uuid.NewString()
		cfg.Exchange = prefix + "-exchange"
		cfg.ConsumerQueue = prefix + "-consumer"
		cfg.DelayQueue = prefix + "-delay"
		cfg.TTLMs = 100
		DeferCleanup(func() {
			cancel()
			_, _ = ch.QueueDelete(cfg.ConsumerQueue, false, false, false)
			_, _ = ch.QueueDelete(cfg.DelayQueue, false, false, false)
			_ = ch.ExchangeDelete(cfg.Exchange, false, false)
			_ = conn.Close()
		})
		repo := order.NewRepository(testDB, ch, &cfg)
		Expect(repo.SetupMQ(&cfg)).To(Succeed())
		metrics, err := order.NewMetrics(otel.Meter("mq-invariants"))
		Expect(err).NotTo(HaveOccurred())
		svc := order.NewService(testDB, repo, product.NewRepository(testDB), coupon.NewRepository(testDB), wallet.NewRepository(testDB, testRedis), metrics)
		Expect(order.NewMqHandler(svc).ListenTimeout(ctx, ch, cfg.ConsumerQueue)).To(Succeed())
		key := uuid.NewString()
		Expect(svc.CreateOrder(ctx, buyer.ID, order.CreateOrderParam{ProductID: p.ID, Quantity: 2, IdempotencyKey: key})).To(Succeed())
		publisher := order.NewTimeoutPublisher(timeoutTestMQConfig(), cfg.ConsumerQueue)
		defer publisher.Close()
		var workerDone sync.WaitGroup
		workerDone.Add(1)
		go func() { defer workerDone.Done(); order.NewTimeoutWorker(repo, publisher, metrics).Run(ctx) }()
		defer func() { cancel(); workerDone.Wait() }()
		Eventually(func() (model.OrderStatus, error) {
			var o model.Order
			err := testDB.First(&o, "idempotency_key = ?", key).Error
			return o.Status, err
		}, 5*time.Second, 25*time.Millisecond).Should(Equal(model.OrderStatusTimeout))
		Expect(stock()).To(Equal(5))
	})
})
