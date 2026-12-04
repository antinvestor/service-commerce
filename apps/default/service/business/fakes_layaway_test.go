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
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
)

const (
	nanosPerCent = int64(10_000_000)
	fakeGrace    = 7
)

// fakePlan is billing's layaway plan of an invoice, built the way billing
// builds it (§1.2 of the layaway design): the deposit raised to the
// policy's minimum and rounded up to the cent, the rest split evenly with
// the remainder on the earliest entries, cumulative targets.
type fakePlan struct {
	terms     *billingv1.LayawayTerms
	entries   []fakeEntry
	status    int32
	fee       int64
	refundDue int64
	refunded  int64
	graceEnds *time.Time
	endedBy   billingv1.LayawayCancelInitiator
	feePct    int64
}

type fakeEntry struct {
	due        time.Time
	amount     int64
	cumulative int64
}

func (f *fakeBilling) policy() *billingv1.LayawayPolicy {
	if f.layawayPolicy != nil {
		return f.layawayPolicy
	}
	return billingv1.LayawayPolicy_builder{
		Enabled:                proto.Bool(true),
		MinDepositPercent:      proto.Int32(20),
		MaxTermDays:            proto.Int32(90),
		MaxInstalments:         proto.Int32(12),
		Flexible:               proto.Bool(true),
		GraceDays:              proto.Int32(fakeGrace),
		CancellationFeePercent: proto.Int32(0),
		CustomerCancel:         proto.Bool(true),
	}.Build()
}

func (f *fakeBilling) buildPlan(total int64, terms *billingv1.LayawayTerms) (*fakePlan, error) {
	policy := f.policy()
	if !policy.GetEnabled() {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "layaway is not enabled for this partition")
	}
	n := int64(terms.GetInstalments())
	if terms.GetInstalments() > policy.GetMaxInstalments() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "at most 12 instalments")
	}
	minDeposit := (total*int64(policy.GetMinDepositPercent()) + 100*nanosPerCent - 1) / (100 * nanosPerCent) * nanosPerCent
	deposit := max(nanosOf(terms.GetDeposit()), minDeposit)
	if deposit >= total {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the deposit must be below the total")
	}
	rest := (total - deposit) / nanosPerCent
	each, extra := rest/(n-1), rest%(n-1)
	start := time.Now().UTC().Truncate(time.Second)
	plan := &fakePlan{terms: terms, status: int32(billingv1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT),
		feePct: int64(policy.GetCancellationFeePercent())}
	cumulative := deposit
	plan.entries = append(plan.entries, fakeEntry{due: start, amount: deposit, cumulative: deposit})
	for k := int64(1); k < n; k++ {
		amount := each * nanosPerCent
		if k <= extra {
			amount += nanosPerCent
		}
		cumulative += amount
		var due time.Time
		switch terms.GetFrequency() { //nolint:exhaustive // the rest are weekly
		case billingv1.LayawayFrequency_LAYAWAY_FREQUENCY_FORTNIGHTLY:
			due = start.AddDate(0, 0, int(14*k))
		case billingv1.LayawayFrequency_LAYAWAY_FREQUENCY_MONTHLY:
			due = start.AddDate(0, int(k), 0)
		default:
			due = start.AddDate(0, 0, int(7*k))
		}
		plan.entries = append(plan.entries, fakeEntry{due: due, amount: amount, cumulative: cumulative})
	}
	return plan, nil
}

// receive adds a receipted payment. A payment after the plan ended is
// receipted and owed back.
func (inv *fakeInvoice) receive(amount int64) {
	if inv.plan != nil && models.LayawayEnded(inv.plan.status) {
		inv.plan.refundDue += amount
	}
	inv.paidNanos += amount
	inv.advancePlan()
}

// advancePlan moves a running plan forward after a payment.
func (inv *fakeInvoice) advancePlan() {
	p := inv.plan
	if p == nil || models.LayawayEnded(p.status) {
		return
	}
	switch {
	case inv.paidNanos >= inv.totalNanos:
		p.status = models.LayawayCompleted
		p.graceEnds = nil
	case inv.paidNanos > 0 && p.status != models.LayawayOverdue:
		p.status = models.LayawayActive
	}
}

