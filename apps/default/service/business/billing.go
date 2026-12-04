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
	"strconv"
	"strings"
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3/data"
	"github.com/pitabwire/frame/v3/security"
	"github.com/pitabwire/util"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// BillingGateway is the slice of the billing service commerce's money
// documents come from. Billing numbers, renders and keeps the invoice of
// every order, a receipt per payment and a credit note per refund or
// cancellation, in the seller's partition. Every call is keyed, so a retry
// returns the document the first call made.
type BillingGateway interface {
	CreateInvoice(ctx context.Context, req *billingv1.CreateInvoiceRequest) (*billingv1.Invoice, error)
	RecordPayment(ctx context.Context, req *billingv1.RecordPaymentRequest) (*billingv1.Receipt, error)
	IssueCreditNote(ctx context.Context, req *billingv1.IssueCreditNoteRequest) (*billingv1.CreditNote, error)
	// GetInvoice reads an invoice, with its layaway plan when it has one.
	GetInvoice(ctx context.Context, id string) (*billingv1.Invoice, error)
	// QuoteLayaway builds the schedule a layaway sale of total would get,
	// without creating anything.
	QuoteLayaway(ctx context.Context, req *billingv1.QuoteLayawayRequest) (*billingv1.QuoteLayawayResponse, error)
	// CancelLayaway ends a running plan: billing credits the unpaid part and
	// flags what was paid, less any fee, for refund.
	CancelLayaway(ctx context.Context, req *billingv1.CancelLayawayRequest) (*billingv1.Invoice, error)
	// GetLayawayPolicy reads the calling partition's layaway policy.
	GetLayawayPolicy(ctx context.Context) (*billingv1.LayawayPolicy, error)
}

// OrderBilling keeps an order's billing documents in step with the order.
// It never fails the order flow that calls it: what billing cannot take now
// stays flagged on the order and the reconcile sweep sends it later.
type OrderBilling interface {
	// Sync sends billing whatever of the order it does not have yet.
	Sync(ctx context.Context, orderID string) BillingResult
	// SyncDue syncs the orders whose next attempt is due and reports how
	// many it looked at.
	SyncDue(ctx context.Context, shopID string, now time.Time, limit int) int

	LayawayBilling
}

// BillingResult is what the buyer may be shown after a sync.
type BillingResult struct {
	// InvoiceURL is the invoice's hosted page.
	InvoiceURL string
	// ReceiptURLs are the hosted pages of receipts issued in this sync, by
	// payment reference.
	ReceiptURLs map[string]string
}

const (
	// BillingSourceType names commerce orders to billing.
	BillingSourceType = "commerce.order"
	// billingItemType names a line's item_ref to billing.
	billingItemType = "sku"
	// billingCancelPrefix keys the credit note cancelling what an order
	// never collected.
	billingCancelPrefix = "commerce-cancel:"
	// maxPaymentTermsDays is billing's limit on payment terms.
	maxPaymentTermsDays = 365

	billingRetryBase = time.Minute
	billingRetryMax  = 6 * time.Hour
	// billingSlowRetry spaces retries of a failed-precondition refusal, up
	// to billingSlowRetryAttempts attempts on the order.
	billingSlowRetry         = 24 * time.Hour
	billingSlowRetryAttempts = 30
	// billingRetryDoublings bounds the backoff loop; the cap is reached
	// long before.
	billingRetryDoublings = 16

	// Billing field limits (billing.v1 validation).
	billingDescriptionMaxLen = 500
	billingRefMaxLen         = 100
)

// NewOrderBilling returns nil when billing is not configured.
func NewOrderBilling(orderRepo repository.OrderRepository, gateway BillingGateway) OrderBilling {
	if gateway == nil {
		return nil
	}
	return &orderBilling{orderRepo: orderRepo, gateway: gateway, now: time.Now}
}

type orderBilling struct {
	orderRepo repository.OrderRepository
	gateway   BillingGateway
	now       func() time.Time
}

