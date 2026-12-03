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

	ledgerv1 "buf.build/gen/go/antinvestor/ledger/protocolbuffers/go/v1"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/frame/v3/security"
	"github.com/stretchr/testify/require"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// signedEntries maps each entry's account to its amount in nanos: a debit
// positive, a credit negative.
func signedEntries(txn *ledgerv1.CreateTransactionRequest) map[string]int64 {
	out := map[string]int64{}
	for _, e := range txn.GetEntries() {
		v := e.GetAmount().GetUnits()*1_000_000_000 + int64(e.GetAmount().GetNanos())
		if e.GetCredit() {
			v = -v
		}
		out[e.GetAccountId()] += v
	}
	return out
}

func (bts *BusinessTestSuite) ledgerPostingOf(
	ctx context.Context,
	svc *frame.Service,
	shopID, day string,
) (*models.LedgerPosting, error) {
	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
	return repository.NewLedgerPostingRepository(ctx, dbPool, svc.WorkManager()).GetByShopAndDay(ctx, shopID, day)
}

// The end-of-day posting books checkout money once: the payment core booked
// it on receipt as DR operator / CR suspense, and commerce matches it to the
// day's sales by relieving that suspense, not by debiting a receivable of
// its own. Money the shop took itself stays on its receivable.
func (bts *BusinessTestSuite) TestEndOfDay_ChartMatchesCheckoutMoneyToSuspense() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		partition := security.ClaimsFromContext(ctx).GetPartitionID()

		// a: 21.00 through checkout.
		a := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-a", 2)
		bts.payOrder(ctx, biz, a.GetId())
		// b: 21.00 the shop took in cash.
		b, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(), ProfileId: "buyer-b",
			Lines: []*commercev1.CreateOrderLine{{VariantId: variant.GetId(), Quantity: 2}},
		})
		require.NoError(t, err)
		_, err = biz.paymentBiz.RecordOrderPayment(ctx, business.RecordedPayment{
			OrderID: b.GetId(), Amount: usd(21, 0), Reference: "CASH-B",
		})
		require.NoError(t, err)
		// d: 10.50 through checkout, refunded; the payment service failed the
		// refund and the shop paid the buyer back itself.
		d := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-d", 1)
		bts.payOrder(ctx, biz, d.GetId())
		_, err = biz.paymentBiz.CancelOrder(ctx, d.GetId(), "damaged", true)
		require.NoError(t, err)
		biz.refunds.failAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		failed, err := biz.orderBiz.GetOrder(ctx, d.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderRefundStatus_ORDER_REFUND_STATUS_FAILED, failed.GetRefunds()[0].GetStatus())
		_, err = biz.paymentBiz.ResolveOrderRefund(ctx, business.RefundResolution{
			OrderID: d.GetId(), RefundID: failed.GetRefunds()[0].GetId(), ResolvedBy: "staff-1",
			Resolution: commercev1.OrderRefundResolution_ORDER_REFUND_RESOLUTION_PAID_BACK,
		})
		require.NoError(t, err)
		// c: 10.50 through checkout, refunded through the payment service.
		c := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-c", 1)
		bts.payOrder(ctx, biz, c.GetId())
		_, err = biz.paymentBiz.CancelOrder(ctx, c.GetId(), "damaged", true)
		require.NoError(t, err)
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)

		today := time.Now().UTC().Format("2006-01-02")
		ledgerBiz := bts.ledgerAt(ctx, svc, biz, 24*time.Hour)
		postings, err := ledgerBiz.RunEndOfDayLedger(ctx, shop.GetId(), today)
		require.NoError(t, err)
		require.Len(t, postings, 1)
		require.Empty(t, postings[0].GetError())
		require.Equal(t, int64(63), postings[0].GetSales().GetUnits()) // 21 + 21 + 10.50 + 10.50
		require.Equal(t, int64(21), postings[0].GetRefunds().GetUnits())

		posted := biz.ledger.posted()
		require.Len(t, posted, 1)
		require.Equal(t, partition, biz.ledger.partitions[0], "posted in the seller's partition")
		suspense := partition + "-suspense-usd"
		require.Equal(t, map[string]int64{
			// 21 + 10.50 + 10.50 collected through checkout, less c's 10.50
			// paid back through the payment service.
			suspense: 31_500_000_000,
			// b's cash, less d's refund the shop paid itself.
			"recv-" + shop.GetId(): 10_500_000_000,
			// Net sales.
			"sales-" + shop.GetId(): -42_000_000_000,
		}, signedEntries(posted[0]))
		require.Equal(t, partition, biz.ledger.suspense[suspense])

		stored, err := bts.ledgerPostingOf(ctx, svc, shop.GetId(), today)
		require.NoError(t, err)
		require.Equal(t, int64(31_500_000_000), stored.SuspenseNanos)
		require.Equal(t, int64(10_500_000_000), stored.ReceivableNanos)

		// The day posts once.
		rerun, err := ledgerBiz.RunEndOfDayLedger(ctx, shop.GetId(), today)
		require.NoError(t, err)
		require.Equal(t, postings[0].GetTransactionId(), rerun[0].GetTransactionId())
		require.Len(t, biz.ledger.posted(), 1)
	})
}

