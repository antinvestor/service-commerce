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
	"fmt"
	"strconv"
	"strings"
	"sync"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	ledgerv1 "buf.build/gen/go/antinvestor/ledger/protocolbuffers/go/v1"
	checkoutv1 "buf.build/gen/go/antinvestor/payment/protocolbuffers/go/checkout/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3/security"
	"github.com/pitabwire/util"
	"google.golang.org/protobuf/proto"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/models"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
	"github.com/antinvestor/service-commerce/pkg/paymentchart"
)

// The payment, ledger, and notification services are peers owned by other
// teams; tests substitute in-memory doubles that honour the same contracts.

// --- checkout ---

type fakeCheckout struct {
	mu       sync.Mutex
	sessions map[string]*checkoutv1.CheckoutSession
	created  int
	failNext error
	// getErr, when set, fails every GetSession the way an unreachable
	// checkout service would.
	getErr error
	// gets counts GetSession calls.
	gets int
	// requests keeps what each session was created with, by ref.
	requests map[string]*checkoutv1.CreateCheckoutSessionRequest
}

func newFakeCheckout() *fakeCheckout {
	return &fakeCheckout{
		sessions: map[string]*checkoutv1.CheckoutSession{},
		requests: map[string]*checkoutv1.CreateCheckoutSessionRequest{},
	}
}

func (f *fakeCheckout) CreateSession(
	_ context.Context,
	req *checkoutv1.CreateCheckoutSessionRequest,
) (*checkoutv1.CheckoutSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return nil, err
	}
	ref := "cs_" + util.RandomAlphaNumericString(10)
	session := checkoutv1.CheckoutSession_builder{
		Ref:       ref,
		Name:      req.GetName(),
		Amount:    req.GetAmount(),
		OrderRef:  req.GetOrderRef(),
		Metadata:  req.GetMetadata(),
		ReturnUrl: req.GetReturnUrl(),
		Payer:     req.GetPayer(),
		Status:    checkoutv1.SessionStatus_SESSION_STATUS_PENDING_UNSPECIFIED,
		PageUrl:   "https://pay.example/c/" + ref,
	}.Build()
	f.sessions[ref] = session
	f.requests[ref] = req
	f.created++
	return session, nil
}

func (f *fakeCheckout) GetSession(_ context.Context, ref string) (*checkoutv1.CheckoutSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	if f.getErr != nil {
		return nil, f.getErr
	}
	s, ok := f.sessions[ref]
	if !ok {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Sprintf("session %s not found", ref))
	}
	return s, nil
}

// complete marks a session paid the way the payment rail would.
func (f *fakeCheckout) complete(ref, paymentID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		s.SetStatus(checkoutv1.SessionStatus_SESSION_STATUS_COMPLETED)
		s.SetPaymentId(paymentID)
	}
}

func (f *fakeCheckout) expire(ref string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		s.SetStatus(checkoutv1.SessionStatus_SESSION_STATUS_EXPIRED)
	}
}

// attempt records a payment prompt going out on a session.
func (f *fakeCheckout) attempt(ref, promptID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		s.SetStatus(checkoutv1.SessionStatus_SESSION_STATUS_PROCESSING)
		s.SetPromptId(promptID)
	}
}

// fail marks the latest attempt on a session as declined.
func (f *fakeCheckout) fail(ref string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		s.SetStatus(checkoutv1.SessionStatus_SESSION_STATUS_FAILED)
	}
}

// setAmount rewrites what the session charged.
func (f *fakeCheckout) setAmount(ref string, amount *commonv1.Money) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.sessions[ref]; ok {
		s.SetAmount(amount)
	}
}

func (f *fakeCheckout) session(ref string) *checkoutv1.CheckoutSession {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessions[ref]
}

func (f *fakeCheckout) setGetErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getErr = err
}

func (f *fakeCheckout) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}

func (f *fakeCheckout) createdSessions() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.created
}

// --- ledger ---

type fakeLedger struct {
	mu           sync.Mutex
	books        map[string]*business.ShopAccounts
	transactions []*ledgerv1.CreateTransactionRequest
	// partitions records the tenancy each transaction was posted under.
	partitions []string
	// suspense holds the payment core's suspense accounts opened, by id.
	suspense map[string]string
	failNext error
}

func newFakeLedger() *fakeLedger {
	return &fakeLedger{books: map[string]*business.ShopAccounts{}, suspense: map[string]string{}}
}