func (b *orderBilling) Sync(ctx context.Context, orderID string) BillingResult {
	order, err := b.orderRepo.GetWithLines(ctx, orderID)
	if err != nil {
		util.Log(ctx).WithError(err).WithField("order_id", orderID).Warn("billing: could not load the order")
		return BillingResult{}
	}
	return b.sync(ctx, order)
}

func (b *orderBilling) SyncDue(ctx context.Context, shopID string, now time.Time, limit int) int {
	due, err := b.orderRepo.ListBillingDue(ctx, shopID, now, limit)
	if err != nil {
		util.Log(ctx).WithError(err).Warn("billing: could not list orders due a sync")
		return 0
	}
	for i, order := range due {
		if ctx.Err() != nil {
			return i
		}
		b.Sync(ctx, order.GetID())
	}
	return len(due)
}

// billingRun collects what one sync could not do.
type billingRun struct {
	retry bool
	// slow is set by a refusal billing may lift once the seller's set-up
	// changes (failed precondition, e.g. an issuer not set up yet).
	slow bool
	errs []string
}

func (r *billingRun) fail(ctx context.Context, order *models.Order, what string, err error) {
	retry := billingRetryable(err)
	r.retry = r.retry || retry
	r.slow = r.slow || (!retry && connect.CodeOf(err) == connect.CodeFailedPrecondition)
	r.errs = append(r.errs, what+": "+err.Error())
	log := util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).WithField("billing_step", what)
	if retry {
		log.Warn("billing: could not update the order's documents; retried by the reconcile sweep")
		return
	}
	log.Error("billing refused the order's documents; staff must look at it")
}

// billingRetryable says whether a billing failure may pass by itself.
// Refusals about the request itself (invalid, not found, wrong state) will
// not; they are recorded on the order and retried when the order changes
// again. A failed precondition is also retried once a day, a bounded number
// of times, since the seller may yet fix it (billingSlowRetry).
func billingRetryable(err error) bool {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		return !errors.Is(err, errBillingRefused)
	}
	switch connectErr.Code() { //nolint:exhaustive // everything else may pass
	case connect.CodeInvalidArgument, connect.CodeFailedPrecondition, connect.CodeNotFound,
		connect.CodeAlreadyExists, connect.CodeOutOfRange, connect.CodeUnimplemented:
		return false
	default:
		return true
	}
}

// errBillingRefused marks a document commerce itself will not ask for.
var errBillingRefused = errors.New("not sent to billing")

func (b *orderBilling) sync(ctx context.Context, order *models.Order) BillingResult {
	result := BillingResult{InvoiceURL: order.BillingInvoiceURL, ReceiptURLs: map[string]string{}}
	if !order.BillingSync {
		return result
	}
	readVersion := order.Version
	run := &billingRun{}
	// Billing writes in the seller's partition, whoever triggered the sync.
	billingCtx := tenancyOf(ctx, &order.BaseModel)

	if b.syncInvoice(ctx, billingCtx, order, run) {
		result.InvoiceURL = order.BillingInvoiceURL
		b.syncReceipts(ctx, billingCtx, order, run, result.ReceiptURLs)
		b.syncRefunds(ctx, billingCtx, order, run)
		b.syncCancellation(ctx, billingCtx, order, run)
	}

	outcome := repository.BillingSyncOutcome{Retry: run.retry, Error: strings.Join(run.errs, "; ")}
	switch {
	case run.retry:
		outcome.NextAttemptAt = b.now().Add(billingBackoff(order.BillingAttempts))
	case run.slow && order.BillingAttempts < billingSlowRetryAttempts:
		// An issuer set up later is picked up without anyone touching the
		// order.
		outcome.Retry = true
		outcome.NextAttemptAt = b.now().Add(billingSlowRetry)
	}
	if err := b.orderRepo.FinishBillingSync(ctx, order.GetID(), readVersion, outcome); err != nil {
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).Warn("billing: could not record the sync")
	}
	return result
}

