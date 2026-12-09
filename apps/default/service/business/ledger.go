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

package business

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	ledgerv1 "buf.build/gen/go/antinvestor/ledger/protocolbuffers/go/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/data"
	"github.com/pitabwire/util"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/notifications"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
	"github.com/antinvestor/service-commerce/pkg/paymentchart"
)

// LedgerGateway is the slice of the ledger service end-of-day posting uses.
// Every call runs in the shop's own tenancy: the shop's book and the
// payment core's accounts it posts against belong to the seller's
// partition, whoever runs the posting.
type LedgerGateway interface {
	// EnsureShopBook makes sure the shop's book, ledgers, and the two
	// accounts commerce posts to exist, returning the account ids.
	EnsureShopBook(ctx context.Context, shop *models.Shop, bookType string) (*ShopAccounts, error)
	// EnsureSuspenseAccount makes sure the payment core's suspense account
	// of the shop's partition exists in currency, returning its id.
	EnsureSuspenseAccount(ctx context.Context, shop *models.Shop, currency string) (string, error)
	// PostTransaction records one balanced transaction and returns its id.
	PostTransaction(ctx context.Context, shop *models.Shop, req *ledgerv1.CreateTransactionRequest) (string, error)
}

// ShopAccounts are the ledger accounts a shop's takings move between.
type ShopAccounts struct {
	BookID string
	// Receivable is the asset account for money the shop took itself (cash,
	// bank transfer) and recorded against its orders.
	ReceivableAccountID string
	// Sales is the income account credited with the day's sales.
	SalesAccountID string
	// SuspenseAccountID is the payment core's suspense account, holding
	// money collected through checkout until a sale is matched to it. Set
	// only for days with checkout money.
	SuspenseAccountID string
}

// LedgerPolicy carries the deployment knobs for end-of-day posting.
type LedgerPolicy struct {
	BookType string
	// Timezone decides where a trading day starts and ends.
	Timezone string
	// Clock tells the time; nil is the system clock.
	Clock func() time.Time
}

type LedgerBusiness interface {
	// RunEndOfDayLedger merges each shop's paid and refunded orders for a
	// trading day into one ledger transaction. Empty shopID means every
	// shop; empty date means yesterday.
	RunEndOfDayLedger(ctx context.Context, shopID, date string) ([]*commercev1.LedgerPosting, error)
}

func NewLedgerBusiness(
	_ context.Context,
	orderRepo repository.OrderRepository,
	shopRepo repository.ShopRepository,
	postingRepo repository.LedgerPostingRepository,
	gateway LedgerGateway,
	notifier notifications.Notifier,
	policy LedgerPolicy,
) LedgerBusiness {
	if policy.BookType == "" {
		policy.BookType = defaultBookType
	}
	if policy.Clock == nil {
		policy.Clock = time.Now
	}
	return &ledgerBusiness{
		orderRepo:   orderRepo,
		shopRepo:    shopRepo,
		postingRepo: postingRepo,
		gateway:     gateway,
		notifier:    notifier,
		policy:      policy,
	}
}

const (
	defaultBookType    = "merchant"
	tradingDayLayout   = "2006-01-02"
	metadataTradingDay = "trading_day"
	// failedRetryDays is how far back each run retries failed postings.
	failedRetryDays = 7
	// maxFailedRetries caps the failed postings retried in one run.
	maxFailedRetries = 500
)

// shopsPerPage is how many shops an all-shops run loads at a time.
var shopsPerPage = 200 //nolint:gochecknoglobals // tests page with a smaller size

type ledgerBusiness struct {
	orderRepo   repository.OrderRepository
	shopRepo    repository.ShopRepository
	postingRepo repository.LedgerPostingRepository
	gateway     LedgerGateway
	notifier    notifications.Notifier
	policy      LedgerPolicy
}