// EnsureSuspenseAccount names the account as the payment core does and, as
// the ledger does, refuses an id reserved for another partition.
func (f *fakeLedger) EnsureSuspenseAccount(ctx context.Context, shop *models.Shop, currency string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, err := paymentchart.SuspenseAccountID(shop.PartitionID, currency)
	if err != nil {
		return "", err
	}
	if caller := partitionOf(ctx); caller != shop.PartitionID {
		return "", connect.NewError(connect.CodeInvalidArgument, "id "+id+" is reserved for another partition")
	}
	f.suspense[id] = shop.PartitionID
	return id, nil
}

func (f *fakeLedger) EnsureShopBook(
	_ context.Context,
	shop *models.Shop,
	_ string,
) (*business.ShopAccounts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if acc, ok := f.books[shop.GetID()]; ok {
		return acc, nil
	}
	acc := &business.ShopAccounts{
		BookID:              "book-" + shop.GetID(),
		ReceivableAccountID: "recv-" + shop.GetID(),
		SalesAccountID:      "sales-" + shop.GetID(),
	}
	f.books[shop.GetID()] = acc
	return acc, nil
}

func (f *fakeLedger) PostTransaction(
	ctx context.Context,
	_ *models.Shop,
	req *ledgerv1.CreateTransactionRequest,
) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failNext != nil {
		err := f.failNext
		f.failNext = nil
		return "", err
	}
	for _, existing := range f.transactions {
		if existing.GetId() == req.GetId() {
			return "", errors.New("already exists")
		}
	}
	// Enforce the ledger's zero-sum rule so an unbalanced posting fails here
	// the way it would in production.
	var sum int64
	for _, e := range req.GetEntries() {
		v := e.GetAmount().GetUnits()*1_000_000_000 + int64(e.GetAmount().GetNanos())
		if e.GetCredit() {
			sum -= v
		} else {
			sum += v
		}
	}
	if sum != 0 {
		return "", errors.New("non zero sum transaction")
	}
	f.transactions = append(f.transactions, req)
	f.partitions = append(f.partitions, partitionOf(ctx))
	return req.GetId(), nil
}

func (f *fakeLedger) posted() []*ledgerv1.CreateTransactionRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*ledgerv1.CreateTransactionRequest, len(f.transactions))
	copy(out, f.transactions)
	return out
}

// --- notifications ---

type recordingNotifier struct {
	mu     sync.Mutex
	events []string
	// links records the billing document each buyer message linked, by
	// kind:order.
	links map[string][]string
}

func (r *recordingNotifier) link(kind string, order *models.Order, url string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.links == nil {
		r.links = map[string][]string{}
	}
	r.links[kind+":"+order.GetID()] = append(r.links[kind+":"+order.GetID()], url)
}

func (r *recordingNotifier) linked(kind, orderID string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.links[kind+":"+orderID]...)
}

func (r *recordingNotifier) record(kind string, order *models.Order) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := ""
	if order != nil {
		id = order.GetID()
	}
	r.events = append(r.events, kind+":"+id)
}

func (r *recordingNotifier) OrderPlaced(_ context.Context, _ *models.Shop, o *models.Order) {
	r.record("placed", o)
	r.link("placed", o, o.BillingInvoiceURL)
}

func (r *recordingNotifier) OrderPaid(_ context.Context, _ *models.Shop, o *models.Order, p *models.OrderPayment) {
	r.record("paid", o)
	if p != nil {
		r.link("paid", o, p.ReceiptURL)
	}
}

func (r *recordingNotifier) OrderPaymentExpired(_ context.Context, _ *models.Shop, o *models.Order) {
	r.record("expired", o)
}

func (r *recordingNotifier) OrderCancelled(_ context.Context, _ *models.Shop, o *models.Order, _ string) {
	r.record("cancelled", o)
}

func (r *recordingNotifier) OrderShipped(_ context.Context, _ *models.Shop, o *models.Order, _ *models.Fulfilment) {
	r.record("shipped", o)
}

func (r *recordingNotifier) OrderDelivered(_ context.Context, _ *models.Shop, o *models.Order) {
	r.record("delivered", o)
}

func (r *recordingNotifier) LedgerDayPosted(_ context.Context, _ *models.Shop, _ *models.LedgerPosting) {
	r.record("ledger", nil)
}

func (r *recordingNotifier) InstalmentReceived(
	_ context.Context, _ *models.Shop, o *models.Order, p *models.OrderPayment,
) {
	r.record("instalment", o)
	r.link("instalment", o, p.ReceiptURL)
}

func (r *recordingNotifier) PaymentThresholdReached(_ context.Context, _ *models.Shop, o *models.Order, _ int32) {
	r.record("threshold", o)
}

