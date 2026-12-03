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
	"testing"
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/security"
	"github.com/stretchr/testify/require"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/models"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
	"github.com/antinvestor/service-commerce/pkg/dbrole"
)

const (
	sellerTenant    = "tenant-seller"
	sellerPartition = "d4ab7cs9kr4s73b0c1dg"
)

// sellerCtx acts as a seller of its own partition. Partition ids are xids,
// which the payment chart's account ids are derived from.
func (bts *BusinessTestSuite) sellerCtx(ctx context.Context) context.Context {
	if security.ClaimsFromContext(ctx) != nil {
		return ctx
	}
	return bts.WithAuthClaims(ctx, sellerTenant, sellerPartition, "seller-staff")
}

// storedOrder reads the order row as commerce keeps it.
func (bts *BusinessTestSuite) storedOrder(ctx context.Context, svc *frame.Service, orderID string) *models.Order {
	order, err := bts.orderRepo(ctx, svc).GetWithLines(ctx, orderID)
	bts.Require().NoError(err)
	return order
}

// dueBillingNow makes the order's next billing attempt due.
func (bts *BusinessTestSuite) dueBillingNow(ctx context.Context, svc *frame.Service, orderID string) {
	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
	bts.Require().NoError(dbPool.DB(ctx, false).Model(&models.Order{}).Where("id = ?", orderID).
		UpdateColumn("billing_next_attempt_at", nil).Error)
}

func (bts *BusinessTestSuite) TestBilling_OrderIsInvoicedOnceInTheSellerPartition() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		partition := security.ClaimsFromContext(ctx).GetPartitionID()

		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-inv", 2)
		invoice := biz.billing.invoiceOf(order.GetId())
		require.NotNil(t, invoice, "the order is invoiced when it is placed")
		req := invoice.req
		require.Equal(t, business.BillingSourceType, req.GetSourceType())
		require.Equal(t, "order:"+order.GetId(), req.GetSourceRef(), "the checkout session's order_ref")
		require.Equal(t, "buyer-inv", req.GetProfileId())
		require.Equal(t, "USD", req.GetCurrency())
		require.True(t, req.GetIssue())
		require.False(t, req.GetDeliver(), "commerce's own message carries the invoice")
		require.Zero(t, req.GetPaymentTermsDays(), "pay now")
		require.False(t, req.GetAllowPartPayment())
		require.Len(t, req.GetLines(), 1)
		line := req.GetLines()[0]
		require.Equal(t, variant.GetSku(), line.GetItemRef())
		require.Equal(t, "sku", line.GetItemType())
		require.Equal(t, "2", line.GetQuantity())
		require.Equal(t, int64(10), line.GetUnitPrice().GetUnits())
		require.Equal(t, int32(500_000_000), line.GetUnitPrice().GetNanos())
		require.Empty(t, line.GetTaxRate(), "no tax until shops have tax settings")
		require.Equal(t, partition, invoice.partition)
		require.Equal(t, int64(21_000_000_000), invoice.totalNanos, "billing's total is the order's")

		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.Equal(t, invoice.id, stored.BillingInvoiceID)
		require.Equal(t, "https://pay.example/d/"+invoice.id, stored.BillingInvoiceURL)
		require.False(t, stored.BillingDirty)
		require.Empty(t, stored.BillingError)

		// A sync with nothing new asks billing for nothing.
		creates := biz.billing.callCount("CreateInvoice")
		biz.orderBilling.Sync(ctx, order.GetId())
		require.Equal(t, creates, biz.billing.callCount("CreateInvoice"))

		// A response lost on the way back: commerce asks again and billing
		// answers with the same invoice.
		dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
		require.NoError(t, dbPool.DB(ctx, false).Model(&models.Order{}).Where("id = ?", order.GetId()).
			UpdateColumn("billing_invoice_id", "").Error)
		biz.orderBilling.Sync(ctx, order.GetId())
		require.Equal(t, creates+1, biz.billing.callCount("CreateInvoice"))
		require.Equal(t, invoice.id, bts.storedOrder(ctx, svc, order.GetId()).BillingInvoiceID)
		require.Len(t, biz.billing.invoices, 1, "still one invoice")

		// A back-office sale settled by invoice: terms and part payments
		// follow the shop's policy.
		bts.setShopPolicy(ctx, biz, shop.GetId(), instalmentPolicy())
		sale, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(), ProfileId: "customer-b2b", IdempotencyKey: "sale-1",
			Lines: []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: 1}},
		})
		require.NoError(t, err)
		saleInvoice := biz.billing.invoiceOf(sale.GetId())
		require.NotNil(t, saleInvoice)
		require.Equal(t, int32(7), saleInvoice.req.GetPaymentTermsDays())
		require.True(t, saleInvoice.req.GetAllowPartPayment())

		// Replaying the create is not a new sale and not a new invoice.
		creates = biz.billing.callCount("CreateInvoice")
		replay, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(), ProfileId: "customer-b2b", IdempotencyKey: "sale-1",
			Lines: []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: 1}},
		})
		require.NoError(t, err)
		require.Equal(t, sale.GetId(), replay.GetId())
		require.Equal(t, creates, biz.billing.callCount("CreateInvoice"))
	})
}

