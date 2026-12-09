// Copyright 2023-2026 Ant Investor Ltd
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package business_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	ledgerv1 "buf.build/gen/go/antinvestor/ledger/protocolbuffers/go/v1"
	checkoutv1 "buf.build/gen/go/antinvestor/payment/protocolbuffers/go/checkout/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/security"
	"github.com/pitabwire/util"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
	"github.com/antinvestor/service-commerce/pkg/dbrole"
)

// The worked plan: 4 x USD 10.50 = USD 42.00, weekly, 4 payments. With no
// deposit asked billing raises it to its 20% minimum: 8.40, then 3 x 11.20.
const (
	layawayQty      = 4
	layawayTotal    = int64(42_000_000_000)
	layawayDeposit  = int64(8_400_000_000)
	layawayEntry    = int64(11_200_000_000)
	startingStock   = int64(100)
	layawayCurrency = "USD"
)

func layawayPolicy() *commercev1.PaymentPolicy {
	return &commercev1.PaymentPolicy{Layaway: &commercev1.LayawayOffer{Enabled: true, AllowFlexible: true}}
}

func weekly(n int32) *commercev1.LayawayChoice {
	return &commercev1.LayawayChoice{Frequency: commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY, Instalments: n}
}

func nanosMoney(n int64) *commonv1.Money { return models.MoneyFromNanos(layawayCurrency, n) }

// layawayShop is a shop offering layaway, in the seller's partition, with a
// product in stock.
func (bts *BusinessTestSuite) layawayShop(
	ctx context.Context,
	biz allBiz,
) (*commercev1.Shop, *commercev1.ProductVariant) {
	shop := bts.createTestShop(ctx, biz)
	bts.setShopPolicy(ctx, biz, shop.GetId(), layawayPolicy())
	_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
	return shop, variant
}

// layawayCart is a buyer's cart of qty of variant.
func (bts *BusinessTestSuite) layawayCart(
	ctx context.Context,
	biz allBiz,
	shopID, variantID, buyer string,
	qty int64,
) string {
	cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{ShopId: shopID, ProfileId: buyer})
	bts.Require().NoError(err)
	_, err = biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
		CartId: cart.GetId(), ProductVariantId: variantID, Quantity: qty,
	})
	bts.Require().NoError(err)
	return cart.GetId()
}

// layawayOrder places the worked plan for buyer through their cart.
func (bts *BusinessTestSuite) layawayOrder(
	ctx context.Context,
	biz allBiz,
	shopID, variantID, buyer string,
) *commercev1.Order {
	cartID := bts.layawayCart(ctx, biz, shopID, variantID, buyer, layawayQty)
	order, err := biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
		CartId: cartID, Layaway: weekly(4),
	})
	bts.Require().NoError(err)
	return order
}

// payLayaway pays amount of the order's plan through checkout, the buyer
// choosing it on the variable page, and confirms it.
func (bts *BusinessTestSuite) payLayaway(
	ctx context.Context,
	biz allBiz,
	orderID string,
	amount int64,
) *commercev1.Order {
	t := bts.T()
	result, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{OrderId: orderID})
	require.NoError(t, err)
	ref := result.Order.GetPaymentSessionRef()
	biz.checkout.setAmount(ref, nanosMoney(amount))
	biz.checkout.complete(ref, "pay-"+util.RandomAlphaNumericString(6))
	paid, err := biz.paymentBiz.ConfirmOrderPayment(ctx, orderID)
	require.NoError(t, err)
	return paid
}

func (bts *BusinessTestSuite) variantStock(ctx context.Context, biz allBiz, productID, variantID string) int64 {
	variants, err := biz.catalogBiz.ListVariantsByProduct(ctx, []string{productID})
	bts.Require().NoError(err)
	for _, v := range variants[productID] {
		if v.GetId() == variantID {
			return v.GetStockQuantity()
		}
	}
	bts.FailNow("variant not found")
	return 0
}

// lookAtLayawaysNow makes every plan due the reconcile sweep's next look.
func (bts *BusinessTestSuite) lookAtLayawaysNow(ctx context.Context, svc *frame.Service) {
	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
	bts.Require().NoError(dbPool.DB(ctx, false).Model(&models.Order{}).Where("layaway").
		UpdateColumn("layaway_check_at", nil).Error)
}