func (r *recordingNotifier) BalanceOverdue(_ context.Context, _ *models.Shop, o *models.Order) {
	r.record("overdue", o)
}

func (r *recordingNotifier) count(kind string, orderID string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e == kind+":"+orderID {
			n++
		}
	}
	return n
}

// fakeWebhooks records webhook deliveries and fails while failing is set.
type fakeWebhooks struct {
	mu        sync.Mutex
	failing   bool
	delivered []business.WebhookDelivery
}

func (f *fakeWebhooks) Send(_ context.Context, delivery business.WebhookDelivery) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failing {
		return errors.New("receiver unavailable")
	}
	f.delivered = append(f.delivered, delivery)
	return nil
}

func (f *fakeWebhooks) setFailing(failing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = failing
}

func (f *fakeWebhooks) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	types := make([]string, 0, len(f.delivered))
	for _, d := range f.delivered {
		types = append(types, d.EventType)
	}
	return types
}

// checkoutOrder is CheckoutOrder for tests that only need the order.
func checkoutOrder(
	ctx context.Context,
	payments business.PaymentBusiness,
	req *commercev1.CheckoutOrderRequest,
) (*commercev1.Order, error) {
	result, err := payments.CheckoutOrder(ctx, req)
	if err != nil {
		return nil, err
	}
	return result.Order, nil
}

// syncWebhookQueue delivers queued webhooks at once, as the Frame events
// queue would shortly after.
type syncWebhookQueue struct {
	events business.EventBusiness
}

func (q *syncWebhookQueue) Enqueue(ctx context.Context, eventIDs []string) error {
	q.events.Deliver(ctx, eventIDs)
	return nil
}

// --- payment service (refunds) ---

// fakeRefunds stands in for the payment service's Send and Status. A sent
// refund stays pending until settle decides it.
type fakeRefunds struct {
	mu       sync.Mutex
	sent     map[string]*business.RefundState // by reference
	amounts  map[string]int64
	payees   map[string]string
	sends    int
	failSend error
	// loseResponse makes Send take the refund and then fail, the way a
	// response lost on the network would.
	loseResponse bool
}

func newFakeRefunds() *fakeRefunds {
	return &fakeRefunds{
		sent: map[string]*business.RefundState{}, amounts: map[string]int64{}, payees: map[string]string{},
	}
}

func (f *fakeRefunds) Send(_ context.Context, refund *models.OrderRefund) (*business.RefundState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSend != nil {
		return nil, f.failSend
	}
	f.sends++
	state := &business.RefundState{PaymentID: "pay-" + util.RandomAlphaNumericString(8)}
	f.sent[refund.PaymentReference()] = state
	f.amounts[refund.PaymentReference()] = refund.AmountNanos
	f.payees[refund.PaymentReference()] = refund.ProfileID + "/" + refund.ContactID
	if f.loseResponse {
		f.loseResponse = false
		return nil, connect.NewError(connect.CodeUnavailable, "connection reset")
	}
	return &business.RefundState{PaymentID: state.PaymentID, Outcome: state.Outcome}, nil
}

func (f *fakeRefunds) Status(_ context.Context, refund *models.OrderRefund) (*business.RefundState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, state := range f.sent {
		if state.PaymentID == refund.PaymentID {
			return &business.RefundState{PaymentID: state.PaymentID, Outcome: state.Outcome}, nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, "payment not found")
}

func (f *fakeRefunds) FindByReference(_ context.Context, refund *models.OrderRefund) (*business.RefundState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.sent[refund.PaymentReference()]
	if !ok {
		return nil, nil //nolint:nilnil // holds none
	}
	return &business.RefundState{PaymentID: state.PaymentID, Outcome: state.Outcome}, nil
}

// confirmAll completes every sent refund the way the payment rail would.
func (f *fakeRefunds) confirmAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, state := range f.sent {
		state.Outcome = business.RefundOutcomeSucceeded
	}
}

// failAll fails every sent refund the way the payment rail would.
func (f *fakeRefunds) failAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, state := range f.sent {
		state.Outcome = business.RefundOutcomeFailed
	}
}

func (f *fakeRefunds) sendCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sends
}

// refunded returns the amount sent under references starting with prefix.
func (f *fakeRefunds) refunded(prefix string) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	var total int64
	for ref, amount := range f.amounts {
		if strings.HasPrefix(ref, prefix) {
			total += amount
		}
	}
	return total
}

func (f *fakeRefunds) payee(reference string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.payees[reference]
}