func (bts *BusinessTestSuite) TestBilling_EveryCheckoutInstalmentIsReceipted() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		bts.setShopPolicy(ctx, biz, shop.GetId(), instalmentPolicy())
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-rct", 2) // 21.00
		invoice := biz.billing.invoiceOf(order.GetId())
		require.True(t, invoice.req.GetAllowPartPayment())
		require.Equal(t, int32(7), invoice.req.GetPaymentTermsDays())

		deposit, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{
			OrderId: order.GetId(), Amount: usd(7, 0),
		})
		require.NoError(t, err)
		require.Equal(t, []string{"https://pay.example/d/" + invoice.id}, biz.notifier.linked("placed", order.GetId()),
			"the order message links billing's invoice")
		biz.checkout.complete(deposit.Order.GetPaymentSessionRef(), "pay-dep")
		_, err = biz.paymentBiz.ConfirmOrderPayment(ctx, order.GetId())
		require.NoError(t, err)

		require.Len(t, invoice.receipts, 1)
		require.Equal(t, billingv1.ReceiptKind_RECEIPT_KIND_PAYMENT, invoice.receiptReqs[0].GetKind())
		require.Equal(t, deposit.Order.GetPaymentSessionRef(), invoice.receiptReqs[0].GetCheckoutSessionRef(),
			"billing verifies the payment by its checkout session")
		require.Equal(t, []string{invoice.receipts[0].GetHostedUrl()}, biz.notifier.linked("instalment", order.GetId()))

		balance, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{OrderId: order.GetId()})
		require.NoError(t, err)
		biz.checkout.complete(balance.Order.GetPaymentSessionRef(), "pay-bal")
		paid, err := biz.paymentBiz.ConfirmOrderPayment(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.PaymentStatus_PAYMENT_STATUS_PAID, paid.GetPaymentStatus())

		require.Len(t, invoice.receipts, 2, "one receipt per instalment")
		require.Equal(t, int64(21_000_000_000), invoice.paidNanos)
		require.Equal(t, []string{invoice.receipts[1].GetHostedUrl()}, biz.notifier.linked("paid", order.GetId()),
			"the paid message links the receipt of the payment that completed it")

		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.Len(t, stored.Payments, 2)
		for i, p := range stored.Payments {
			require.Equal(t, invoice.receipts[i].GetId(), p.BillingReceiptID)
			require.Equal(t, invoice.receipts[i].GetPromptId(), p.BillingPromptID)
		}
		require.False(t, stored.BillingDirty)

		// Confirming again, or a sweep, receipts nothing twice.
		_, err = biz.paymentBiz.ConfirmOrderPayment(ctx, order.GetId())
		require.NoError(t, err)
		biz.orderBilling.Sync(ctx, order.GetId())
		require.Len(t, invoice.receipts, 2)
		for _, partition := range biz.billing.seenPartitions() {
			require.Equal(t, security.ClaimsFromContext(ctx).GetPartitionID(), partition)
		}
	})
}