func (bts *BusinessTestSuite) TestLayaway_PlanFromBillingPaidInInstalmentsThenReleased() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		partition := security.ClaimsFromContext(ctx).GetPartitionID()

		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-lay")
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_PENDING_PAYMENT, order.GetStatus())
		require.Equal(t, startingStock-layawayQty, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()),
			"the plan holds the stock")

		// Billing holds the plan, created with the order in the seller's
		// partition.
		invoice := biz.billing.invoiceOf(order.GetId())
		require.NotNil(t, invoice)
		require.Equal(t, partition, invoice.partition)
		terms := invoice.req.GetLayaway()
		require.Equal(t, billingv1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY, terms.GetFrequency())
		require.Equal(t, int32(4), terms.GetInstalments())
		require.Equal(t, int32(1), terms.GetDepositWindowHours(), "the order's payment window, with its session")
		require.False(t, terms.HasDeposit(), "no deposit asked: billing applies its minimum")
		require.True(t, invoice.req.GetAllowPartPayment())
		require.False(t, invoice.req.GetDeliver())

		plan := order.GetLayaway()
		require.NotNil(t, plan)
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT, plan.GetStatus())
		require.Len(t, plan.GetSchedule(), 4)
		require.Equal(t, layawayDeposit, moneyOf(plan.GetDeposit()))
		require.Equal(t, layawayTotal, moneyOf(plan.GetTotal()))
		require.Equal(t, invoice.id, plan.GetInvoiceId())
		require.True(t, plan.GetCustomerCanCancel())
		require.Equal(t, int32(fakeGrace), plan.GetGraceDays())
		lastDue := plan.GetSchedule()[3].GetDueAt().AsTime()
		require.WithinDuration(t, lastDue.AddDate(0, 0, fakeGrace), plan.GetReservedUntil().AsTime(), time.Second)
		require.Zero(t, plan.GetPaidPercent())

		policy := order.GetPaymentPolicy()
		require.True(t, policy.GetAllowInstalments(), "forced for layaway")
		require.Zero(t, policy.GetFulfilAtPercent(), "never released before paid in full")
		require.False(t, policy.GetCancelWhenOverdue())

		// The deposit: a variable session from the plan's next minimum to the
		// balance, with the plan card.
		_, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{
			OrderId: order.GetId(), Amount: usd(5, 0),
		})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), "below the deposit")
		result, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{OrderId: order.GetId()})
		require.NoError(t, err)
		require.Equal(t, layawayDeposit, moneyOf(result.Amount))
		sessionReq := biz.checkout.requests[result.Order.GetPaymentSessionRef()]
		require.Equal(t, checkoutv1.AmountOption_AMOUNT_OPTION_VARIABLE, sessionReq.GetAmountOption())
		require.Equal(t, layawayDeposit, moneyOf(sessionReq.GetAmountMin()))
		require.Equal(t, layawayTotal, moneyOf(sessionReq.GetAmountMax()))
		progress := sessionReq.GetProgress()
		require.Equal(t, "Layaway", progress.GetLabel())
		require.Equal(t, int32(1), progress.GetEntry())
		require.Equal(t, int32(4), progress.GetEntries())
		require.Len(t, progress.GetSchedule(), 4)
		require.Equal(t, "upcoming", progress.GetSchedule()[1].GetStatus())
		_, err = time.Parse(time.RFC3339, progress.GetNextDueAt())
		require.NoError(t, err)
		require.Equal(t, 1, biz.notifier.count("placed", order.GetId()))

		// The same bounds reuse the live session, whatever the buyer asks.
		again, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{
			OrderId: order.GetId(), Amount: usd(20, 0),
		})
		require.NoError(t, err)
		require.Equal(t, result.Order.GetPaymentSessionRef(), again.Order.GetPaymentSessionRef())

		biz.checkout.complete(result.Order.GetPaymentSessionRef(), "pay-deposit")
		paid, err := biz.paymentBiz.ConfirmOrderPayment(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CONFIRMED, paid.GetStatus())
		require.Equal(t, commercev1.PaymentStatus_PAYMENT_STATUS_PARTIALLY_PAID, paid.GetPaymentStatus())
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE, paid.GetLayaway().GetStatus(),
			"read back from billing after the receipt")
		require.Equal(t, layawayEntry, moneyOf(paid.GetLayaway().GetNextMinimum()))
		require.Equal(t, int32(20), paid.GetLayaway().GetPaidPercent())
		require.Len(t, invoice.receipts, 1)
		require.Equal(t, 1, biz.notifier.count("instalment", order.GetId()))

		// Not released before it is paid in full.
		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines:   []*commercev1.FulfilmentLine{{OrderLineId: paid.GetLines()[0].GetId(), Quantity: 1}},
		})
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

		// Above the balance is refused before any money moves.
		_, err = biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{
			OrderId: order.GetId(), Amount: usd(40, 0),
		})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))

		// The buyer pays the rest at once.
		done := bts.payLayaway(ctx, biz, order.GetId(), layawayTotal-layawayDeposit)
		require.Equal(t, commercev1.PaymentStatus_PAYMENT_STATUS_PAID, done.GetPaymentStatus())
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_COMPLETED, done.GetLayaway().GetStatus())
		require.Equal(t, int32(100), done.GetLayaway().GetPaidPercent())
		require.Equal(t, 1, biz.notifier.count("paid", order.GetId()))
		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, layawayTotal, stored.LayawayRecogniseNanos, "the whole order becomes a sale")
		require.NotNil(t, stored.LayawayRecogniseAt)
		for _, p := range stored.Payments {
			require.True(t, p.HeldDeposit)
		}

		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines:   []*commercev1.FulfilmentLine{{OrderLineId: done.GetLines()[0].GetId(), Quantity: layawayQty}},
		})
		require.NoError(t, err, "released once completed")
	})
}

func moneyOf(m *commonv1.Money) int64 { return models.MoneyNanos(m.GetUnits(), m.GetNanos()) }

// Billing being down refuses the layaway option for the order: nothing is
// stored and no stock is held, so the buyer can try again or pay in full.
func (bts *BusinessTestSuite) TestLayaway_BillingDownRefusesTheOrderAndHoldsNoStock() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		cartID := bts.layawayCart(ctx, biz, shop.GetId(), variant.GetId(), "buyer-down", layawayQty)

		biz.billing.setDown(connect.NewError(connect.CodeUnavailable, "billing is down"))
		_, err := biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
			CartId: cartID, Layaway: weekly(4),
		})
		require.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
		require.ErrorIs(t, err, business.ErrLayawayRefused)
		require.Contains(t, err.Error(), business.MsgLayawayUnavailable)
		require.Equal(t, startingStock, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
		page, err := biz.orderBiz.ListOrders(ctx, &commercev1.ListOrdersRequest{ShopId: shop.GetId()})
		require.NoError(t, err)
		require.Empty(t, page.Orders)

		// The same cart then pays in full once billing is back.
		biz.billing.setDown(nil)
		order, err := biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{CartId: cartID})
		require.NoError(t, err)
		require.Nil(t, order.GetLayaway())

		// A seller whose billing policy is off is refused the same way, as a
		// refusal, not an outage.
		biz.billing.setPolicy(billingv1.LayawayPolicy_builder{Enabled: proto.Bool(false)}.Build())
		other := bts.layawayCart(ctx, biz, shop.GetId(), variant.GetId(), "buyer-off", 1)
		_, err = biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
			CartId: other, Layaway: weekly(4),
		})
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		require.ErrorIs(t, err, business.ErrLayawayRefused)

		// A choice the shop does not offer is refused before billing is asked.
		biz.billing.setPolicy(nil)
		bts.setShopPolicy(ctx, biz, shop.GetId(), &commercev1.PaymentPolicy{Layaway: &commercev1.LayawayOffer{
			Enabled: true, InstalmentOptions: []int32{3},
		}})
		creates := biz.billing.callCount("CreateInvoice")
		_, err = biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
			CartId: other, Layaway: weekly(4),
		})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		require.Equal(t, creates, biz.billing.callCount("CreateInvoice"))

		// A deposit in another currency is refused.
		choice := weekly(3)
		choice.Deposit = &commonv1.Money{CurrencyCode: "KES", Units: 1000}
		_, err = biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
			CartId: other, Layaway: choice,
		})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		require.Contains(t, err.Error(), "USD")
	})
}