func (lb *ledgerBusiness) RunEndOfDayLedger(
	ctx context.Context,
	shopID, date string,
) ([]*commercev1.LedgerPosting, error) {
	if lb.gateway == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, "ledger posting is not configured")
	}

	loc, err := lb.location()
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	now := lb.policy.Clock()
	day, to, err := tradingDayBounds(date, loc, now)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
	}

	// Days that failed earlier are retried first, so what they had claimed
	// is posted on its own day.
	results, err := lb.retryFailed(ctx, shopID, day, loc, now)
	if err != nil {
		return results, err
	}

	err = lb.eachShop(ctx, shopID, func(shop *models.Shop) {
		results = append(results, lb.postShopDay(ctx, shop, day, to).ToAPI())
	})
	return results, err
}

// eachShop calls fn for the one shop asked for, or for every shop, a page
// at a time.
func (lb *ledgerBusiness) eachShop(ctx context.Context, shopID string, fn func(*models.Shop)) error {
	if shopID != "" {
		shop, err := lb.shopRepo.GetByID(ctx, shopID)
		if err != nil {
			return data.ErrorConvertToAPI(err)
		}
		fn(shop)
		return nil
	}
	page := repository.Page{Limit: shopsPerPage}
	for {
		shops, next, err := lb.shopRepo.List(ctx, page)
		if err != nil {
			return data.ErrorConvertToAPI(err)
		}
		for _, shop := range shops {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fn(shop)
		}
		if next == nil {
			return nil
		}
		page.After = next
	}
}

// retryFailed posts again every failed day of the last failedRetryDays
// before day.
func (lb *ledgerBusiness) retryFailed(
	ctx context.Context,
	shopID, day string,
	loc *time.Location,
	now time.Time,
) ([]*commercev1.LedgerPosting, error) {
	since := now.In(loc).AddDate(0, 0, -failedRetryDays-1).Format(tradingDayLayout)
	failed, err := lb.postingRepo.ListFailedSince(ctx, shopID, since, maxFailedRetries)
	if err != nil {
		return nil, data.ErrorConvertToAPI(err)
	}
	var results []*commercev1.LedgerPosting
	for _, posting := range failed {
		if ctx.Err() != nil {
			return results, ctx.Err()
		}
		if posting.TradingDay == day {
			continue // posted below
		}
		failedDay, to, boundsErr := tradingDayBounds(posting.TradingDay, loc, now)
		if boundsErr != nil {
			continue
		}
		shop, shopErr := lb.shopRepo.GetByID(ctx, posting.ShopID)
		if shopErr != nil {
			util.Log(ctx).WithError(shopErr).WithField(metadataShopID, posting.ShopID).
				Warn("could not load the shop of a failed ledger posting")
			continue
		}
		results = append(results, lb.postShopDay(ctx, shop, failedDay, to).ToAPI())
	}
	return results, nil
}

func (lb *ledgerBusiness) location() (*time.Location, error) {
	if lb.policy.Timezone == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(lb.policy.Timezone)
	if err != nil {
		return nil, fmt.Errorf("ledger timezone %q: %w", lb.policy.Timezone, err)
	}
	return loc, nil
}

// tradingDayBounds returns the day label and the end of the day. Without a
// date the previous calendar day is used, which is what a nightly run wants.
// A day that has not ended yet is refused: posting it early would close it
// before its takings are in.
func tradingDayBounds(date string, loc *time.Location, now time.Time) (string, time.Time, error) {
	y, m, d := now.In(loc).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, loc)
	start := today.AddDate(0, 0, -1)
	if date != "" {
		parsed, err := time.ParseInLocation(tradingDayLayout, date, loc)
		if err != nil {
			return "", time.Time{}, fmt.Errorf("date must be YYYY-MM-DD: %w", err)
		}
		start = parsed
	}
	if !start.Before(today) {
		return "", time.Time{}, errors.New("a trading day can only be posted once it has ended")
	}
	return start.Format(tradingDayLayout), start.AddDate(0, 0, 1), nil
}