// tenancyOf makes peers see the record's tenant and partition.
func tenancyOf(ctx context.Context, owner *data.BaseModel) context.Context {
	return util.SetTenancy(ctx, &security.AuthenticationClaims{
		TenantID:    owner.TenantID,
		PartitionID: owner.PartitionID,
		AccessID:    owner.AccessID,
	})
}

func billingBackoff(attempts int32) time.Duration {
	delay := billingRetryBase
	for range min(attempts, billingRetryDoublings) {
		delay *= 2
		if delay >= billingRetryMax {
			return billingRetryMax
		}
	}
	return delay
}

// syncInvoice makes sure billing holds the order's invoice and reports
// whether it does.
func (b *orderBilling) syncInvoice(ctx, billingCtx context.Context, order *models.Order, run *billingRun) bool {
	if order.BillingInvoiceID != "" {
		return true
	}
	invoice, err := b.gateway.CreateInvoice(billingCtx, invoiceRequest(order))
	if err != nil {
		run.fail(ctx, order, "create invoice", err)
		return false
	}
	if err = b.orderRepo.SetBillingInvoice(ctx, order.GetID(), invoice.GetId(), invoice.GetHostedUrl()); err != nil {
		run.fail(ctx, order, "record invoice", err)
		return false
	}
	order.BillingInvoiceID = invoice.GetId()
	if invoice.GetHostedUrl() != "" {
		order.BillingInvoiceURL = invoice.GetHostedUrl()
	}
	return true
}

// syncReceipts receipts every payment towards the order, in the order they
// were paid. Money the order did not owe at all (a payment landing on a
// cancelled order) is refunded in full and not receipted.
func (b *orderBilling) syncReceipts(
	ctx, billingCtx context.Context,
	order *models.Order,
	run *billingRun,
	urls map[string]string,
) {
	for _, payment := range order.Payments {
		if payment.BillingReceiptID != "" || payment.SaleNanos() <= 0 {
			continue
		}
		receipt, err := b.gateway.RecordPayment(billingCtx, receiptRequest(order, payment))
		if err != nil {
			run.fail(ctx, order, "receipt payment "+payment.GetID(), err)
			if billingRetryable(err) {
				// Later instalments wait, so receipts stay in payment order.
				return
			}
			continue
		}
		err = b.orderRepo.SetPaymentReceipt(ctx, payment.GetID(), receipt.GetId(), receipt.GetPromptId())
		if err != nil {
			run.fail(ctx, order, "record receipt", err)
			return
		}
		payment.BillingReceiptID = receipt.GetId()
		payment.BillingPromptID = receipt.GetPromptId()
		b.checkReceiptedAmount(ctx, order, payment, receipt)
		if receipt.GetHostedUrl() != "" {
			urls[payment.Reference] = receipt.GetHostedUrl()
		}
	}
}

// syncRefunds issues a credit note for every confirmed refund of a sale.
// Refunds of money the order did not owe have no invoice line to credit.
func (b *orderBilling) syncRefunds(ctx, billingCtx context.Context, order *models.Order, run *billingRun) {
	for _, refund := range order.Refunds {
		// A layaway plan's deposits paid back are credited like a sale refund.
		credited := refund.ReversesSale || refund.HeldDeposit
		if refund.Status != models.RefundConfirmed || !credited || refund.BillingCreditNoteID != "" {
			continue
		}
		paid, pending := refundedReceipt(order)
		if paid == nil {
			err := fmt.Errorf("%w: the order has no receipt to credit", errBillingRefused)
			// Receipts run first: only a receipt that failed for a reason
			// that may pass is worth waiting for; a refused one never comes.
			if pending && run.retry {
				err = errors.New("waiting for the payment's receipt")
			}
			run.fail(ctx, order, "credit refund "+refund.GetID(), err)
			continue
		}
		note, err := b.gateway.IssueCreditNote(billingCtx, billingv1.IssueCreditNoteRequest_builder{
			InvoiceId:   order.BillingInvoiceID,
			Reason:      billingv1.CreditNoteReason_CREDIT_NOTE_REASON_REFUND,
			Amount:      models.MoneyFromNanos(refund.Currency, refund.AmountNanos),
			Description: truncateRunes("Refund for order "+order.OrderNumber, billingDescriptionMaxLen),
			ReceiptId:   paid.BillingReceiptID,
			PromptId:    paid.BillingPromptID,
			Reference:   truncateRunes(refund.Reference, billingRefMaxLen),
		}.Build())
		if err != nil {
			run.fail(ctx, order, "credit refund "+refund.GetID(), err)
			continue
		}
		if err = b.orderRepo.SetRefundCreditNote(ctx, refund.GetID(), note.GetId()); err != nil {
			run.fail(ctx, order, "record credit note", err)
			continue
		}
		refund.BillingCreditNoteID = note.GetId()
	}
}