// A retried create returns the order it made; the same key with another
// plan is a different request and is refused.
func (bts *BusinessTestSuite) TestLayaway_RetryIsIdempotentOnTheChoice() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)

		req := func(choice *commercev1.LayawayChoice) *commercev1.CreateOrderRequest {
			return &commercev1.CreateOrderRequest{
				ShopId: shop.GetId(), ProfileId: "buyer-retry", IdempotencyKey: "lay-1",
				Lines:   []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: layawayQty}},
				Layaway: choice,
			}
		}
		first, err := biz.orderBiz.CreateOrder(ctx, req(weekly(4)))
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_PENDING_PAYMENT, first.GetStatus(),
			"a layaway order waits for its deposit, even placed by staff")
		again, err := biz.orderBiz.CreateOrder(ctx, req(weekly(4)))
		require.NoError(t, err)
		require.Equal(t, first.GetId(), again.GetId())
		require.Equal(t, 1, biz.billing.callCount("CreateInvoice"))

		_, err = biz.orderBiz.CreateOrder(ctx, req(weekly(6)))
		require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
		_, err = biz.orderBiz.CreateOrder(ctx, req(nil))
		require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err), "paying in full is another request")
		require.Equal(t, startingStock-layawayQty, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
	})
}

// Billing owns a plan's timing: commerce's own overdue sweep never flags or
// cancels a layaway order, whatever its balance date says.
func (bts *BusinessTestSuite) TestLayaway_OverdueSweepSkipsLayawayOrders() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-sweep")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)

		bts.backdateBalanceDue(ctx, svc, order.GetId())
		summary, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Zero(t, summary.Overdue)
		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.Nil(t, stored.OverdueAt)
		require.Equal(t, int32(commercev1.OrderStatus_ORDER_STATUS_CONFIRMED), stored.Status)
		require.Zero(t, biz.notifier.count("overdue", order.GetId()))
	})
}

// The buyer may cancel a layaway plan they paid into; billing ends it for
// the customer and commerce restocks and pays the deposits back. Staff
// cancel for the merchant, and the seller's fee is kept.
func (bts *BusinessTestSuite) TestLayaway_BuyerAndStaffCancel() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)

		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-cancel")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)
		cancelled, err := biz.paymentBiz.CancelOrder(ctx, order.GetId(), "changed my mind", false)
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CANCELLED, cancelled.GetStatus())
		require.Equal(t, commercev1.PaymentStatus_PAYMENT_STATUS_REFUND_PENDING, cancelled.GetPaymentStatus())
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_CANCELLED, cancelled.GetLayaway().GetStatus())
		require.Equal(t, []billingv1.LayawayCancelInitiator{
			billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_CUSTOMER,
		}, biz.billing.cancelInitiators)
		require.Equal(t, startingStock, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
		require.Len(t, cancelled.GetRefunds(), 1)
		require.Equal(t, layawayDeposit, moneyOf(cancelled.GetRefunds()[0].GetAmount()))
		require.Equal(t, layawayDeposit, biz.refunds.refunded(models.RefundReferencePrefix+order.GetId()))
		require.Equal(t, 1, biz.notifier.count("layaway_ended", order.GetId()))
		invoice := biz.billing.invoiceOf(order.GetId())
		for _, rq := range invoice.creditNoteRq {
			require.NotEqual(t, billingv1.CreditNoteReason_CREDIT_NOTE_REASON_CANCELLATION, rq.GetReason(),
				"billing credits a plan's unpaid part itself")
		}

		// Once paid out, billing gets the refund's credit note.
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Len(t, invoice.creditNoteRq, 1)
		require.Equal(t, billingv1.CreditNoteReason_CREDIT_NOTE_REASON_REFUND, invoice.creditNoteRq[0].GetReason())
		require.Equal(t, layawayDeposit, nanosOf(invoice.creditNoteRq[0].GetAmount()))
		refunded := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, int32(commercev1.PaymentStatus_PAYMENT_STATUS_REFUNDED), refunded.PaymentStatus)

		// Cancelling again changes nothing.
		_, err = biz.paymentBiz.CancelOrder(ctx, order.GetId(), "again", false)
		require.NoError(t, err)
		require.Equal(t, 1, biz.refunds.sendCount())

		// Staff, with a 10% fee kept on the amount paid.
		biz.billing.setPolicy(billingv1.LayawayPolicy_builder{
			Enabled:           proto.Bool(true),
			MinDepositPercent: proto.Int32(20),
			MaxInstalments:    proto.Int32(12),
			CancellationFeePercent: proto.Int32(
				10,
			),
			CustomerCancel: proto.Bool(false),
			GraceDays:      proto.Int32(fakeGrace),
		}.Build())
		staffOrder := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-staff")
		require.False(t, staffOrder.GetLayaway().GetCustomerCanCancel())
		require.Equal(t, int32(10), staffOrder.GetLayaway().GetCancellationFeePercent())
		bts.payLayaway(ctx, biz, staffOrder.GetId(), 20_000_000_000)
		_, err = biz.paymentBiz.CancelOrder(ctx, staffOrder.GetId(), "buyer asked", false)
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err), "billing refuses the customer here")

		ended, err := biz.paymentBiz.CancelOrder(ctx, staffOrder.GetId(), "buyer asked", true)
		require.NoError(t, err)
		require.Equal(t, billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_MERCHANT,
			biz.billing.cancelInitiators[len(biz.billing.cancelInitiators)-1])
		require.Equal(t, int64(2_000_000_000), moneyOf(ended.GetLayaway().GetFee()))
		require.Equal(t, int64(18_000_000_000), moneyOf(ended.GetRefunds()[0].GetAmount()), "paid less the fee")
		stored := bts.storedOrder(ctx, svc, staffOrder.GetId())
		require.Equal(t, int64(2_000_000_000), stored.LayawayRecogniseNanos, "the fee is the only sale")
	})
}

// A plan billing forfeited after grace is ended by the reconcile sweep:
// restocked, cancelled, paid back by payout with its credit note, once.
func (bts *BusinessTestSuite) TestLayaway_ForfeitSeenByReconcileIsSettledOnce() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-forfeit")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)

		// Billing marks an instalment missed: the buyer hears once.
		biz.billing.overdue(order.GetId())
		bts.lookAtLayawaysNow(ctx, svc)
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		bts.lookAtLayawaysNow(ctx, svc)
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Equal(t, 1, biz.notifier.count("layaway_missed", order.GetId()))
		overdue := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, models.LayawayOverdue, overdue.LayawayStatus)
		require.NotNil(t, overdue.LayawayGraceEndsAt)

		// Grace ends: billing forfeits the plan.
		biz.billing.forfeit(order.GetId())
		bts.lookAtLayawaysNow(ctx, svc)
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		ended := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, int32(commercev1.OrderStatus_ORDER_STATUS_CANCELLED), ended.Status)
		require.Equal(t, models.LayawayForfeited, ended.LayawayStatus)
		require.Equal(t, startingStock, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
		require.Equal(t, 1, biz.refunds.sendCount())
		require.Len(t, ended.Refunds, 1)
		require.True(t, ended.Refunds[0].HeldDeposit)
		require.False(t, ended.Refunds[0].ReversesSale)
		require.Equal(t, 1, biz.notifier.count("layaway_ended", order.GetId()))

		biz.refunds.confirmAll()
		for range 2 {
			bts.lookAtLayawaysNow(ctx, svc)
			_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
			require.NoError(t, err)
		}
		invoice := biz.billing.invoiceOf(order.GetId())
		require.Len(t, invoice.creditNoteRq, 1, "one REFUND credit note")
		require.Equal(t, billingv1.CreditNoteReason_CREDIT_NOTE_REASON_REFUND, invoice.creditNoteRq[0].GetReason())
		require.Equal(t, 1, biz.refunds.sendCount(), "the refund is paid once")
		require.Equal(t, 1, biz.notifier.count("layaway_ended", order.GetId()))
	})
}