// dayTransactionID is the ledger transaction id of a shop's trading day.
func dayTransactionID(shopID, day string) string {
	return fmt.Sprintf("commerce-eod-%s-%s", shopID, day)
}

// postShopDay is idempotent per (shop, day): an existing posting is returned
// as-is, a failed one is retried with exactly what it first claimed, and a
// day whose takings net to nothing is recorded as skipped.
func (lb *ledgerBusiness) postShopDay(
	ctx context.Context,
	shop *models.Shop,
	day string,
	to time.Time,
) *models.LedgerPosting {
	existing, err := lb.postingRepo.GetByShopAndDay(ctx, shop.GetID(), day)
	if err == nil && existing.Status != models.LedgerPostingFailed {
		return existing
	}
	if err != nil && !frame.ErrorIsNotFound(err) {
		return lb.recordFailure(ctx, shop, day, nil, fmt.Errorf("load posting: %w", err))
	}
	if err != nil {
		existing = nil
	}

	txnID := dayTransactionID(shop.GetID(), day)
	items, err := lb.orderRepo.ClaimLedgerItems(ctx, shop.GetID(), to, txnID)
	if err != nil {
		return lb.recordFailure(ctx, shop, day, existing, fmt.Errorf("claim the day's takings: %w", err))
	}

	posting := existing
	if posting == nil {
		posting = &models.LedgerPosting{ShopID: shop.GetID(), TradingDay: day}
		// The scheduler runs as a service account; postings belong to the shop.
		posting.CopyPartitionInfo(&shop.BaseModel)
	}
	totals, err := sumDay(items)
	if err != nil {
		return lb.recordFailure(ctx, shop, day, existing, err)
	}
	posting.Currency, posting.SalesNanos, posting.RefundNanos = totals.currency, totals.sales, totals.refunds
	posting.SuspenseNanos, posting.ReceivableNanos = totals.suspense, totals.receivable
	posting.DepositsNanos = totals.deposits
	posting.OrderCount = int32(distinctOrders(items)) //nolint:gosec // bounded by a day's orders
	posting.Error = ""
	if posting.Currency == "" {
		posting.Currency = shop.Currency
	}

	// Nothing to move: no takings, or a sale refunded within the day the
	// same way it was paid.
	if posting.SuspenseNanos == 0 && posting.ReceivableNanos == 0 {
		posting.Status = models.LedgerPostingSkipped
		lb.save(ctx, posting, existing != nil)
		return posting
	}

	accounts, err := lb.gateway.EnsureShopBook(ctx, shop, lb.policy.BookType)
	if err != nil {
		return lb.recordFailure(ctx, shop, day, existing, fmt.Errorf("ensure shop book: %w", err))
	}
	if posting.SuspenseNanos != 0 {
		accounts.SuspenseAccountID, err = lb.gateway.EnsureSuspenseAccount(ctx, shop, posting.Currency)
		if err != nil {
			return lb.recordFailure(ctx, shop, day, existing, fmt.Errorf("ensure payment suspense account: %w", err))
		}
	}

	posted, err := lb.gateway.PostTransaction(ctx, shop,
		buildDayTransaction(shop, day, txnID, to, accounts, posting))
	if err != nil {
		return lb.recordFailure(ctx, shop, day, existing, fmt.Errorf("post transaction: %w", err))
	}

	posting.TransactionID = posted
	posting.Status = models.LedgerPostingPosted
	lb.save(ctx, posting, existing != nil)

	// Orders paid in instalments show the transaction of their latest one.
	if stampErr := lb.orderRepo.SetLedgerTransaction(ctx, paymentOrderIDs(items.Payments), posted); stampErr != nil {
		util.Log(ctx).WithError(stampErr).WithField(metadataShopID, shop.GetID()).
			Warn("posted to ledger but could not stamp the paid orders")
	}

	lb.notifier.LedgerDayPosted(ctx, shop, posting)
	return posting
}