func (inv *fakeInvoice) planProto() *billingv1.LayawayPlan {
	p := inv.plan
	paid := inv.paidNanos
	ccy := inv.req.GetCurrency()
	money := func(n int64) *commonv1.Money { return models.MoneyFromNanos(ccy, n) }
	var schedule []*billingv1.LayawayEntry
	entriesPaid := int32(0)
	var nextDue *timestamppb.Timestamp
	var nextMin int64
	previous := int64(0)
	for i, e := range p.entries {
		status := billingv1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_UPCOMING
		switch {
		case paid >= e.cumulative:
			status = billingv1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID
			entriesPaid++
		case paid > previous:
			status = billingv1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PART_PAID
		case p.status == models.LayawayOverdue && e.due.Before(time.Now()):
			status = billingv1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_DUE
		}
		if paid < e.cumulative && nextDue == nil && models.LayawayRunning(p.status) {
			nextDue = timestamppb.New(e.due)
			nextMin = e.cumulative - paid
		}
		previous = e.cumulative
		schedule = append(schedule, billingv1.LayawayEntry_builder{
			Number: int32(i + 1), DueAt: timestamppb.New(e.due), Amount: money(e.amount),
			Cumulative: money(e.cumulative), Status: status,
		}.Build())
	}
	plan := billingv1.LayawayPlan_builder{
		Terms: p.terms, Schedule: schedule, Status: billingv1.LayawayStatus(p.status),
		EntriesPaid: entriesPaid, Entries: int32(len(p.entries)), NextDueAt: nextDue,
		NextMinimum: money(nextMin), Balance: money(max(inv.totalNanos-paid, 0)), Paid: money(paid),
		GraceDays: fakeGrace, Fee: money(p.fee), RefundDue: money(p.refundDue), Refunded: money(p.refunded),
		EndedBy: p.endedBy,
	}
	if p.graceEnds != nil {
		plan.GraceEndsAt = timestamppb.New(*p.graceEnds)
	}
	return plan.Build()
}

// endPlan cancels or forfeits a plan the way billing's CancelLayaway does:
// the fee is a share of what was paid, the unpaid part is credited and the
// rest is owed back.
func (inv *fakeInvoice) endPlan(status int32, by billingv1.LayawayCancelInitiator) {
	p := inv.plan
	p.status = status
	p.endedBy = by
	p.graceEnds = nil
	p.fee = inv.paidNanos * p.feePct / 100 / nanosPerCent * nanosPerCent
	p.refundDue = inv.paidNanos - p.fee
	inv.creditNanos += max(inv.totalNanos-inv.paidNanos, 0)
}

func (f *fakeBilling) GetInvoice(ctx context.Context, id string) (*billingv1.Invoice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	partition, err := f.enter(ctx, "GetInvoice")
	if err != nil {
		return nil, err
	}
	inv, err := f.invoiceFor(partition, id)
	if err != nil {
		return nil, err
	}
	return inv.proto(), nil
}

func (f *fakeBilling) QuoteLayaway(
	ctx context.Context,
	req *billingv1.QuoteLayawayRequest,
) (*billingv1.QuoteLayawayResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.enter(ctx, "QuoteLayaway"); err != nil {
		return nil, err
	}
	plan, err := f.buildPlan(nanosOf(req.GetTotal()), req.GetTerms())
	if err != nil {
		return nil, err
	}
	inv := &fakeInvoice{req: billingv1.CreateInvoiceRequest_builder{Currency: req.GetTotal().GetCurrencyCode()}.Build(),
		totalNanos: nanosOf(req.GetTotal()), plan: plan}
	return billingv1.QuoteLayawayResponse_builder{Data: inv.planProto(), Policy: f.policy()}.Build(), nil
}