// A reminder goes out once per due date, from the plan billing reports.
func (bts *BusinessTestSuite) TestLayaway_ReminderOncePerDueDate() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-remind")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)

		// The next payment is a week away: no reminder yet.
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		bts.lookAtLayawaysNow(ctx, svc)
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Zero(t, biz.notifier.count("layaway_reminder", order.GetId()))

		biz.billing.shiftDue(order.GetId(), -5*24*time.Hour)
		for range 2 {
			bts.lookAtLayawaysNow(ctx, svc)
			_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
			require.NoError(t, err)
		}
		require.Equal(t, 1, biz.notifier.count("layaway_reminder", order.GetId()))
	})
}

// A plan whose deposit is never paid lapses through the order's payment
// window, as any unpaid order expires, and is not credited by commerce.
func (bts *BusinessTestSuite) TestLayaway_UnpaidDepositLapses() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-lapse")

		bts.backdatePaymentDue(ctx, svc, order.GetId(), -2*time.Hour)
		summary, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Equal(t, int32(1), summary.Expired)
		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, models.LayawayLapsed, stored.LayawayStatus)
		require.Equal(t, startingStock, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
		require.Empty(t, biz.billing.invoiceOf(order.GetId()).creditNoteRq)
	})
}

// End of day: a layaway's instalments are the buyer's deposits, not sales,
// until the plan completes; then the whole order is matched that day.
func (bts *BusinessTestSuite) TestLayaway_EndOfDayDefersSalesToThePayoffDay() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		partition := security.ClaimsFromContext(ctx).GetPartitionID()
		suspense := partition + "-suspense-usd"

		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-eod")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)
		_, err := biz.paymentBiz.RecordOrderPayment(ctx, business.RecordedPayment{
			OrderID: order.GetId(), Amount: nanosMoney(layawayEntry), Reference: "CASH-1",
		})
		require.NoError(t, err)
		// Those were yesterday.
		dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
		require.NoError(t, dbPool.DB(ctx, false).Model(&models.OrderPayment{}).Where("order_id = ?", order.GetId()).
			UpdateColumn("paid_at", time.Now().Add(-24*time.Hour)).Error)
		yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
		today := time.Now().UTC().Format("2006-01-02")
		ledgerBiz := bts.ledgerAt(ctx, svc, biz, 24*time.Hour)

		postings, err := ledgerBiz.RunEndOfDayLedger(ctx, shop.GetId(), yesterday)
		require.NoError(t, err)
		require.Empty(t, postings[0].GetError())
		require.Zero(t, moneyOf(postings[0].GetSales()), "no sales while the plan runs")
		posted := biz.ledger.posted()
		require.Len(t, posted, 1)
		require.Equal(t, map[string]int64{
			// The shop's cash joins the checkout deposit in suspense.
			"recv-" + shop.GetId(): layawayEntry,
			suspense:               -layawayEntry,
		}, signedEntries(posted[0]))
		day1, err := bts.ledgerPostingOf(ctx, svc, shop.GetId(), yesterday)
		require.NoError(t, err)
		require.Equal(t, layawayDeposit+layawayEntry, day1.DepositsNanos)

		// Paid off today: the whole order is matched to sales.
		bts.payLayaway(ctx, biz, order.GetId(), layawayTotal-layawayDeposit-layawayEntry)
		postings, err = ledgerBiz.RunEndOfDayLedger(ctx, shop.GetId(), today)
		require.NoError(t, err)
		require.Empty(t, postings[0].GetError())
		require.Equal(t, layawayTotal, moneyOf(postings[0].GetSales()))
		posted = biz.ledger.posted()
		require.Len(t, posted, 2)
		require.Equal(t, map[string]int64{suspense: layawayTotal, "sales-" + shop.GetId(): -layawayTotal},
			signedEntries(posted[1]))
		day2, err := bts.ledgerPostingOf(ctx, svc, shop.GetId(), today)
		require.NoError(t, err)
		require.Equal(t, -(layawayDeposit + layawayEntry), day2.DepositsNanos,
			"what was held is released into sales")

		// Suspense nets to zero once the core's deposits are counted.
		core := layawayDeposit + (layawayTotal - layawayDeposit - layawayEntry)
		require.Zero(t, -core+suspenseOf(posted, suspense))
	})
}

// suspenseOf sums commerce's postings to the suspense account, debits
// positive.
func suspenseOf(posted []*ledgerv1.CreateTransactionRequest, account string) int64 {
	var total int64
	for _, txn := range posted {
		total += signedEntries(txn)[account]
	}
	return total
}