// partitionOf is the partition an outbound call names: the tenancy set on
// ctx (forwarded as the X-Partition-Id header), else the caller's own.
func partitionOf(ctx context.Context) string {
	if info := util.GetTenancy(ctx); info != nil {
		return info.GetPartitionID()
	}
	return security.ClaimsFromContext(ctx).GetPartitionID()
}

// --- billing ---

// fakeBilling stands in for the billing service: invoices are unique per
// source in a partition, a checkout payment is verified against its
// session the way billing verifies it, and every document is keyed so a
// retry returns the first one.
type fakeBilling struct {
	mu       sync.Mutex
	checkout *fakeCheckout
	invoices map[string]*fakeInvoice // by id
	// down fails every call the way an unreachable billing service would.
	down error
	// refuse fails every call with a refusal about the request itself.
	refuse error
	calls  map[string]int
	// partitions records the tenancy of every call.
	partitions []string
	// layawayPolicy replaces the default layaway policy when set.
	layawayPolicy *billingv1.LayawayPolicy
	// cancelInitiators records who each CancelLayaway was for.
	cancelInitiators []billingv1.LayawayCancelInitiator
}

type fakeInvoice struct {
	partition    string
	req          *billingv1.CreateInvoiceRequest
	id           string
	totalNanos   int64
	paidNanos    int64
	creditNanos  int64
	receipts     []*billingv1.Receipt
	receiptReqs  []*billingv1.RecordPaymentRequest
	creditNotes  []*billingv1.CreditNote
	creditNoteRq []*billingv1.IssueCreditNoteRequest
	// plan is the invoice's layaway plan, when it is sold on layaway.
	plan *fakePlan
}

func newFakeBilling(checkout *fakeCheckout) *fakeBilling {
	return &fakeBilling{checkout: checkout, invoices: map[string]*fakeInvoice{}, calls: map[string]int{}}
}

func (f *fakeBilling) enter(ctx context.Context, call string) (string, error) {
	f.calls[call]++
	partition := partitionOf(ctx)
	f.partitions = append(f.partitions, partition)
	if f.down != nil {
		return "", f.down
	}
	if f.refuse != nil {
		return "", f.refuse
	}
	return partition, nil
}

func nanosOf(m *commonv1.Money) int64 {
	return m.GetUnits()*1_000_000_000 + int64(m.GetNanos())
}

func (f *fakeBilling) CreateInvoice(
	ctx context.Context,
	req *billingv1.CreateInvoiceRequest,
) (*billingv1.Invoice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	partition, err := f.enter(ctx, "CreateInvoice")
	if err != nil {
		return nil, err
	}
	for _, inv := range f.invoices {
		if inv.partition == partition && inv.req.GetSourceType() == req.GetSourceType() &&
			inv.req.GetSourceRef() == req.GetSourceRef() {
			if req.HasLayaway() && !proto.Equal(req.GetLayaway(), inv.req.GetLayaway()) {
				return nil, connect.NewError(connect.CodeAlreadyExists, "the invoice has other layaway terms")
			}
			return inv.proto(), nil
		}
	}
	inv := &fakeInvoice{partition: partition, req: req, id: "inv_" + strings.ToLower(util.RandomAlphaNumericString(10))}
	for _, line := range req.GetLines() {
		qty, _ := strconv.ParseInt(line.GetQuantity(), 10, 64)
		inv.totalNanos += qty*nanosOf(line.GetUnitPrice()) - nanosOf(line.GetDiscountAmount())
	}
	if req.HasLayaway() {
		plan, planErr := f.buildPlan(inv.totalNanos, req.GetLayaway())
		if planErr != nil {
			return nil, planErr
		}
		inv.plan = plan
	}
	f.invoices[inv.id] = inv
	return inv.proto(), nil
}

func (inv *fakeInvoice) proto() *billingv1.Invoice {
	invoice := billingv1.Invoice_builder{
		Id: inv.id, SourceType: inv.req.GetSourceType(), SourceRef: inv.req.GetSourceRef(),
		HostedUrl: "https://pay.example/d/" + inv.id,
	}.Build()
	if inv.plan != nil {
		invoice.SetLayaway(inv.planProto())
	}
	return invoice
}

func (f *fakeBilling) invoiceFor(partition, id string) (*fakeInvoice, error) {
	inv, ok := f.invoices[id]
	if !ok || inv.partition != partition {
		return nil, connect.NewError(connect.CodeNotFound, "invoice not found")
	}
	return inv, nil
}