// distinctOrders counts orders touched by the day, so a sale refunded the
// same day, or several instalments on one order, count once.
func distinctOrders(items *repository.LedgerItems) int {
	seen := map[string]struct{}{}
	for _, p := range items.Payments {
		seen[p.OrderID] = struct{}{}
	}
	for _, o := range items.Orders {
		seen[o.GetID()] = struct{}{}
	}
	for _, r := range items.Refunds {
		seen[r.OrderID] = struct{}{}
	}
	for _, o := range items.Recognitions {
		seen[o.GetID()] = struct{}{}
	}
	return len(seen)
}

func paymentOrderIDs(payments []*models.OrderPayment) []string {
	ids := make([]string, 0, len(payments))
	for _, p := range payments {
		ids = append(ids, p.OrderID)
	}
	return ids
}

// dayTotals is what one trading day moves, in nanos of currency.
type dayTotals struct {
	currency string
	// sales and refunds are the day's sales and reversed sales.
	sales, refunds int64
	// suspense is the net debit to the payment core's suspense account:
	// checkout money matched to sales, less sale refunds paid out through
	// the payment service. receivable is the net debit to the shop's
	// receivable: money the shop took itself, less refunds it paid back
	// itself. suspense + receivable == sales - refunds.
	suspense, receivable int64
	// deposits is the day's movement in layaway deposits held: paid towards
	// plans, less what became sales or went back to buyers.
	deposits int64
}

// sumDay totals the sales (the sale part of each payment, plus orders paid
// in full before payments were recorded one by one) and the refunds of
// sales, in nanos, split by where the money is: checkout money sits in the
// payment core's suspense account, money the shop took or paid back itself
// in the shop's receivable. Mixed currencies are rejected, which would make
// a single balanced transaction meaningless. Excess payments, and their
// refunds, are owed to the buyer and never booked.
//
// Layaway orders (decision D3: only they defer) are not sales until the
// plan completes. A checkout instalment posts nothing here (the payment
// core's deposit already credits suspense); cash the shop recorded is moved
// into suspense (DR receivable / CR suspense). The day the plan completes
// the whole order is matched (DR suspense / CR sales); a plan that ends
// early has only its fee matched, and the deposits paid back post nothing
// when the payment service paid them out (the core's payout relieves
// suspense) or DR suspense / CR receivable when staff paid them back.
func sumDay(items *repository.LedgerItems) (dayTotals, error) {
	var t dayTotals
	for _, o := range items.Orders {
		if err := t.sameCurrency(o.TotalCurrency, "order "+o.OrderNumber); err != nil {
			return dayTotals{}, err
		}
		// Before payments were recorded one by one, an order was only ever
		// paid through checkout.
		t.addSale(o.TotalNanosValue(), o.PaymentSessionRef != "")
	}
	for _, p := range items.Payments {
		if p.SaleNanos() == 0 {
			continue
		}
		if err := t.sameCurrency(p.Currency, "payment "+p.Reference); err != nil {
			return dayTotals{}, err
		}
		if p.HeldDeposit {
			t.addDeposit(p.SaleNanos(), p.Source == int32(commercev1.OrderPaymentSource_ORDER_PAYMENT_SOURCE_CHECKOUT))
			continue
		}
		t.addSale(p.SaleNanos(), p.Source == int32(commercev1.OrderPaymentSource_ORDER_PAYMENT_SOURCE_CHECKOUT))
	}
	for _, r := range items.Refunds {
		if err := t.sameCurrency(r.Currency, "refund "+r.Reference); err != nil {
			return dayTotals{}, err
		}
		if r.HeldDeposit {
			t.returnDeposit(r.AmountNanos, r.ResolvedBy == "")
			continue
		}
		// A refund staff paid back themselves left the shop's own money; one
		// the payment service paid out left the money checkout holds.
		t.addRefund(r.AmountNanos, r.ResolvedBy == "")
	}
	for _, o := range items.Recognitions {
		if err := t.sameCurrency(o.TotalCurrency, "layaway order "+o.OrderNumber); err != nil {
			return dayTotals{}, err
		}
		t.sales += o.LayawayRecogniseNanos
		t.suspense += o.LayawayRecogniseNanos
		t.deposits -= o.LayawayRecogniseNanos
	}
	return t, nil
}