// A layaway forfeited with a fee and paid back by payout: commerce's sales
// are the fee only, and suspense nets to zero once the payment core's
// postings (the deposits in, the payout out) are counted.
func (bts *BusinessTestSuite) TestLayaway_EndOfDayForfeitBooksTheFeeOnly() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		biz.billing.setPolicy(billingv1.LayawayPolicy_builder{
			Enabled:           proto.Bool(true),
			MinDepositPercent: proto.Int32(20),
			MaxInstalments:    proto.Int32(12),
			CancellationFeePercent: proto.Int32(
				10,
			),
			CustomerCancel: proto.Bool(true),
			GraceDays:      proto.Int32(fakeGrace),
		}.Build())
		shop, variant := bts.layawayShop(ctx, biz)
		partition := security.ClaimsFromContext(ctx).GetPartitionID()
		suspense := partition + "-suspense-usd"

		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-fee")
		paidIn := int64(20_000_000_000)
		bts.payLayaway(ctx, biz, order.GetId(), paidIn)
		biz.billing.forfeit(order.GetId())
		bts.lookAtLayawaysNow(ctx, svc)
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)

		fee := int64(2_000_000_000)
		refunded := biz.refunds.refunded(models.RefundReferencePrefix + order.GetId())
		require.Equal(t, paidIn-fee, refunded)

		today := time.Now().UTC().Format("2006-01-02")
		postings, err := bts.ledgerAt(ctx, svc, biz, 24*time.Hour).RunEndOfDayLedger(ctx, shop.GetId(), today)
		require.NoError(t, err)
		require.Empty(t, postings[0].GetError())
		require.Equal(t, fee, moneyOf(postings[0].GetSales()), "the fee is the only sale")
		require.Zero(t, moneyOf(postings[0].GetRefunds()), "no sale-refund leg: nothing was a sale")
		posted := biz.ledger.posted()
		require.Len(t, posted, 1)
		require.Equal(t, map[string]int64{suspense: fee, "sales-" + shop.GetId(): -fee}, signedEntries(posted[0]))

		// The payment core: CR suspense for the checkout deposit, DR suspense
		// for the payout (#390). With commerce's DR suspense for the fee the
		// account is clear.
		corePostings := -paidIn + refunded
		require.Zero(t, corePostings+suspenseOf(posted, suspense))
		day, err := bts.ledgerPostingOf(ctx, svc, shop.GetId(), today)
		require.NoError(t, err)
		require.Zero(t, day.DepositsNanos, "held, then released to the fee and the refund")
	})
}

// Staff list layaway plans by status, due date and refunds pending, with
// totals over every match.
func (bts *BusinessTestSuite) TestLayaway_ListFiltersAndTotals() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)

		active := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-1")
		bts.payLayaway(ctx, biz, active.GetId(), layawayDeposit)
		late := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-2")
		bts.payLayaway(ctx, biz, late.GetId(), 10_000_000_000)
		biz.billing.overdue(late.GetId())
		ended := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-3")
		bts.payLayaway(ctx, biz, ended.GetId(), layawayDeposit)
		_, err := biz.paymentBiz.CancelOrder(ctx, ended.GetId(), "", true)
		require.NoError(t, err)
		bts.lookAtLayawaysNow(ctx, svc)
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		// A regular order is never listed as layaway.
		bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-4", 1)

		list := func(req *commercev1.ListOrdersRequest) *business.OrderPage {
			req.ShopId = shop.GetId()
			page, listErr := biz.orderBiz.ListOrders(ctx, req)
			require.NoError(t, listErr)
			return page
		}
		all := list(&commercev1.ListOrdersRequest{LayawayOnly: true})
		require.Len(t, all.Orders, 3)
		totals := all.LayawayTotals
		require.NotNil(t, totals)
		require.Equal(t, int32(3), totals.GetPlans())
		require.Equal(t, int32(1), totals.GetOverdue())
		require.Equal(t, layawayDeposit+10_000_000_000, moneyOf(totals.GetDepositsHeld()))
		require.Equal(t, 2*layawayTotal-layawayDeposit-10_000_000_000, moneyOf(totals.GetBalanceOutstanding()))
		require.Equal(t, layawayDeposit, moneyOf(totals.GetRefundPending()))

		overdue := list(&commercev1.ListOrdersRequest{
			LayawayStatuses: []commercev1.LayawayStatus{commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE},
		})
		require.Len(t, overdue.Orders, 1)
		require.Equal(t, late.GetId(), overdue.Orders[0].GetId())

		dueSoon := list(&commercev1.ListOrdersRequest{
			LayawayDueBefore: timestamppb.New(time.Now().Add(8 * 24 * time.Hour)),
		})
		require.Len(t, dueSoon.Orders, 2, "the running plans")

		pending := list(&commercev1.ListOrdersRequest{LayawayRefundPending: true})
		require.Len(t, pending.Orders, 1)
		require.Equal(t, ended.GetId(), pending.Orders[0].GetId())

		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Empty(t, list(&commercev1.ListOrdersRequest{LayawayRefundPending: true}).Orders)

		plain := list(&commercev1.ListOrdersRequest{})
		require.Len(t, plain.Orders, 4)
		require.Nil(t, plain.LayawayTotals, "totals only with a layaway filter")
	})
}

// Plans are created, read and cancelled in the seller's partition, whoever
// makes the call: the reconcile sweep runs as a service account of another
// partition, and billing refuses an invoice read from any other.
func (bts *BusinessTestSuite) TestLayaway_BillingAlwaysInTheSellersPartition() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-iso")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)
		seller := security.ClaimsFromContext(ctx).GetPartitionID()

		// The sweep, as a service account elsewhere.
		sweeper := dbrole.AcrossTenants(
			bts.WithAuthClaims(ctx, "tenant-platform", "d4ab7cs9kr4s73b0c1dh", "service-commerce"), "test")
		biz.billing.forfeit(order.GetId())
		bts.lookAtLayawaysNow(ctx, svc)
		_, err := biz.paymentBiz.ReconcilePayments(sweeper, "", 0)
		require.NoError(t, err)
		require.Equal(t, int32(commercev1.OrderStatus_ORDER_STATUS_CANCELLED),
			bts.storedOrder(ctx, svc, order.GetId()).Status)
		for _, partition := range biz.billing.seenPartitions() {
			require.Equal(t, seller, partition, "every billing call in the seller's partition")
		}

		// Billing itself keeps partitions apart.
		other := bts.WithAuthClaims(ctx, "tenant-other", "d4ab7cs9kr4s73b0c1dh", "staff-other")
		_, err = biz.billing.GetInvoice(other, biz.billing.invoiceOf(order.GetId()).id)
		require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))
	})
}