func (bts *BusinessTestSuite) TestBilling_RecordedPaymentIsReceiptedOnItsReference() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		bts.setShopPolicy(ctx, biz, shop.GetId(), instalmentPolicy())
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		sale, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(), ProfileId: "customer-cash",
			Lines: []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: 2}},
		})
		require.NoError(t, err)

		for range 2 {
			_, err = biz.paymentBiz.RecordOrderPayment(ctx, business.RecordedPayment{
				OrderID: sale.GetId(), Amount: usd(10, 0), Reference: "CASH-001", RecordedBy: "staff-1",
			})
			require.NoError(t, err)
		}

		invoice := biz.billing.invoiceOf(sale.GetId())
		require.Len(t, invoice.receipts, 1, "a reference is receipted once")
		req := invoice.receiptReqs[0]
		require.Equal(t, billingv1.ReceiptKind_RECEIPT_KIND_RECORDED, req.GetKind())
		require.Equal(t, "CASH-001", req.GetReference(), "the shop's own reference, as the shop wrote it")
		require.Equal(t, int64(10), req.GetAmount().GetUnits())
		require.Equal(t, "USD", req.GetAmount().GetCurrencyCode())
		require.NotNil(t, req.GetPaidAt())
		require.Empty(t, req.GetCheckoutSessionRef())
		require.Equal(
			t,
			invoice.receipts[0].GetId(),
			bts.storedOrder(ctx, svc, sale.GetId()).Payments[0].BillingReceiptID,
		)
	})
}

func (bts *BusinessTestSuite) TestBilling_RefundsAndCancellationsAreCredited() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		bts.setShopPolicy(ctx, biz, shop.GetId(), instalmentPolicy())
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		// Paid in full, then cancelled by staff: the refund is credited once
		// the payment service confirms it, and nothing else is.
		paid := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-ref", 1)
		bts.payOrder(ctx, biz, paid.GetId())
		_, err := biz.paymentBiz.CancelOrder(ctx, paid.GetId(), "damaged", true)
		require.NoError(t, err)
		paidInvoice := biz.billing.invoiceOf(paid.GetId())
		require.Empty(t, paidInvoice.creditNotes, "a refund is credited when it is confirmed, not when raised")
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Len(t, paidInvoice.creditNotes, 1)
		note := paidInvoice.creditNoteRq[0]
		require.Equal(t, billingv1.CreditNoteReason_CREDIT_NOTE_REASON_REFUND, note.GetReason())
		require.Equal(t, int64(10), note.GetAmount().GetUnits())
		require.Equal(t, int32(500_000_000), note.GetAmount().GetNanos())
		require.Equal(t, models.RefundReferencePrefix+paid.GetId()+":cancel", note.GetReference())
		require.Equal(t, paidInvoice.receipts[0].GetId(), note.GetReceiptId())
		require.Equal(t, paidInvoice.receipts[0].GetPromptId(), note.GetPromptId())
		stored := bts.storedOrder(ctx, svc, paid.GetId())
		require.Equal(t, paidInvoice.creditNotes[0].GetId(), stored.Refunds[0].BillingCreditNoteID)
		require.Empty(t, stored.BillingCancelNoteID, "nothing was left unpaid")

		// Never paid, cancelled by the buyer: what was invoiced is cancelled.
		unpaid := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-can", 2)
		_, err = biz.paymentBiz.CancelOrder(ctx, unpaid.GetId(), "changed my mind", false)
		require.NoError(t, err)
		unpaidInvoice := biz.billing.invoiceOf(unpaid.GetId())
		require.Len(t, unpaidInvoice.creditNotes, 1)
		cancel := unpaidInvoice.creditNoteRq[0]
		require.Equal(t, billingv1.CreditNoteReason_CREDIT_NOTE_REASON_CANCELLATION, cancel.GetReason())
		require.Equal(t, int64(21), cancel.GetAmount().GetUnits())
		require.Equal(t, "commerce-cancel:"+unpaid.GetId(), cancel.GetReference())

		// Part paid, then cancelled by staff: the deposit's refund and the
		// unpaid balance are credited, which together cover the invoice.
		part := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-part", 2) // 21.00
		deposit, err := biz.paymentBiz.CheckoutOrder(ctx, &commercev1.CheckoutOrderRequest{
			OrderId: part.GetId(), Amount: usd(7, 0),
		})
		require.NoError(t, err)
		biz.checkout.complete(deposit.Order.GetPaymentSessionRef(), "pay-part")
		_, err = biz.paymentBiz.ConfirmOrderPayment(ctx, part.GetId())
		require.NoError(t, err)
		_, err = biz.paymentBiz.CancelOrder(ctx, part.GetId(), "out of stock", true)
		require.NoError(t, err)
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		partInvoice := biz.billing.invoiceOf(part.GetId())
		require.Len(t, partInvoice.creditNotes, 2)
		require.Equal(t, partInvoice.totalNanos, partInvoice.creditNanos)

		// Sweeps after the fact credit nothing twice.
		for _, id := range []string{paid.GetId(), unpaid.GetId(), part.GetId()} {
			biz.orderBilling.Sync(ctx, id)
		}
		require.Len(t, paidInvoice.creditNotes, 1)
		require.Len(t, unpaidInvoice.creditNotes, 1)
		require.Len(t, partInvoice.creditNotes, 2)
	})
}

