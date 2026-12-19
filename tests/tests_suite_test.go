package tests

import (
	"e-commerce/internal/app"
	"e-commerce/internal/auth"
	"e-commerce/internal/config"
	"e-commerce/internal/coupon"
	"e-commerce/internal/order"
	"e-commerce/internal/product"
	"e-commerce/internal/user"
	"e-commerce/internal/wallet"
	"e-commerce/pkg/clog"
	"e-commerce/pkg/dbconn"
	"e-commerce/pkg/mq"
	"e-commerce/pkg/redis"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	goredis "github.com/go-redis/redis/v8"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	redis2 "github.com/testcontainers/testcontainers-go/modules/redis"
	"github.com/testcontainers/testcontainers-go/wait"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.opentelemetry.io/otel"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func TestTests(t *testing.T) {
	if os.Getenv("CONFIG_PATH") == "" {
		t.Setenv("CONFIG_PATH", "../configs/config.yaml")
	}

	// The integration suite applies the same checked-in SQL migrations used by deployments.
	// Legacy token_secret remains accepted for configuration compatibility.
	if os.Getenv("APP_AUTH_TOKEN_SECRET") == "" {
		t.Setenv("APP_AUTH_TOKEN_SECRET", "test-only-token-secret")
	}

	// These are credentials for disposable containers, never deployment secrets.
	if os.Getenv("APP_DATABASE_PASSWORD") == "" {
		t.Setenv("APP_DATABASE_PASSWORD", "test-postgres-password")
	}
	if os.Getenv("APP_RABBITMQ_PASSWORD") == "" {
		t.Setenv("APP_RABBITMQ_PASSWORD", "test-rabbit-password")
	}

	RegisterFailHandler(Fail)
	RunSpecs(t, "Tests Suite")
}

type Response struct {
	Code    string          `json:"code"`
	UserMsg string          `json:"userMsg"`
	DevMsg  string          `json:"devMsg"`
	Data    json.RawMessage `json:"data"`
}

var (
	testDB     *gorm.DB
	testRedis  *goredis.Client
	testRouter *gin.Engine

	pgContainer    testcontainers.Container
	redisContainer testcontainers.Container
	rmqContainer   testcontainers.Container
	mqCh           *amqp.Channel
	mqCleanup      func()
)

var logger *zap.Logger
var testOrderService *order.Service
var testRefundWorker *order.RefundWorker
var testOrderMQConfig config.OrderMQConfig
var testRabbitMQURL string
var newTestRouter func() *gin.Engine