func (bts *BusinessTestSuite) TestLayaway_Quote() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		cartID := bts.layawayCart(ctx, biz, shop.GetId(), variant.GetId(), "buyer-quote", layawayQty)

		quote, err := biz.orderBiz.QuoteOrderLayaway(ctx, &commercev1.QuoteOrderLayawayRequest{
			ShopId: shop.GetId(), CartId: cartID,
		})
		require.NoError(t, err)
		require.True(t, quote.GetAvailable(), quote.GetReason())
		plan := quote.GetPlan()
		require.Equal(t, commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY, plan.GetFrequency(), "the default plan")
		require.Equal(t, int32(2), plan.GetInstalments())
		require.Equal(t, layawayDeposit, moneyOf(plan.GetDeposit()))
		require.Len(t, plan.GetSchedule(), 2)
		require.Equal(t, int32(20), quote.GetMinDepositPercent())
		require.Len(t, quote.GetOffer().GetInstalmentOptions(), 11, "2 to the policy's 12")
		require.True(t, quote.GetOffer().GetAllowFlexible())
		require.NotNil(t, plan.GetReservedUntil())
		require.Equal(t, 0, biz.billing.callCount("CreateInvoice"), "a quote creates nothing")

		chosen, err := biz.orderBiz.QuoteOrderLayaway(ctx, &commercev1.QuoteOrderLayawayRequest{
			ShopId: shop.GetId(), CartId: cartID, Choice: weekly(4),
		})
		require.NoError(t, err)
		require.Len(t, chosen.GetPlan().GetSchedule(), 4)
		require.Equal(t, layawayEntry, moneyOf(chosen.GetPlan().GetSchedule()[1].GetAmount()))

		cases := []struct {
			name   string
			setup  func()
			choice *commercev1.LayawayChoice
			want   commercev1.LayawayQuoteUnavailable
		}{
			{"over the seller's limit", func() {}, weekly(20),
				commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_CHOICE_NOT_ALLOWED},
			{"billing down", func() { biz.billing.setDown(errors.New("connection refused")) }, nil,
				commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_BILLING_UNAVAILABLE},
			{"seller off", func() {
				biz.billing.setPolicy(billingv1.LayawayPolicy_builder{Enabled: proto.Bool(false)}.Build())
			}, nil, commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_SELLER_DISABLED},
			{"not offered", func() { bts.setShopPolicy(ctx, biz, shop.GetId(), instalmentPolicy()) }, nil,
				commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_NOT_OFFERED},
		}
		for _, tc := range cases {
			tc.setup()
			resp, quoteErr := biz.orderBiz.QuoteOrderLayaway(ctx, &commercev1.QuoteOrderLayawayRequest{
				ShopId: shop.GetId(), CartId: cartID, Choice: tc.choice,
			})
			require.NoError(t, quoteErr, tc.name)
			require.False(t, resp.GetAvailable(), tc.name)
			require.Equal(t, tc.want, resp.GetUnavailable(), tc.name)
			require.NotEmpty(t, resp.GetReason(), tc.name)
			biz.billing.setDown(nil)
			biz.billing.setPolicy(nil)
		}

		// A cart of another shop is refused.
		otherShop := bts.createTestShop(ctx, biz)
		_, err = biz.orderBiz.QuoteOrderLayaway(ctx, &commercev1.QuoteOrderLayawayRequest{
			ShopId: otherShop.GetId(), CartId: cartID,
		})
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	})
}

// A guest chooses layaway on a shop's public page: the plan is created and
// they are sent to pay the deposit.
func (bts *BusinessTestSuite) TestLayaway_StorefrontGuestOrder() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.publicShop(ctx, biz)
		bts.setShopPolicy(ctx, biz, shop.GetId(), layawayPolicy())
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		front := bts.storefront(ctx, svc, biz, &fakeBuyers{})

		order := guestOrder(variant.GetId(), "guest@x.io", "198.51.100.7", layawayQty)
		order.LayawayFrequency, order.LayawayInstalments = "weekly", "4"
		order.Deposit = "10"
		target, err := front.Checkout(context.Background(), shop.GetSlug(), order)
		require.NoError(t, err)
		require.Contains(t, target, "https://pay.example/c/")

		page, err := biz.orderBiz.ListOrders(
			ctx,
			&commercev1.ListOrdersRequest{ShopId: shop.GetId(), LayawayOnly: true},
		)
		require.NoError(t, err)
		require.Len(t, page.Orders, 1)
		placed := page.Orders[0]
		require.Equal(t, int64(10_000_000_000), moneyOf(placed.GetLayaway().GetDeposit()), "the guest's deposit")
		invoice := biz.billing.invoiceOf(placed.GetId())
		require.Equal(t, int64(10), invoice.req.GetLayaway().GetDeposit().GetUnits())
		ref := placed.GetPaymentSessionRef()
		require.Equal(t, checkoutv1.AmountOption_AMOUNT_OPTION_VARIABLE, biz.checkout.requests[ref].GetAmountOption())
		require.Equal(t, int64(10_000_000_000), moneyOf(biz.checkout.requests[ref].GetAmount()))

		// A deposit typed below the minimum is raised, and the page suggests
		// the minimum rather than refusing the typed amount.
		low := guestOrder(variant.GetId(), "guest4@x.io", "198.51.100.10", layawayQty)
		low.LayawayFrequency, low.LayawayInstalments, low.Deposit = "weekly", "4", "1"
		_, err = front.Checkout(context.Background(), shop.GetSlug(), low)
		require.NoError(t, err)

		// A plan the shop does not offer is explained to the guest.
		bad := guestOrder(variant.GetId(), "guest2@x.io", "198.51.100.8", 1)
		bad.LayawayFrequency, bad.LayawayInstalments = "daily", "4"
		_, err = front.Checkout(context.Background(), shop.GetSlug(), bad)
		require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		require.Contains(t, shopperMessage(t, err).Message, "weekly")

		// Billing down: the guest is told layaway is unavailable.
		biz.billing.setDown(connect.NewError(connect.CodeUnavailable, "down"))
		down := guestOrder(variant.GetId(), "guest3@x.io", "198.51.100.9", 1)
		down.LayawayFrequency, down.LayawayInstalments = "weekly", "4"
		_, err = front.Checkout(context.Background(), shop.GetSlug(), down)
		require.Error(t, err)
		require.Contains(t, shopperMessage(t, err).Message, "Layaway is unavailable right now")
	})
}

// A payment landing after billing ended the plan never completes it: it is
// paid back in full, and the order ends with the deposits refunded.
func (bts *BusinessTestSuite) TestLayaway_PaymentAfterThePlanEndedIsPaidBack() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-late-pay")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)

		// The buyer opens a page for the rest, then billing forfeits the plan
		// and commerce stores that before it ends the order.
		result, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{OrderId: order.GetId()})
		require.NoError(t, err)
		biz.billing.forfeit(order.GetId())
		dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
		require.NoError(t, dbPool.DB(ctx, false).Model(&models.Order{}).Where("id = ?", order.GetId()).
			UpdateColumn("layaway_status", models.LayawayForfeited).Error)

		rest := layawayTotal - layawayDeposit
		ref := result.Order.GetPaymentSessionRef()
		biz.checkout.setAmount(ref, nanosMoney(rest))
		biz.checkout.complete(ref, "pay-late")
		_, err = biz.paymentBiz.ConfirmOrderPayment(ctx, order.GetId())
		require.NoError(t, err)
		late := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, models.LayawayForfeited, late.LayawayStatus, "never completed")
		require.NotEqual(t, int32(commercev1.PaymentStatus_PAYMENT_STATUS_PAID), late.PaymentStatus)
		require.Zero(t, late.LayawayRecogniseNanos)

		bts.lookAtLayawaysNow(ctx, svc)
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		ended := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, int32(commercev1.OrderStatus_ORDER_STATUS_CANCELLED), ended.Status)
		var held, excess int64
		for _, r := range ended.Refunds {
			if r.HeldDeposit {
				held += r.AmountNanos
			} else {
				excess += r.AmountNanos
			}
		}
		require.Equal(t, layawayDeposit, held, "the deposit")
		require.Equal(t, rest, excess, "the late payment, in full")
		require.Zero(t, ended.LayawayRecogniseNanos, "no fee, no sale")
	})
}