// refundedReceipt is the receipt a sale refund credits: the latest receipted
// payment towards the order. pending reports that a payment is still
// waiting for its receipt.
func refundedReceipt(order *models.Order) (*models.OrderPayment, bool) {
	var paid *models.OrderPayment
	pending := false
	for _, payment := range order.Payments {
		if payment.SaleNanos() <= 0 {
			continue
		}
		if payment.BillingReceiptID == "" {
			pending = true
			continue
		}
		paid = payment
	}
	return paid, pending
}

// syncCancellation credits, on a cancelled order, what was never collected:
// the invoice then charges only what was paid, which its refund credit
// notes return.
//
// A layaway order never gets one: billing credits the unpaid part of a plan
// itself when it is cancelled, forfeited or lapses.
func (b *orderBilling) syncCancellation(ctx, billingCtx context.Context, order *models.Order, run *billingRun) {
	if order.Layaway || order.Status != int32(commercev1.OrderStatus_ORDER_STATUS_CANCELLED) ||
		order.BillingCancelNoteID != "" {
		return
	}
	var salePaid int64
	for _, payment := range order.Payments {
		salePaid += payment.SaleNanos()
	}
	unpaid := order.TotalNanosValue() - salePaid
	if unpaid <= 0 {
		return
	}
	reason := strings.TrimSpace(order.CancelReason)
	if reason == "" {
		reason = "cancelled"
	}
	note, err := b.gateway.IssueCreditNote(billingCtx, billingv1.IssueCreditNoteRequest_builder{
		InvoiceId: order.BillingInvoiceID,
		Reason:    billingv1.CreditNoteReason_CREDIT_NOTE_REASON_CANCELLATION,
		Amount:    models.MoneyFromNanos(order.TotalCurrency, unpaid),
		Description: truncateRunes(
			fmt.Sprintf("Order %s cancelled: %s", order.OrderNumber, reason), billingDescriptionMaxLen),
		Reference: billingCancelPrefix + order.GetID(),
	}.Build())
	if err != nil {
		run.fail(ctx, order, "credit cancellation", err)
		return
	}
	if err = b.orderRepo.SetBillingCancelNote(ctx, order.GetID(), note.GetId()); err != nil {
		run.fail(ctx, order, "record cancellation credit note", err)
		return
	}
	order.BillingCancelNoteID = note.GetId()
}

// BillingSourceRef is the order's reference at billing: the order_ref its
// checkout sessions carry, which is how billing matches a session to the
// invoice before it receipts the payment.
func BillingSourceRef(orderID string) string { return orderRefPrefix + orderID }