func (bts *BusinessTestSuite) TestBilling_UnavailableIsRetriedByTheSweep() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		partition := security.ClaimsFromContext(ctx).GetPartitionID()

		biz.billing.setDown(connect.NewError(connect.CodeUnavailable, "billing is down"))
		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-down", 2)
		paid := bts.payOrder(ctx, biz, order.GetId())
		require.Equal(t, commercev1.PaymentStatus_PAYMENT_STATUS_PAID, paid.GetPaymentStatus(),
			"the order flow never waits for billing")
		require.Equal(t, []string{""}, biz.notifier.linked("placed", order.GetId()), "sent without the link")
		require.Equal(t, []string{""}, biz.notifier.linked("paid", order.GetId()))

		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.True(t, stored.BillingDirty)
		require.Empty(t, stored.BillingInvoiceID)
		require.Contains(t, stored.BillingError, "billing is down")
		require.NotNil(t, stored.BillingNextAttemptAt)
		require.True(t, stored.BillingNextAttemptAt.After(time.Now()), "backed off")
		require.Positive(t, stored.BillingAttempts)

		// Not due yet: the sweep leaves it alone.
		calls := biz.billing.callCount("CreateInvoice")
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Equal(t, calls, biz.billing.callCount("CreateInvoice"))

		// Billing is back and the attempt is due: the scheduled sweep, which
		// runs across tenants, sends everything in the seller's partition.
		biz.billing.setDown(nil)
		bts.dueBillingNow(ctx, svc, order.GetId())
		sweep := dbrole.AcrossTenants(context.Background(), "test sweep")
		_, err = biz.paymentBiz.ReconcilePayments(sweep, "", 0)
		require.NoError(t, err)

		invoice := biz.billing.invoiceOf(order.GetId())
		require.NotNil(t, invoice)
		require.Equal(t, partition, invoice.partition, "billing writes in the seller's partition")
		require.Len(t, invoice.receipts, 1)
		stored = bts.storedOrder(ctx, svc, order.GetId())
		require.False(t, stored.BillingDirty)
		require.Empty(t, stored.BillingError)
		require.Zero(t, stored.BillingAttempts)
		require.Equal(t, invoice.receipts[0].GetId(), stored.Payments[0].BillingReceiptID)
		require.Equal(t, invoice.id, stored.BillingInvoiceID)
	})
}

func (bts *BusinessTestSuite) TestBilling_RefusalIsRecordedAndNotRetried() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		biz.billing.setRefuse(connect.NewError(connect.CodeInvalidArgument, "contact is malformed"))
		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-refused", 1)
		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.False(t, stored.BillingDirty, "an invalid request is not retried until the order changes")
		require.Contains(t, stored.BillingError, "contact is malformed")

		calls := biz.billing.callCount("CreateInvoice")
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Equal(t, calls, biz.billing.callCount("CreateInvoice"))
		require.Zero(t, biz.billing.callCount("RecordPayment"))

		// The next change to the order tries again.
		biz.billing.setRefuse(nil)
		bts.payOrder(ctx, biz, order.GetId())
		invoice := biz.billing.invoiceOf(order.GetId())
		require.NotNil(t, invoice)
		require.Len(t, invoice.receipts, 1)
		require.Empty(t, bts.storedOrder(ctx, svc, order.GetId()).BillingError)
	})
}

