package tests

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// 在创建当前用例的数据之前检查，避免其他订单被本次 Worker 领取。
var _ = BeforeEach(func() {
	// 套件串行运行。只对 BeforeSuite 新建的临时容器执行，不能复用外部数据库。
	// 最先注册，最后执行，确保用例的 Worker、事务和故障注入已经退出。
	DeferCleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		Expect(testDB.WithContext(ctx).Exec(`TRUNCATE TABLE
			public.order_timeout_outbox, public.refund_jobs, public.refunds, public.orders,
			public.stock_change_logs, public.products, public.shops, public.user_coupon, public.coupon_template,
			public.wallet_logs, public.user_wallets, public.seller_application_reviews, public.users`).Error).To(Succeed())
	})
	DeferCleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		Expect(testRedis.FlushDB(ctx).Err()).To(Succeed())
	})
	DeferCleanup(func() {
		for _, name := range []string{testOrderMQConfig.DelayQueue, testOrderMQConfig.ConsumerQueue} {
			_, err := mqCh.QueuePurge(name, false)
			Expect(err).NotTo(HaveOccurred())
		}
	})
	// 路由内持有按 IP 计数的登录限流器。
	testRouter = newTestRouter()
	var count int64
	Expect(testDB.Table("order_timeout_outbox").Count(&count).Error).To(Succeed())
	Expect(count).To(BeZero(), "上一个用例遗留了订单超时事件")
	keys, err := testRedis.DBSize(context.Background()).Result()
	Expect(err).NotTo(HaveOccurred())
	Expect(keys).To(BeZero(), "上一个用例遗留了 Redis 键")
})