// addDeposit holds a layaway instalment: cash the shop took moves from its
// receivable into suspense, beside the checkout money the core put there.
func (t *dayTotals) addDeposit(nanos int64, checkout bool) {
	t.deposits += nanos
	if !checkout {
		t.receivable += nanos
		t.suspense -= nanos
	}
}

// returnDeposit pays a layaway deposit back. Paid out through the payment
// service, the core's payout posting relieves suspense; paid back by staff
// in cash, commerce relieves suspense against the shop's receivable.
func (t *dayTotals) returnDeposit(nanos int64, throughPayments bool) {
	t.deposits -= nanos
	if !throughPayments {
		t.suspense += nanos
		t.receivable -= nanos
	}
}

func (t *dayTotals) sameCurrency(c, what string) error {
	if t.currency == "" {
		t.currency = c
		return nil
	}
	if c != t.currency {
		return fmt.Errorf("%s is in %s but the day is in %s", what, c, t.currency)
	}
	return nil
}

func (t *dayTotals) addSale(nanos int64, checkout bool) {
	t.sales += nanos
	if checkout {
		t.suspense += nanos
	} else {
		t.receivable += nanos
	}
}

func (t *dayTotals) addRefund(nanos int64, throughPayments bool) {
	t.refunds += nanos
	if throughPayments {
		t.suspense -= nanos
	} else {
		t.receivable -= nanos
	}
}

// buildDayTransaction matches the day's money to its sales. Checkout money
// relieves the payment core's suspense account (DR suspense), where the core
// booked it on receipt (DR operator / CR suspense), so the cash is counted
// once; money the shop took itself is debited to its receivable; the day's
// net sales are credited to sales. Refunds post the mirror image: DR sales,
// CR suspense for refunds paid out through the payment service (whose payout
// the core books DR suspense / CR operator), CR receivable for refunds the
// shop paid back itself. Each account carries one entry, its net for the day.
func buildDayTransaction(
	shop *models.Shop,
	day, transactionID string,
	transactedAt time.Time,
	accounts *ShopAccounts,
	posting *models.LedgerPosting,
) *ledgerv1.CreateTransactionRequest {
	at := transactedAt.Add(-time.Second).UTC().Format(time.RFC3339)

	meta, _ := structpb.NewStruct(map[string]any{
		"description":      fmt.Sprintf("%s daily takings %s", shop.Name, day),
		metadataShopID:     shop.GetID(),
		metadataTradingDay: day,
		"orders":           int(posting.OrderCount),
		metadataSource:     sourceCommerce,
		"sales":            posting.SalesNanos,
		"refunds":          posting.RefundNanos,
		"suspense":         posting.SuspenseNanos,
		"receivable":       posting.ReceivableNanos,
		"deposits":         posting.DepositsNanos,
	})

	var entries []*ledgerv1.TransactionEntry
	// debit > 0 debits the account, < 0 credits it.
	add := func(accountID string, debit int64) {
		if debit == 0 {
			return
		}
		amount := debit
		if amount < 0 {
			amount = -amount
		}
		entries = append(entries, ledgerv1.TransactionEntry_builder{
			AccountId: accountID,
			Amount: &commonv1.Money{
				CurrencyCode: posting.Currency,
				Units:        amount / nanosPerUnit,
				Nanos:        int32(amount % nanosPerUnit),
			},
			Credit: debit < 0,
		}.Build())
	}
	add(accounts.SuspenseAccountID, posting.SuspenseNanos)
	add(accounts.ReceivableAccountID, posting.ReceivableNanos)
	add(accounts.SalesAccountID, -(posting.SalesNanos - posting.RefundNanos))

	return ledgerv1.CreateTransactionRequest_builder{
		Id:           transactionID,
		Currency:     posting.Currency,
		TransactedAt: at,
		Data:         meta,
		Cleared:      true,
		Type:         ledgerv1.TransactionType_NORMAL,
		Entries:      entries,
	}.Build()
}