func (f *fakeBilling) RecordPayment(
	ctx context.Context,
	req *billingv1.RecordPaymentRequest,
) (*billingv1.Receipt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	partition, err := f.enter(ctx, "RecordPayment")
	if err != nil {
		return nil, err
	}
	inv, err := f.invoiceFor(partition, req.GetId())
	if err != nil {
		return nil, err
	}
	for _, r := range inv.receipts {
		if (req.GetCheckoutSessionRef() != "" && r.GetCheckoutSessionRef() == req.GetCheckoutSessionRef()) ||
			(req.GetReference() != "" && r.GetReference() == req.GetReference()) {
			return r, nil
		}
	}
	amount := nanosOf(req.GetAmount())
	promptID := ""
	switch req.GetKind() {
	case billingv1.ReceiptKind_RECEIPT_KIND_PAYMENT:
		session := f.checkout.session(req.GetCheckoutSessionRef())
		if session == nil || session.GetStatus() != checkoutv1.SessionStatus_SESSION_STATUS_COMPLETED {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "checkout session is not completed")
		}
		if session.GetOrderRef() != inv.id && session.GetOrderRef() != inv.req.GetSourceRef() {
			return nil, connect.NewError(connect.CodeFailedPrecondition, "checkout session is not for this invoice")
		}
		amount = nanosOf(session.GetAmount())
		promptID = session.GetPromptId()
		if promptID == "" {
			promptID = session.GetPaymentId()
		}
	case billingv1.ReceiptKind_RECEIPT_KIND_RECORDED:
		if req.GetReference() == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "a recorded payment needs a reference")
		}
	case billingv1.ReceiptKind_RECEIPT_KIND_UNSPECIFIED:
		return nil, connect.NewError(connect.CodeInvalidArgument, "kind is required")
	}
	id := "rct_" + strings.ToLower(util.RandomAlphaNumericString(10))
	receipt := billingv1.Receipt_builder{
		Id: id, InvoiceId: inv.id, Kind: req.GetKind(), Amount: req.GetAmount(),
		CheckoutSessionRef: req.GetCheckoutSessionRef(), Reference: req.GetReference(), PromptId: promptID,
		HostedUrl: "https://pay.example/d/" + id,
	}.Build()
	if inv.plan != nil && models.LayawayEnded(inv.plan.status) {
		// A payment after the plan ended is receipted and owed back.
		inv.plan.refundDue += amount
	}
	inv.paidNanos += amount
	inv.advancePlan()
	inv.receipts = append(inv.receipts, receipt)
	inv.receiptReqs = append(inv.receiptReqs, req)
	return receipt, nil
}

func (f *fakeBilling) IssueCreditNote(
	ctx context.Context,
	req *billingv1.IssueCreditNoteRequest,
) (*billingv1.CreditNote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	partition, err := f.enter(ctx, "IssueCreditNote")
	if err != nil {
		return nil, err
	}
	inv, err := f.invoiceFor(partition, req.GetInvoiceId())
	if err != nil {
		return nil, err
	}
	for i, cn := range inv.creditNotes {
		if inv.creditNoteRq[i].GetReference() == req.GetReference() {
			return cn, nil
		}
	}
	if req.GetReason() == billingv1.CreditNoteReason_CREDIT_NOTE_REASON_REFUND &&
		req.GetPromptId() == "" && req.GetReceiptId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "a refund credit note needs prompt_id or receipt_id")
	}
	amount := nanosOf(req.GetAmount())
	if amount > inv.totalNanos-inv.creditNanos {
		return nil, connect.NewError(
			connect.CodeFailedPrecondition,
			"credit note exceeds what the invoice still charges",
		)
	}
	id := "crn_" + strings.ToLower(util.RandomAlphaNumericString(10))
	cn := billingv1.CreditNote_builder{
		Id: id, InvoiceId: inv.id, Reason: req.GetReason(), Amount: req.GetAmount(),
		ReceiptId: req.GetReceiptId(), PromptId: req.GetPromptId(), HostedUrl: "https://pay.example/d/" + id,
	}.Build()
	inv.creditNanos += amount
	inv.creditNotes = append(inv.creditNotes, cn)
	inv.creditNoteRq = append(inv.creditNoteRq, req)
	return cn, nil
}

// invoiceOf returns the invoice billing holds for an order, nil when none.
func (f *fakeBilling) invoiceOf(orderID string) *fakeInvoice {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, inv := range f.invoices {
		if inv.req.GetSourceRef() == business.BillingSourceRef(orderID) {
			return inv
		}
	}
	return nil
}

func (f *fakeBilling) callCount(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[call]
}

func (f *fakeBilling) setDown(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = err
}

func (f *fakeBilling) setRefuse(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refuse = err
}

func (f *fakeBilling) seenPartitions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.partitions...)
}