// invoiceRequest is the order as billing invoices it. Lines carry the price
// the buyer was quoted (discounts already applied), and no tax until shops
// have tax settings.
func invoiceRequest(order *models.Order) *billingv1.CreateInvoiceRequest {
	lines := make([]*billingv1.CreateInvoiceLine, 0, len(order.Lines))
	for _, line := range order.Lines {
		description := strings.TrimSpace(line.NameSnapshot)
		if description == "" {
			description = strings.TrimSpace(line.SKUSnapshot)
		}
		if description == "" {
			description = "Item"
		}
		lines = append(lines, billingv1.CreateInvoiceLine_builder{
			Description: truncateRunes(description, billingDescriptionMaxLen),
			Quantity:    strconv.FormatInt(line.Quantity, 10),
			UnitPrice:   models.MoneyToProto(line.UnitPriceCurrency, line.UnitPriceUnits, line.UnitPriceNanos),
			ItemType:    billingItemType,
			ItemRef:     truncateRunes(line.SKUSnapshot, billingRefMaxLen),
		}.Build())
	}

	terms, partPayments := int32(0), false
	if policy := order.PaymentPolicy; policy != nil && policy.AllowInstalments {
		partPayments = true
		terms = min(max(policy.BalanceDueDays, 0), maxPaymentTermsDays)
	}
	meta, _ := structpb.NewStruct(map[string]any{
		metadataShopID:      order.ShopID,
		metadataOrderNumber: order.OrderNumber,
		metadataSource:      sourceCommerce,
	})
	return billingv1.CreateInvoiceRequest_builder{
		SourceType:       BillingSourceType,
		SourceRef:        BillingSourceRef(order.GetID()),
		ProfileId:        order.ProfileID,
		ContactId:        order.ContactID,
		Currency:         order.TotalCurrency,
		Lines:            lines,
		PaymentTermsDays: terms,
		AllowPartPayment: partPayments,
		Issue:            true,
		// Commerce's own order messages carry the invoice link.
		Deliver: false,
		Data:    meta,
	}.Build()
}

// receiptRequest asks billing to receipt one payment: a checkout payment is
// verified by its session, a payment the shop recorded is taken on its
// reference.
func receiptRequest(order *models.Order, payment *models.OrderPayment) *billingv1.RecordPaymentRequest {
	if payment.Source == int32(commercev1.OrderPaymentSource_ORDER_PAYMENT_SOURCE_CHECKOUT) {
		return billingv1.RecordPaymentRequest_builder{
			Id:                 order.BillingInvoiceID,
			Kind:               billingv1.ReceiptKind_RECEIPT_KIND_PAYMENT,
			CheckoutSessionRef: payment.Reference,
		}.Build()
	}
	return billingv1.RecordPaymentRequest_builder{
		Id:     order.BillingInvoiceID,
		Kind:   billingv1.ReceiptKind_RECEIPT_KIND_RECORDED,
		Amount: models.MoneyFromNanos(payment.Currency, payment.AmountNanos),
		Reference: truncateRunes(
			strings.TrimPrefix(payment.Reference, models.RecordedReferencePrefix),
			billingRefMaxLen,
		),
		PaidAt: timestamppb.New(payment.PaidAt),
	}.Build()
}

// --- Connect-backed gateway ---

// billingClient is the subset of the generated billing client used here.
type billingClient interface {
	CreateInvoice(
		context.Context,
		*billingv1.CreateInvoiceRequest,
	) (*billingv1.CreateInvoiceResponse, error)
	RecordPayment(
		context.Context,
		*billingv1.RecordPaymentRequest,
	) (*billingv1.RecordPaymentResponse, error)
	IssueCreditNote(
		context.Context,
		*billingv1.IssueCreditNoteRequest,
	) (*billingv1.IssueCreditNoteResponse, error)
	GetInvoice(context.Context, *billingv1.GetInvoiceRequest) (*billingv1.GetInvoiceResponse, error)
	QuoteLayaway(context.Context, *billingv1.QuoteLayawayRequest) (*billingv1.QuoteLayawayResponse, error)
	CancelLayaway(context.Context, *billingv1.CancelLayawayRequest) (*billingv1.CancelLayawayResponse, error)
	GetLayawayPolicy(
		context.Context,
		*billingv1.GetLayawayPolicyRequest,
	) (*billingv1.GetLayawayPolicyResponse, error)
}

type connectBillingGateway struct {
	cli billingClient
}

// NewConnectBillingGateway wraps a generated billing client; nil in, nil out.
func NewConnectBillingGateway(cli billingClient) BillingGateway {
	if cli == nil {
		return nil
	}
	return &connectBillingGateway{cli: cli}
}