func (lb *ledgerBusiness) recordFailure(
	ctx context.Context,
	shop *models.Shop,
	day string,
	existing *models.LedgerPosting,
	cause error,
) *models.LedgerPosting {
	util.Log(ctx).WithError(cause).WithFields(map[string]any{
		metadataShopID: shop.GetID(), metadataTradingDay: day,
	}).Error("end-of-day ledger posting failed")

	posting := existing
	if posting == nil {
		posting = &models.LedgerPosting{ShopID: shop.GetID(), TradingDay: day, Currency: shop.Currency}
		// The scheduler runs as a service account; postings belong to the shop.
		posting.CopyPartitionInfo(&shop.BaseModel)
	}
	posting.Status = models.LedgerPostingFailed
	posting.Error = cause.Error()
	lb.save(ctx, posting, existing != nil)
	return posting
}

func (lb *ledgerBusiness) save(ctx context.Context, posting *models.LedgerPosting, update bool) {
	var err error
	if update {
		_, err = lb.postingRepo.Update(ctx, posting,
			"transaction_id", "currency", "sales_nanos", "refund_nanos", "suspense_nanos", "receivable_nanos",
			"deposits_nanos", "order_count", "status", "error")
	} else {
		err = lb.postingRepo.Create(ctx, posting)
	}
	if err != nil {
		util.Log(ctx).WithError(err).WithField(metadataShopID, posting.ShopID).Error("could not save ledger posting")
	}
}

// --- Connect-backed gateway ---

// ledgerClient is the subset of the generated ledger client used here.
type ledgerClient interface {
	GetBook(
		context.Context,
		*ledgerv1.GetBookRequest,
	) (*ledgerv1.GetBookResponse, error)
	CreateBook(
		context.Context,
		*ledgerv1.CreateBookRequest,
	) (*ledgerv1.CreateBookResponse, error)
	CreateLedger(
		context.Context,
		*ledgerv1.CreateLedgerRequest,
	) (*ledgerv1.CreateLedgerResponse, error)
	CreateAccount(
		context.Context,
		*ledgerv1.CreateAccountRequest,
	) (*ledgerv1.CreateAccountResponse, error)
	CreateTransaction(
		context.Context,
		*ledgerv1.CreateTransactionRequest,
	) (*ledgerv1.CreateTransactionResponse, error)
}

type connectLedgerGateway struct {
	cli ledgerClient
}

// NewConnectLedgerGateway wraps a generated ledger client; nil in, nil out.
func NewConnectLedgerGateway(cli ledgerClient) LedgerGateway {
	if cli == nil {
		return nil
	}
	return &connectLedgerGateway{cli: cli}
}

// Deterministic ids let every call be a no-op after the first.
func shopBookID(shopID string) string         { return "commerce-shop-" + shopID }
func shopLedgerID(shopID, kind string) string { return "commerce-" + kind + "-" + shopID }
func shopAccountID(shopID, kind string) string {
	return "commerce-" + kind + "-acct-" + shopID
}