// A plan billing lapsed after commerce took the deposit (billing's window
// closed before it heard of it) is ended with everything paid back.
func (bts *BusinessTestSuite) TestLayaway_LapseAfterTheDepositIsRefunded() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-lapsed")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)

		biz.billing.lapse(order.GetId())
		bts.lookAtLayawaysNow(ctx, svc)
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		ended := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, int32(commercev1.OrderStatus_ORDER_STATUS_CANCELLED), ended.Status)
		require.Equal(t, models.LayawayLapsed, ended.LayawayStatus)
		require.Len(t, ended.Refunds, 1)
		require.Equal(t, layawayDeposit, ended.Refunds[0].AmountNanos)
		require.Equal(t, startingStock, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
		pending, err := biz.orderBiz.ListOrders(ctx, &commercev1.ListOrdersRequest{
			ShopId: shop.GetId(), LayawayRefundPending: true,
		})
		require.NoError(t, err)
		require.Len(t, pending.Orders, 1, "staff see the lapsed plan's refund pending")

		// The buyer cancelling a plan billing lapsed, before the sweep saw it,
		// ends it the same way.
		other := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-lapsed-2")
		bts.payLayaway(ctx, biz, other.GetId(), layawayDeposit)
		biz.billing.lapse(other.GetId())
		cancelled, err := biz.paymentBiz.CancelOrder(ctx, other.GetId(), "", false)
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CANCELLED, cancelled.GetStatus())
		require.Equal(t, layawayDeposit, moneyOf(cancelled.GetRefunds()[0].GetAmount()))
	})
}

// A plan billing reports ended after commerce saw it paid in full is left
// to staff: the sweep never cancels or refunds it.
func (bts *BusinessTestSuite) TestLayaway_CompletedPlanIsNeverEndedBySweep() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-done")
		bts.payLayaway(ctx, biz, order.GetId(), layawayTotal)

		biz.billing.forfeit(order.GetId())
		bts.lookAtLayawaysNow(ctx, svc)
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, models.LayawayCompleted, stored.LayawayStatus)
		require.Equal(t, int32(commercev1.PaymentStatus_PAYMENT_STATUS_PAID), stored.PaymentStatus)
		require.Empty(t, stored.Refunds)
		require.Equal(t, layawayTotal, stored.LayawayRecogniseNanos)
	})
}

// Billing receipting a payment at another amount than commerce applied
// (a late prompt of an earlier attempt paid) puts the order under review.
func (bts *BusinessTestSuite) TestLayaway_ReceiptAtAnotherAmountIsReviewed() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-attempts")

		biz.billing.setPaidAmount(nanosMoney(10_000_000_000))
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)
		require.NotEmpty(t, bts.storedOrder(ctx, svc, order.GetId()).PaymentReview)
	})
}

// A layaway order not stored after billing created its plan (here, over the
// guest hold cap) has its plan cancelled, so no invoice is left behind.
func (bts *BusinessTestSuite) TestLayaway_PlanOfAnOrderNotStoredIsCancelled() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
		workMan := svc.WorkManager()
		capped := business.NewOrderBusiness(ctx,
			repository.NewOrderRepository(ctx, dbPool, workMan),
			repository.NewOrderLineRepository(ctx, dbPool, workMan),
			repository.NewProductVariantRepository(ctx, dbPool, workMan),
			repository.NewProductRepository(ctx, dbPool, workMan),
			repository.NewShopRepository(ctx, dbPool, workMan),
			repository.NewCartRepository(ctx, dbPool, workMan),
			repository.NewCartLineRepository(ctx, dbPool, workMan),
			biz.pricingBiz,
			business.OrderPolicy{PaymentWindow: 30 * time.Minute, GuestUnitsCap: 1},
			business.WithOrderBilling(biz.orderBilling),
		)
		_, err := capped.CreateGuestOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(), ProfileId: "guest-cap", IdempotencyKey: "cap-1",
			Lines:   []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: 2}},
			Layaway: weekly(4),
		}, nil)
		require.Equal(t, connect.CodeResourceExhausted, connect.CodeOf(err))
		require.Equal(t, 1, biz.billing.callCount("CreateInvoice"))
		require.Equal(t, 1, biz.billing.callCount("CancelLayaway"), "the orphan plan is cancelled")
		for _, inv := range biz.billing.invoices {
			require.Equal(t, models.LayawayCancelled, inv.plan.status)
		}
		require.Equal(t, startingStock, bts.variantStock(ctx, biz, variant.GetProductId(), variant.GetId()))
	})
}

// A buyer cancelling a plan billing already ended gets the order ended as
// billing has it.
func (bts *BusinessTestSuite) TestLayaway_CancelOfAnAlreadyEndedPlan() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop, variant := bts.layawayShop(ctx, biz)
		order := bts.layawayOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-ended")
		bts.payLayaway(ctx, biz, order.GetId(), layawayDeposit)
		biz.billing.forfeit(order.GetId())

		cancelled, err := biz.paymentBiz.CancelOrder(ctx, order.GetId(), "", false)
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CANCELLED, cancelled.GetStatus())
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_FORFEITED, cancelled.GetLayaway().GetStatus())
		require.Equal(t, layawayDeposit, moneyOf(cancelled.GetRefunds()[0].GetAmount()))
	})
}