// A refund paid out through the payment service on a later day than its
// sale is the mirror image: DR sales / CR suspense, which the core's payout
// relieves (DR suspense / CR operator).
func (bts *BusinessTestSuite) TestEndOfDay_LaterRefundCreditsSuspense() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.sellerCtx(ctx)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		partition := security.ClaimsFromContext(ctx).GetPartitionID()

		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-later", 2)
		bts.payOrder(ctx, biz, order.GetId())
		// The sale belongs to yesterday.
		dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
		require.NoError(t, dbPool.DB(ctx, false).Model(&models.OrderPayment{}).Where("order_id = ?", order.GetId()).
			UpdateColumn("paid_at", time.Now().Add(-24*time.Hour)).Error)
		yesterday := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02")
		today := time.Now().UTC().Format("2006-01-02")
		ledgerBiz := bts.ledgerAt(ctx, svc, biz, 24*time.Hour)
		_, err := ledgerBiz.RunEndOfDayLedger(ctx, shop.GetId(), yesterday)
		require.NoError(t, err)

		_, err = biz.paymentBiz.CancelOrder(ctx, order.GetId(), "returned", true)
		require.NoError(t, err)
		biz.refunds.confirmAll()
		_, err = biz.paymentBiz.ReconcilePayments(ctx, "", 0)
		require.NoError(t, err)
		postings, err := ledgerBiz.RunEndOfDayLedger(ctx, shop.GetId(), today)
		require.NoError(t, err)
		require.Empty(t, postings[0].GetError())

		posted := biz.ledger.posted()
		require.Len(t, posted, 2)
		suspense := partition + "-suspense-usd"
		require.Equal(t, map[string]int64{suspense: 21_000_000_000, "sales-" + shop.GetId(): -21_000_000_000},
			signedEntries(posted[0]), "the sale relieves suspense")
		require.Equal(t, map[string]int64{suspense: -21_000_000_000, "sales-" + shop.GetId(): 21_000_000_000},
			signedEntries(posted[1]), "the refund is the mirror image")
	})
}

// Without a partition that can name the payment chart, checkout money is
// not booked to a made-up account: the day fails and is retried.
func (bts *BusinessTestSuite) TestEndOfDay_UnchartablePartitionFailsTheDay() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		ctx = bts.WithAuthClaims(ctx, "tenant-x", "not-an-xid", "staff-x")
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())
		order := bts.buyerOrder(ctx, biz, shop.GetId(), variant.GetId(), "buyer-x", 1)
		bts.payOrder(ctx, biz, order.GetId())

		postings, err := bts.ledgerAt(ctx, svc, biz, 24*time.Hour).
			RunEndOfDayLedger(ctx, shop.GetId(), time.Now().UTC().Format("2006-01-02"))
		require.NoError(t, err)
		require.Contains(t, postings[0].GetError(), "payment suspense account")
		require.Empty(t, biz.ledger.posted())
	})
}