func (g *connectBillingGateway) CreateInvoice(
	ctx context.Context,
	req *billingv1.CreateInvoiceRequest,
) (*billingv1.Invoice, error) {
	resp, err := g.cli.CreateInvoice(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetData().GetId() == "" {
		return nil, errors.New("billing returned no invoice")
	}
	return resp.GetData(), nil
}

func (g *connectBillingGateway) RecordPayment(
	ctx context.Context,
	req *billingv1.RecordPaymentRequest,
) (*billingv1.Receipt, error) {
	resp, err := g.cli.RecordPayment(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetReceipt().GetId() == "" {
		// Billing writes no receipt for a zero amount; commerce never sends one.
		return nil, fmt.Errorf("%w: billing issued no receipt", errBillingRefused)
	}
	return resp.GetReceipt(), nil
}

func (g *connectBillingGateway) IssueCreditNote(
	ctx context.Context,
	req *billingv1.IssueCreditNoteRequest,
) (*billingv1.CreditNote, error) {
	resp, err := g.cli.IssueCreditNote(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetData().GetId() == "" {
		return nil, errors.New("billing returned no credit note")
	}
	return resp.GetData(), nil
}

func (g *connectBillingGateway) GetInvoice(ctx context.Context, id string) (*billingv1.Invoice, error) {
	resp, err := g.cli.GetInvoice(ctx, billingv1.GetInvoiceRequest_builder{Id: id}.Build())
	if err != nil {
		return nil, err
	}
	if resp.GetData().GetId() == "" {
		return nil, errors.New("billing returned no invoice")
	}
	return resp.GetData(), nil
}

func (g *connectBillingGateway) QuoteLayaway(
	ctx context.Context,
	req *billingv1.QuoteLayawayRequest,
) (*billingv1.QuoteLayawayResponse, error) {
	return g.cli.QuoteLayaway(ctx, req)
}

func (g *connectBillingGateway) CancelLayaway(
	ctx context.Context,
	req *billingv1.CancelLayawayRequest,
) (*billingv1.Invoice, error) {
	resp, err := g.cli.CancelLayaway(ctx, req)
	if err != nil {
		return nil, err
	}
	if resp.GetData().GetId() == "" {
		return nil, errors.New("billing returned no invoice")
	}
	return resp.GetData(), nil
}

func (g *connectBillingGateway) GetLayawayPolicy(ctx context.Context) (*billingv1.LayawayPolicy, error) {
	resp, err := g.cli.GetLayawayPolicy(ctx, &billingv1.GetLayawayPolicyRequest{})
	if err != nil {
		return nil, err
	}
	return resp.GetData(), nil
}

// checkReceiptedAmount puts the order under staff review when billing
// receipted a layaway checkout payment at another amount than commerce
// applied. A variable session's amount is the buyer's latest attempt, while
// billing reads what the payment actually took; when a late prompt from an
// earlier attempt is the one that paid, the two differ and only staff can
// settle the plan.
func (b *orderBilling) checkReceiptedAmount(
	ctx context.Context,
	order *models.Order,
	payment *models.OrderPayment,
	receipt *billingv1.Receipt,
) {
	if !payment.HeldDeposit || receipt.GetAmount() == nil ||
		payment.Source != int32(commercev1.OrderPaymentSource_ORDER_PAYMENT_SOURCE_CHECKOUT) {
		return
	}
	receipted := moneyNanos(receipt.GetAmount())
	if receipted == payment.AmountNanos {
		return
	}
	util.Log(ctx).WithField("order_id", order.GetID()).WithField("payment_id", payment.GetID()).
		WithField("applied_nanos", payment.AmountNanos).WithField("receipted_nanos", receipted).
		Error("billing receipted a layaway payment at another amount than commerce applied")
	reason := "billing receipted a layaway payment at another amount than the order applied"
	if err := b.orderRepo.FlagPaymentReview(ctx, order.GetID(), reason); err != nil {
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).Warn("billing: could not flag the order")
	}
}