// A guest previews a plan, places it, then manages it from their order
// page: the session ref they came back with opens it, pays the next
// instalment and cancels it; nothing else does.
func (bts *BusinessTestSuite) TestLayaway_StorefrontBuyerQuotesPaysAndCancels() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.publicShop(ctx, biz)
		bts.setShopPolicy(ctx, biz, shop.GetId(), layawayPolicy())
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		front := bts.storefront(ctx, svc, biz, &fakeBuyers{})
		visitor := context.Background()

		// The quote needs no identity and creates nothing.
		quote, err := front.QuoteLayaway(visitor, shop.GetSlug(), business.StorefrontQuote{
			Quantities:       map[string]int64{variant.GetId(): layawayQty},
			LayawayFrequency: "weekly", LayawayInstalments: "4",
		})
		require.NoError(t, err)
		require.True(t, quote.GetAvailable(), quote.GetReason())
		require.Len(t, quote.GetPlan().GetSchedule(), 4)
		require.Equal(t, layawayDeposit, moneyOf(quote.GetPlan().GetDeposit()))
		require.Equal(t, 0, biz.billing.callCount("CreateInvoice"))

		defaultPlan, err := front.QuoteLayaway(visitor, shop.GetSlug(), business.StorefrontQuote{
			Quantities: map[string]int64{variant.GetId(): 1},
		})
		require.NoError(t, err)
		require.True(t, defaultPlan.GetAvailable(), "no choice quotes the shop's default plan")

		for name, bad := range map[string]business.StorefrontQuote{
			"no items":      {Quantities: map[string]int64{}},
			"bad quantity":  {Quantities: map[string]int64{variant.GetId(): 500}},
			"bad frequency": {Quantities: map[string]int64{variant.GetId(): 1}, LayawayFrequency: "daily"},
			"unknown item":  {Quantities: map[string]int64{"nosuchvariant": 1}},
			"bad deposit":   {Quantities: map[string]int64{variant.GetId(): 1}, Deposit: "abc"},
			"half the pair": {Quantities: map[string]int64{variant.GetId(): 1}, LayawayInstalments: "4"},
		} {
			_, err = front.QuoteLayaway(visitor, shop.GetSlug(), bad)
			require.Error(t, err, name)
			require.NotEmpty(t, shopperMessage(t, err).Message, name)
		}
		_, err = front.QuoteLayaway(visitor, "no-such-shop", business.StorefrontQuote{
			Quantities: map[string]int64{variant.GetId(): 1},
		})
		require.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

		// The guest places the plan and pays the deposit.
		order := guestOrder(variant.GetId(), "planner@x.io", "198.51.100.20", layawayQty)
		order.LayawayFrequency, order.LayawayInstalments = "weekly", "4"
		_, err = front.Checkout(visitor, shop.GetSlug(), order)
		require.NoError(t, err)
		page, err := biz.orderBiz.ListOrders(
			ctx,
			&commercev1.ListOrdersRequest{ShopId: shop.GetId(), LayawayOnly: true},
		)
		require.NoError(t, err)
		require.Len(t, page.Orders, 1)
		placed := page.Orders[0]
		depositRef := placed.GetPaymentSessionRef()
		biz.checkout.setAmount(depositRef, nanosMoney(layawayDeposit))
		biz.checkout.complete(depositRef, "pay-deposit")

		// The ref opens the order, settling the payment it came back from.
		mine, err := front.BuyerOrder(visitor, shop.GetSlug(), placed.GetId(), depositRef)
		require.NoError(t, err)
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE, mine.GetLayaway().GetStatus())
		require.Equal(t, layawayDeposit, moneyOf(mine.GetLayaway().GetPaid()))

		// Anything else looks like no order at all.
		other := bts.publicShop(ctx, biz)
		for name, try := range map[string][3]string{
			"made-up ref":  {shop.GetSlug(), placed.GetId(), "not-a-session-ref"},
			"other shop":   {other.GetSlug(), placed.GetId(), depositRef},
			"malformed id": {shop.GetSlug(), "../etc", depositRef},
		} {
			_, err = front.BuyerOrder(visitor, try[0], try[1], try[2])
			require.Equal(t, connect.CodeNotFound, connect.CodeOf(err), name)
		}

		// Paying the next instalment opens a session for it.
		target, err := front.PayNextInstalment(visitor, shop.GetSlug(), placed.GetId(), depositRef, "198.51.100.20")
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(target, "https://pay.example/c/"), target)
		latest := bts.storedOrder(ctx, svc, placed.GetId())
		nextRef := latest.PaymentSessionRef
		require.NotEqual(t, depositRef, nextRef)
		require.Equal(t, layawayEntry, moneyOf(biz.checkout.requests[nextRef].GetAmount()), "the next instalment")
		require.Equal(t, "https://api.example/commerce/shop/"+shop.GetSlug(),
			biz.checkout.requests[nextRef].GetReturnUrl())

		// The buyer cancels: the deposit is paid back.
		cancelled, err := front.CancelLayaway(visitor, shop.GetSlug(), placed.GetId(), nextRef, "198.51.100.20")
		require.NoError(t, err)
		require.Equal(t, commercev1.LayawayStatus_LAYAWAY_STATUS_CANCELLED, cancelled.GetLayaway().GetStatus())
		require.Equal(t, billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_CUSTOMER,
			biz.billing.cancelInitiators[len(biz.billing.cancelInitiators)-1])
		require.Len(t, cancelled.GetRefunds(), 1)

		// An ended plan takes no more payments or cancels.
		_, err = front.PayNextInstalment(visitor, shop.GetSlug(), placed.GetId(), nextRef, "198.51.100.20")
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
		_, err = front.CancelLayaway(visitor, shop.GetSlug(), placed.GetId(), nextRef, "198.51.100.20")
		require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

		// A shop that keeps cancelling to itself: the buyer is told so.
		biz.billing.setPolicy(billingv1.LayawayPolicy_builder{
			Enabled: proto.Bool(true), MinDepositPercent: proto.Int32(20), MaxInstalments: proto.Int32(12),
			CustomerCancel: proto.Bool(false), GraceDays: proto.Int32(fakeGrace),
		}.Build())
		locked := guestOrder(variant.GetId(), "locked@x.io", "198.51.100.21", 1)
		locked.LayawayFrequency, locked.LayawayInstalments = "weekly", "2"
		_, err = front.Checkout(visitor, shop.GetSlug(), locked)
		require.NoError(t, err)
		page, err = biz.orderBiz.ListOrders(ctx, &commercev1.ListOrdersRequest{
			ShopId: shop.GetId(), LayawayStatuses: []commercev1.LayawayStatus{
				commercev1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT,
			},
		})
		require.NoError(t, err)
		require.Len(t, page.Orders, 1)
		_, err = front.CancelLayaway(visitor, shop.GetSlug(), page.Orders[0].GetId(),
			page.Orders[0].GetPaymentSessionRef(), "198.51.100.21")
		require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
		require.Contains(t, shopperMessage(t, err).Message, "contact the shop")
	})
}
