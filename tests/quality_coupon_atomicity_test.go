package tests

import (
	"context"
	"errors"
	"time"

	"e-commerce/internal/coupon"
	"e-commerce/internal/model"

	"github.com/google/uuid"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/shopspring/decimal"
	"go.opentelemetry.io/otel"
	"gorm.io/gorm"
)

// Runs only in the suite's disposable PostgreSQL environment.
var _ = Describe("QualityCouponAtomicity", func() {
	var template model.CouponTemplate
	var svc *coupon.Service
	BeforeEach(func() {
		template = model.CouponTemplate{
			Name: "quality-" + uuid.NewString(), Type: model.CouponTypeFixed,
			DiscountValue: decimal.NewFromInt(1), TotalQty: 2, RemainingQty: 2,
			PerUserLimit: 1, StartTime: time.Now().Add(-time.Hour),
			EndTime: time.Now().Add(time.Hour), Status: model.CouponStatusActive,
		}
		Expect(testDB.Create(&template).Error).To(Succeed())
		DeferCleanup(func() {
			Expect(testDB.Where("template_id = ?", template.ID).Delete(&model.UserCoupon{}).Error).To(Succeed())
			Expect(testDB.Delete(&model.CouponTemplate{}, "id = ?", template.ID).Error).To(Succeed())
		})
		metrics, err := coupon.NewMetrics(otel.GetMeterProvider().Meter("quality_coupon"))
		Expect(err).NotTo(HaveOccurred())
		svc = coupon.NewService(testDB, coupon.NewRepository(testDB), metrics, time.UTC)
	})

	// Read committed rows independently of the returned service object.
	assertSingleGrant := func(issued *model.UserCoupon, userID uuid.UUID) {
		Expect(issued).NotTo(BeNil())
		Expect(issued.ID).NotTo(Equal(uuid.Nil))
		var stored model.CouponTemplate
		Expect(testDB.First(&stored, "id = ?", template.ID).Error).To(Succeed())
		Expect(stored.RemainingQty).To(Equal(template.RemainingQty - 1))
		Expect(stored.Version).To(Equal(template.Version + 1))
		var coupons []model.UserCoupon
		Expect(testDB.Where("template_id = ?", template.ID).Find(&coupons).Error).To(Succeed())
		Expect(coupons).To(HaveLen(1))
		Expect(coupons[0].ID).To(Equal(issued.ID))
		Expect(coupons[0].UserID).To(Equal(userID))
		Expect(coupons[0].Status).To(Equal(model.UserCouponStatusUnused))
	}

	It("commits exactly one user coupon and one inventory/version decrement", func() {
		userID := uuid.New()
		issued, err := svc.GrantCoupon(context.Background(), coupon.GrantCouponParam{TemplateID: template.ID, UserID: userID})
		Expect(err).NotTo(HaveOccurred())
		assertSingleGrant(issued, userID)
	})

	It("does not consume template inventory when issuing the user coupon fails and recovers after the fault is removed", func() {
		ctx := context.Background()
		injected := errors.New("quality: user coupon insert failed")
		callback := "quality_coupon_" + uuid.NewString()
		Expect(testDB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
			if uc, ok := tx.Statement.Dest.(*model.UserCoupon); ok && uc.TemplateID == template.ID {
				tx.AddError(injected)
			}
		})).To(Succeed())
		faultActive := true
		DeferCleanup(func() {
			if faultActive {
				Expect(testDB.Callback().Create().Remove(callback)).To(Succeed())
			}
		})
		userID := uuid.New()
		param := coupon.GrantCouponParam{TemplateID: template.ID, UserID: userID}
		issued, err := svc.GrantCoupon(ctx, param)
		Expect(errors.Is(err, injected)).To(BeTrue(), "must reach the injected insert failure")
		Expect(issued).To(BeNil(), "failed grant must not return a user coupon")
		var stored model.CouponTemplate
		Expect(testDB.First(&stored, "id = ?", template.ID).Error).To(Succeed())
		var count int64
		Expect(testDB.Model(&model.UserCoupon{}).Where("template_id = ?", template.ID).Count(&count).Error).To(Succeed())
		Expect(count).To(BeZero())
		Expect(stored.RemainingQty).To(Equal(2), "failed grant must not consume inventory")
		Expect(stored.Version).To(Equal(template.Version), "failed grant must not advance the inventory version")

		Expect(testDB.Callback().Create().Remove(callback)).To(Succeed())
		faultActive = false
		issued, err = svc.GrantCoupon(ctx, param)
		Expect(err).NotTo(HaveOccurred(), "the same user must be able to retry after the insert fault is removed")
		assertSingleGrant(issued, userID)
	})
})