func (f *fakeBilling) CancelLayaway(
	ctx context.Context,
	req *billingv1.CancelLayawayRequest,
) (*billingv1.Invoice, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	partition, err := f.enter(ctx, "CancelLayaway")
	if err != nil {
		return nil, err
	}
	f.cancelInitiators = append(f.cancelInitiators, req.GetInitiator())
	inv, err := f.invoiceFor(partition, req.GetId())
	if err != nil {
		return nil, err
	}
	if inv.plan == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the invoice has no layaway plan")
	}
	if models.LayawayEnded(inv.plan.status) {
		return inv.proto(), nil
	}
	if !models.LayawayRunning(inv.plan.status) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the plan is not running")
	}
	if req.GetInitiator() == billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_CUSTOMER &&
		!f.policy().GetCustomerCancel() {
		return nil, connect.NewError(connect.CodePermissionDenied, "customers may not cancel layaway plans here")
	}
	inv.endPlan(models.LayawayCancelled, req.GetInitiator())
	return inv.proto(), nil
}

func (f *fakeBilling) GetLayawayPolicy(ctx context.Context) (*billingv1.LayawayPolicy, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.enter(ctx, "GetLayawayPolicy"); err != nil {
		return nil, err
	}
	return f.policy(), nil
}

// forfeit ends an order's plan after grace, as billing's plan step does.
func (f *fakeBilling) forfeit(orderID string) {
	inv := f.invoiceOf(orderID)
	f.mu.Lock()
	defer f.mu.Unlock()
	inv.endPlan(models.LayawayForfeited, billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_SYSTEM)
}

// overdue marks an order's plan past a due date, within grace.
func (f *fakeBilling) overdue(orderID string) {
	inv := f.invoiceOf(orderID)
	f.mu.Lock()
	defer f.mu.Unlock()
	inv.plan.status = models.LayawayOverdue
	grace := time.Now().Add(fakeGrace * 24 * time.Hour).UTC().Truncate(time.Second)
	inv.plan.graceEnds = &grace
}

// shiftDue moves every due date of an order's plan by d.
func (f *fakeBilling) shiftDue(orderID string, d time.Duration) {
	inv := f.invoiceOf(orderID)
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range inv.plan.entries {
		inv.plan.entries[i].due = inv.plan.entries[i].due.Add(d)
	}
}

// setPolicy replaces the partition's layaway policy.
func (f *fakeBilling) setPolicy(policy *billingv1.LayawayPolicy) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.layawayPolicy = policy
}

// --- notifications ---

func (r *recordingNotifier) LayawayReminder(_ context.Context, _ *models.Shop, o *models.Order) {
	r.record("layaway_reminder", o)
}

func (r *recordingNotifier) LayawayMissed(_ context.Context, _ *models.Shop, o *models.Order) {
	r.record("layaway_missed", o)
}

func (r *recordingNotifier) LayawayEnded(_ context.Context, _ *models.Shop, o *models.Order, _ string) {
	r.record("layaway_ended", o)
}

// lapse voids an order's plan as billing does when its deposit window ends
// before it heard of a payment.
func (f *fakeBilling) lapse(orderID string) {
	inv := f.invoiceOf(orderID)
	f.mu.Lock()
	defer f.mu.Unlock()
	inv.plan.status = models.LayawayLapsed
}

// receiptedAmount is what billing receipts: what the payment really took
// when set, else the amount found.
func (f *fakeBilling) receiptedAmount(
	inv *fakeInvoice,
	req *billingv1.RecordPaymentRequest,
	amount int64,
) (int64, *commonv1.Money) {
	if f.paidAmount != nil && req.GetKind() == billingv1.ReceiptKind_RECEIPT_KIND_PAYMENT {
		return nanosOf(f.paidAmount), f.paidAmount
	}
	if req.GetAmount() != nil {
		return amount, req.GetAmount()
	}
	return amount, models.MoneyFromNanos(inv.req.GetCurrency(), amount)
}

func (f *fakeBilling) setPaidAmount(m *commonv1.Money) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.paidAmount = m
}