var _ = BeforeSuite(func() {
	ctx, stop, config, err := app.Bootstrap()
	Expect(err).NotTo(HaveOccurred())

	DeferCleanup(stop)

	// --- PostgreSQL ---
	pgContainer, err = postgres.Run(
		ctx,
		config.ImageRef(config.TestImages.Postgres),
		postgres.WithDatabase(config.Database.DBName),
		postgres.WithUsername(config.Database.User),
		postgres.WithPassword(config.Database.Password),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(15*time.Second),
		),
	)
	DeferCleanup(func() error { return testcontainers.TerminateContainer(pgContainer) })
	Expect(err).NotTo(HaveOccurred())
	pgPort, err := pgContainer.MappedPort(ctx, "5432")
	Expect(err).NotTo(HaveOccurred())

	pgHost, err := pgContainer.Host(ctx)
	Expect(err).NotTo(HaveOccurred())

	config.Database.Port = pgPort.Int()
	config.Database.Host = pgHost

	// --- Redis ---
	redisContainer, err = redis2.Run(
		ctx,
		config.ImageRef(config.TestImages.Redis),
	)
	DeferCleanup(func() error { return testcontainers.TerminateContainer(redisContainer) })
	Expect(err).NotTo(HaveOccurred())
	redisHost, err := redisContainer.Host(ctx)
	Expect(err).NotTo(HaveOccurred())
	redisPort, err := redisContainer.MappedPort(ctx, "6379")
	Expect(err).NotTo(HaveOccurred())

	config.Redis.Host = redisHost
	config.Redis.Port = redisPort.Int()

	// --- RabbitMQ ---
	rmqContainer, err = testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        config.ImageRef(config.TestImages.RabbitMQ),
			Env:          map[string]string{"RABBITMQ_DEFAULT_USER": config.RabbitMQ.User, "RABBITMQ_DEFAULT_PASS": config.RabbitMQ.Password},
			ExposedPorts: []string{"5672/tcp"},
			WaitingFor: wait.ForLog("TCP listener on").
				WithStartupTimeout(60 * time.Second),
		},
		Started: true,
	})
	DeferCleanup(func() error { return testcontainers.TerminateContainer(rmqContainer) })
	Expect(err).NotTo(HaveOccurred())
	rmqHost, err := rmqContainer.Host(ctx)
	Expect(err).NotTo(HaveOccurred())
	rmqPort, err := rmqContainer.MappedPort(ctx, "5672/tcp")
	Expect(err).NotTo(HaveOccurred())

	config.RabbitMQ.Host = rmqHost
	config.RabbitMQ.Port = rmqPort.Int()
	testRabbitMQURL = fmt.Sprintf("amqp://%s:%s@%s:%d/", config.RabbitMQ.User, config.RabbitMQ.Password, rmqHost, rmqPort.Int())

	// 路由初始化 ======================================================
	logger = clog.L(ctx)
	mp := otel.GetMeterProvider()

	testDB, err = dbconn.Init(ctx, logger, dbconn.Config{
		Host:            config.Database.Host,
		Port:            config.Database.Port,
		User:            config.Database.User,
		Password:        config.Database.Password,
		DBName:          config.Database.DBName,
		SSLMode:         config.Database.SSLMode,
		MaxIdleConns:    config.Database.MaxIdleConns,
		MaxOpenConns:    config.Database.MaxOpenConns,
		ConnMaxLifetime: config.Database.ConnMaxLifetime,
		TimeZone:        config.Database.TimeZone,
		LogLevel:        config.Database.LogLevel,
	})
	// Test-only SQL logger: keep real errors, suppress expected missing rows and bound values.
	Expect(err).NotTo(HaveOccurred())
	sqlDB, err := testDB.DB()
	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(sqlDB.Close)
	testDB = testDB.Session(&gorm.Session{Logger: integrationDBLogger(config.Database.LogLevel, os.Stdout)})
	Expect(applyMigrations(testDB, "../migrations")).To(Succeed())
	testRedis, err = redis.Init(ctx, redis.Config{
		Host:     config.Redis.Host,
		Port:     config.Redis.Port,
		Password: config.Redis.Password,
		DB:       config.Redis.DB,
		PoolSize: config.Redis.PoolSize,
	})

	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(testRedis.Close)
	mqCh, mqCleanup, err = mq.InitMq(ctx, logger, mq.Config{
		User:     config.RabbitMQ.User,
		Password: config.RabbitMQ.Password,
		Host:     config.RabbitMQ.Host,
		Port:     config.RabbitMQ.Port,
	})

	Expect(err).NotTo(HaveOccurred())
	DeferCleanup(mqCleanup)
	// --- Service 初始化 ---
	authRepo := auth.NewRepository(testDB, testRedis, &config.Auth)
	authSvc := auth.NewService(authRepo, &config.Auth)

	walletRepo := wallet.NewRepository(testDB, testRedis)

	userMeter := mp.Meter("user_api")
	userMetrics, err := user.NewMetrics(userMeter)
	Expect(err).NotTo(HaveOccurred())
	userRepo := user.NewRepository(testDB)
	userSvc := user.NewService(userRepo, walletRepo, userMetrics)

	bizMeter := mp.Meter("business_api")
	walletMetrics, err := wallet.NewMetrics(bizMeter)
	Expect(err).NotTo(HaveOccurred())
	orderMetrics, err := order.NewMetrics(bizMeter)
	Expect(err).NotTo(HaveOccurred())
	couponMetrics, err := coupon.NewMetrics(bizMeter)
	Expect(err).NotTo(HaveOccurred())

	walletSvc := wallet.NewService(walletRepo, walletMetrics)

	productRepo := product.NewRepository(testDB)
	productSvc := product.NewService(testDB, productRepo, nil, logger)

	orderRepo := order.NewRepository(testDB, mqCh, &config.OrderMQ)
	Expect(orderRepo.SetupMQ(&config.OrderMQ)).To(Succeed())
	couponRepo := coupon.NewRepository(testDB)
	businessLocation, err := config.BusinessLocation()
	Expect(err).NotTo(HaveOccurred())
	couponH := coupon.NewHandler(coupon.NewService(testDB, couponRepo, couponMetrics, businessLocation))
	orderSvc := order.NewService(testDB, orderRepo, productRepo, couponRepo, walletRepo, orderMetrics)
	testOrderService = orderSvc
	testRefundWorker = order.NewRefundWorker(orderRepo, couponRepo)
	testOrderMQConfig = config.OrderMQ

	newTestRouter = func() *gin.Engine {
		router, err := app.SetupRouter(config, authSvc, userSvc, walletSvc, productSvc, orderSvc, couponH, logger, &mp)
		Expect(err).NotTo(HaveOccurred())
		return router
	}
})