func (g *connectLedgerGateway) EnsureShopBook(
	ctx context.Context,
	shop *models.Shop,
	bookType string,
) (*ShopAccounts, error) {
	ctx = tenancyOf(ctx, &shop.BaseModel)
	bookID := shopBookID(shop.GetID())
	if _, err := g.cli.GetBook(
		ctx,
		ledgerv1.GetBookRequest_builder{Id: bookID}.Build(),
	); err != nil {
		if !frame.ErrorIsNotFound(err) && connect.CodeOf(err) != connect.CodeNotFound {
			return nil, fmt.Errorf("get book: %w", err)
		}
		meta, _ := structpb.NewStruct(map[string]any{metadataShopID: shop.GetID(), metadataSource: sourceCommerce})
		_, err = g.cli.CreateBook(ctx, ledgerv1.CreateBookRequest_builder{
			Id:       bookID,
			Name:     shop.Name,
			Type:     bookType,
			Currency: shop.Currency,
			Data:     meta,
		}.Build())
		if err != nil && !isAlreadyExists(err) {
			return nil, fmt.Errorf("create book: %w", err)
		}
	}

	receivable, err := g.ensureAccount(ctx, shop, bookID, "receivable", ledgerv1.LedgerType_ASSET)
	if err != nil {
		return nil, err
	}
	sales, err := g.ensureAccount(ctx, shop, bookID, "sales", ledgerv1.LedgerType_INCOME)
	if err != nil {
		return nil, err
	}
	return &ShopAccounts{BookID: bookID, ReceivableAccountID: receivable, SalesAccountID: sales}, nil
}

func (g *connectLedgerGateway) ensureAccount(
	ctx context.Context,
	shop *models.Shop,
	bookID, kind string,
	ledgerType ledgerv1.LedgerType,
) (string, error) {
	ledgerID := shopLedgerID(shop.GetID(), kind)
	meta, _ := structpb.NewStruct(map[string]any{
		"name": shop.Name + " " + kind, metadataShopID: shop.GetID(), "book_id": bookID, metadataSource: sourceCommerce,
	})
	if _, err := g.cli.CreateLedger(ctx, ledgerv1.CreateLedgerRequest_builder{
		Id: ledgerID, Type: ledgerType, Data: meta,
	}.Build()); err != nil && !isAlreadyExists(err) {
		return "", fmt.Errorf("create %s ledger: %w", kind, err)
	}

	accountID := shopAccountID(shop.GetID(), kind)
	if _, err := g.cli.CreateAccount(ctx, ledgerv1.CreateAccountRequest_builder{
		Id: accountID, LedgerId: ledgerID, Currency: shop.Currency, Data: meta,
	}.Build()); err != nil && !isAlreadyExists(err) {
		return "", fmt.Errorf("create %s account: %w", kind, err)
	}
	return accountID, nil
}

// EnsureSuspenseAccount opens the payment core's suspense account in the
// shop's partition. The ledger reserves the id for that partition and
// creates its system ledger on first use, so commerce needs account_manage
// only. The core normally opened it already when it booked the money.
func (g *connectLedgerGateway) EnsureSuspenseAccount(
	ctx context.Context,
	shop *models.Shop,
	currency string,
) (string, error) {
	accountID, err := paymentchart.SuspenseAccountID(shop.PartitionID, currency)
	if err != nil {
		return "", err
	}
	ledgerID, err := paymentchart.LiabilitiesLedgerID(shop.PartitionID)
	if err != nil {
		return "", err
	}
	if _, err = g.cli.CreateAccount(tenancyOf(ctx, &shop.BaseModel), ledgerv1.CreateAccountRequest_builder{
		Id: accountID, LedgerId: ledgerID, Currency: strings.ToUpper(currency),
	}.Build()); err != nil && !isAlreadyExists(err) {
		return "", fmt.Errorf("create suspense account: %w", err)
	}
	return accountID, nil
}

func (g *connectLedgerGateway) PostTransaction(
	ctx context.Context,
	shop *models.Shop,
	req *ledgerv1.CreateTransactionRequest,
) (string, error) {
	resp, err := g.cli.CreateTransaction(tenancyOf(ctx, &shop.BaseModel), req)
	if err != nil {
		if isAlreadyExists(err) {
			// A retry after a lost response. The id is the shop's day and
			// the day's items were fixed when first claimed, so the earlier
			// post carried exactly this content and stands.
			return req.GetId(), nil
		}
		return "", err
	}
	return resp.GetData().GetId(), nil
}

func isAlreadyExists(err error) bool {
	return connect.CodeOf(err) == connect.CodeAlreadyExists || data.ErrorIsDuplicateKey(err)
}