// A failed precondition (an issuer not set up yet) may be lifted by the
// seller, so it is retried once a day, a bounded number of times, without
// anyone touching the order.
func (bts *BusinessTestSuite) TestBilling_FailedPreconditionIsRetriedDaily() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)

		biz.billing.setRefuse(connect.NewError(connect.CodeFailedPrecondition, "issuer is not set up"))
		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-later", 1)
		stored := bts.storedOrder(ctx, svc, order.GetId())
		require.True(t, stored.BillingDirty)
		require.Contains(t, stored.BillingError, "issuer is not set up")
		require.NotNil(t, stored.BillingNextAttemptAt)
		require.WithinDuration(t, time.Now().Add(24*time.Hour), *stored.BillingNextAttemptAt, time.Minute,
			"once a day, not on the fast backoff")

		// Not due: the sweep leaves it alone.
		calls := biz.billing.callCount("CreateInvoice")
		_, err := biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Equal(t, calls, biz.billing.callCount("CreateInvoice"))

		// The seller sets the issuer up; the next daily attempt invoices
		// the order with nothing else happening to it.
		biz.billing.setRefuse(nil)
		bts.dueBillingNow(ctx, svc, order.GetId())
		_, err = biz.paymentBiz.ReconcilePayments(dbrole.AcrossTenants(context.Background(), "test sweep"), "", 0)
		require.NoError(t, err)
		require.NotNil(t, biz.billing.invoiceOf(order.GetId()))
		stored = bts.storedOrder(ctx, svc, order.GetId())
		require.False(t, stored.BillingDirty)
		require.Empty(t, stored.BillingError)

		// The daily retries end: past the cap the refusal is only recorded.
		biz.billing.setRefuse(connect.NewError(connect.CodeFailedPrecondition, "issuer is not set up"))
		capped := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-capped", 1)
		require.NoError(t, dbPool.DB(ctx, false).Model(&models.Order{}).Where("id = ?", capped.GetId()).
			UpdateColumns(map[string]any{"billing_attempts": 30, "billing_next_attempt_at": nil}).Error)
		calls = biz.billing.callCount("CreateInvoice")
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		require.Equal(t, calls+1, biz.billing.callCount("CreateInvoice"), "the last daily attempt")
		stored = bts.storedOrder(ctx, svc, capped.GetId())
		require.False(t, stored.BillingDirty, "no retries past the cap")
		require.Contains(t, stored.BillingError, "issuer is not set up")
	})
}

// A payment billing refused is never receipted, so the refund that later
// credits it does not wait for that receipt forever.
func (bts *BusinessTestSuite) TestBilling_RefundOfARefusedPaymentIsNotRetriedForever() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		sale, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(), ProfileId: "customer-refused",
			Lines: []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: 1}},
		})
		require.NoError(t, err)
		require.NotNil(t, biz.billing.invoiceOf(sale.GetId()))

		biz.billing.setRefuse(connect.NewError(connect.CodeFailedPrecondition, "part payments are not enabled"))
		_, err = biz.paymentBiz.RecordOrderPayment(ctx, business.RecordedPayment{
			OrderID: sale.GetId(), Amount: usd(10, 500_000_000), Reference: "CASH-R",
		})
		require.NoError(t, err)
		_, err = biz.paymentBiz.CancelOrder(ctx, sale.GetId(), "returned", true)
		require.NoError(t, err)
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)

		stored := bts.storedOrder(ctx, svc, sale.GetId())
		require.Equal(t, models.RefundConfirmed, stored.Refunds[0].Status)
		require.Contains(t, stored.BillingError, "no receipt to credit")
		// Only the refused receipt's daily retry is left; nothing loops on
		// the fast backoff.
		require.True(t, stored.BillingDirty)
		require.NotNil(t, stored.BillingNextAttemptAt)
		require.WithinDuration(t, time.Now().Add(24*time.Hour), *stored.BillingNextAttemptAt, time.Minute)
	})
}
