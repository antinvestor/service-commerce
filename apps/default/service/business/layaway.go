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
	"slices"
	"strings"
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	checkoutv1 "buf.build/gen/go/antinvestor/payment/protocolbuffers/go/checkout/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3/data"
	"github.com/pitabwire/util"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// LayawayBilling is billing's layaway support as commerce uses it. A
// layaway plan is a billing invoice with a payment schedule; every call
// runs in the seller's tenancy, whoever made it.
type LayawayBilling interface {
	// CreateLayawayInvoice issues the order's invoice with its plan. The
	// order is not stored yet: its id and tenancy must already be set.
	CreateLayawayInvoice(ctx context.Context, order *models.Order) (*billingv1.Invoice, error)
	// LayawayInvoice reads the order's invoice and plan.
	LayawayInvoice(ctx context.Context, order *models.Order) (*billingv1.Invoice, error)
	// CancelLayaway ends the order's plan, for the buyer or for staff.
	CancelLayaway(ctx context.Context, order *models.Order, staff bool, reason string) (*billingv1.Invoice, error)
	// QuoteLayaway previews the plan a sale of total would get from shop.
	QuoteLayaway(
		ctx context.Context,
		shop *models.Shop,
		total *commonv1.Money,
		terms *billingv1.LayawayTerms,
	) (*billingv1.QuoteLayawayResponse, error)
	// LayawayPolicy reads the shop's partition layaway policy.
	LayawayPolicy(ctx context.Context, shop *models.Shop) (*billingv1.LayawayPolicy, error)
}

const (
	// MsgLayawayUnavailable is what a buyer is told when billing cannot
	// take a layaway plan right now.
	MsgLayawayUnavailable = "Layaway is unavailable right now, try again or pay in full"
	// layawayLabel names a plan on the checkout page.
	layawayLabel = "Layaway"
	// layawayCheckInterval is how often the reconcile sweep reads a running
	// plan from billing.
	layawayCheckInterval = time.Hour
	// layawayReminderLead is how long before a due date the buyer is
	// reminded.
	layawayReminderLead = 3 * 24 * time.Hour
	// Checkout's instalment progress limits (checkout.v1 validation).
	progressMaxEntries = 52
	// layawayRefundSuffix keys the refund of a plan's deposits.
	layawayRefundSuffix = ":layaway"

	cancelReasonLayawayForfeited = "layaway forfeited: an instalment was not paid by the end of grace"
	cancelReasonLayawayCancelled = "layaway cancelled"
	cancelReasonLayawayLapsed    = "layaway lapsed: billing closed the plan before the deposit reached it"

	defaultLayawayMaxInstalments = 12
)

// ErrLayawayRefused marks an error about the layaway plan a buyer asked
// for; its message is fit to show them.
var ErrLayawayRefused = errors.New("layaway refused")

func layawayRefused(code connect.Code, message string) error {
	return connect.NewError(code, message).WithCause(ErrLayawayRefused)
}

// layawayUnavailable refuses a layaway order billing could not take.
func layawayUnavailable() error {
	return layawayRefused(connect.CodeUnavailable, MsgLayawayUnavailable)
}

// --- billing calls ---

func (b *orderBilling) CreateLayawayInvoice(ctx context.Context, order *models.Order) (*billingv1.Invoice, error) {
	req := invoiceRequest(order)
	req.SetLayaway(billingLayawayTerms(order))
	return b.gateway.CreateInvoice(tenancyOf(ctx, &order.BaseModel), req)
}

func (b *orderBilling) LayawayInvoice(ctx context.Context, order *models.Order) (*billingv1.Invoice, error) {
	if order.BillingInvoiceID == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "the order has no layaway plan")
	}
	return b.gateway.GetInvoice(tenancyOf(ctx, &order.BaseModel), order.BillingInvoiceID)
}

func (b *orderBilling) CancelLayaway(
	ctx context.Context,
	order *models.Order,
	staff bool,
	reason string,
) (*billingv1.Invoice, error) {
	initiator := billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_CUSTOMER
	if staff {
		initiator = billingv1.LayawayCancelInitiator_LAYAWAY_CANCEL_INITIATOR_MERCHANT
	}
	return b.gateway.CancelLayaway(tenancyOf(ctx, &order.BaseModel), billingv1.CancelLayawayRequest_builder{
		Id:        order.BillingInvoiceID,
		Initiator: initiator,
		Reason:    truncateRunes(reason, billingDescriptionMaxLen),
	}.Build())
}

func (b *orderBilling) QuoteLayaway(
	ctx context.Context,
	shop *models.Shop,
	total *commonv1.Money,
	terms *billingv1.LayawayTerms,
) (*billingv1.QuoteLayawayResponse, error) {
	return b.gateway.QuoteLayaway(tenancyOf(ctx, &shop.BaseModel),
		billingv1.QuoteLayawayRequest_builder{Total: total, Terms: terms}.Build())
}

func (b *orderBilling) LayawayPolicy(ctx context.Context, shop *models.Shop) (*billingv1.LayawayPolicy, error) {
	return b.gateway.GetLayawayPolicy(tenancyOf(ctx, &shop.BaseModel))
}

// billingLayawayTerms is the order's chosen plan as billing takes it.
func billingLayawayTerms(order *models.Order) *billingv1.LayawayTerms {
	terms := order.LayawayTerms
	if terms == nil {
		return nil
	}
	builder := billingv1.LayawayTerms_builder{
		Frequency:          billingv1.LayawayFrequency(terms.Frequency),
		Instalments:        terms.Instalments,
		Flexible:           terms.Flexible,
		DepositWindowHours: terms.DepositWindowHours,
	}
	if terms.DepositNanos > 0 {
		builder.Deposit = models.MoneyFromNanos(order.TotalCurrency, terms.DepositNanos)
	}
	return builder.Build()
}

// --- the plan as commerce keeps it ---

func moneyNanos(m *commonv1.Money) int64 {
	if m == nil {
		return 0
	}
	return models.MoneyNanos(m.GetUnits(), m.GetNanos())
}

func timeOf(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil || !ts.IsValid() || (ts.GetSeconds() == 0 && ts.GetNanos() == 0) {
		return nil
	}
	t := ts.AsTime()
	return &t
}

// applyLayawayPlan copies billing's plan onto the order. The policy facts
// commerce snapshotted when the order was placed are kept.
func applyLayawayPlan(order *models.Order, plan *billingv1.LayawayPlan) {
	if plan == nil {
		return
	}
	previous := order.LayawayPlan
	snapshot := &models.LayawayPlan{
		Frequency:       int32(plan.GetTerms().GetFrequency()),
		Entries:         plan.GetEntries(),
		EntriesPaid:     plan.GetEntriesPaid(),
		Flexible:        plan.GetTerms().GetFlexible(),
		GraceDays:       plan.GetGraceDays(),
		MinPaymentNanos: moneyNanos(plan.GetMinPayment()),
		StartedAt:       timeOf(plan.GetStartedAt()),
		EndedAt:         timeOf(plan.GetEndedAt()),
		EndReason:       plan.GetEndReason(),
		EndedBy:         int32(plan.GetEndedBy()),
	}
	if snapshot.Frequency == 0 && order.LayawayTerms != nil {
		snapshot.Frequency = order.LayawayTerms.Frequency
	}
	if snapshot.Entries == 0 {
		snapshot.Entries = int32(len(plan.GetSchedule())) //nolint:gosec // at most 24 entries
	}
	if previous != nil {
		snapshot.CustomerCanCancel = previous.CustomerCanCancel
		snapshot.CancellationFeePercent = previous.CancellationFeePercent
	}
	for _, entry := range plan.GetSchedule() {
		snapshot.Schedule = append(snapshot.Schedule, models.LayawayEntry{
			Number:          entry.GetNumber(),
			DueAt:           entry.GetDueAt().AsTime(),
			AmountNanos:     moneyNanos(entry.GetAmount()),
			CumulativeNanos: moneyNanos(entry.GetCumulative()),
			Status:          int32(entry.GetStatus()),
		})
	}

	order.LayawayPlan = snapshot
	order.LayawayStatus = nextLayawayStatus(order.LayawayStatus, int32(plan.GetStatus()))
	order.LayawayNextDueAt = timeOf(plan.GetNextDueAt())
	order.LayawayNextMinimumNanos = moneyNanos(plan.GetNextMinimum())
	order.LayawayBalanceNanos = moneyNanos(plan.GetBalance())
	order.LayawayPaidNanos = moneyNanos(plan.GetPaid())
	order.LayawayRefundDueNanos = moneyNanos(plan.GetRefundDue())
	order.LayawayRefundedNanos = moneyNanos(plan.GetRefunded())
	order.LayawayFeeNanos = moneyNanos(plan.GetFee())
	order.LayawayGraceEndsAt = timeOf(plan.GetGraceEndsAt())
	if reserved := snapshot.ReservedUntil(); !reserved.IsZero() {
		// Stock stays reserved until the plan's last due date plus grace.
		order.BalanceDueAt = &reserved
	}
}

// nextLayawayStatus is the plan status commerce keeps after billing reports
// reported. A plan commerce saw complete or end never runs again: billing
// may lag behind a payment commerce applied (its receipt is still to be
// sent), and an ended plan is terminal.
func nextLayawayStatus(current, reported int32) int32 {
	if reported == 0 {
		return current // billing said nothing about it
	}
	if models.LayawayRunning(reported) && !models.LayawayRunning(current) && current != 0 {
		return current
	}
	if current == models.LayawayCompleted {
		// Paid in full in commerce: the whole order is a sale and may have
		// shipped. A plan billing reports ended after that is for staff.
		return current
	}
	return reported
}

// snapshotLayawayPolicy keeps the seller's policy facts the plan does not
// carry, shown to the buyer for the life of the order.
func snapshotLayawayPolicy(order *models.Order, policy *billingv1.LayawayPolicy) {
	if order.LayawayPlan == nil {
		order.LayawayPlan = &models.LayawayPlan{}
	}
	order.LayawayPlan.CustomerCanCancel = policy == nil || !policy.HasCustomerCancel() || policy.GetCustomerCancel()
	order.LayawayPlan.CancellationFeePercent = policy.GetCancellationFeePercent()
}

// --- choosing a plan ---

// allLayawayFrequencies is every frequency billing can schedule.
func allLayawayFrequencies() []int32 {
	return []int32{
		int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY),
		int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_FORTNIGHTLY),
		int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_MONTHLY),
	}
}

func frequencyName(f int32) string {
	return strings.ToLower(strings.TrimPrefix(commercev1.LayawayFrequency(f).String(), "LAYAWAY_FREQUENCY_"))
}

// checkLayawayChoice refuses a choice outside offer.
func checkLayawayChoice(choice *commercev1.LayawayChoice, offer *models.LayawayOffer) error {
	if offer == nil || !offer.Enabled {
		return layawayRefused(connect.CodeFailedPrecondition, "layaway is not offered for these items")
	}
	frequency := int32(choice.GetFrequency())
	if frequency <= 0 || frequency > int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_MONTHLY) {
		return layawayRefused(connect.CodeInvalidArgument, "choose weekly, fortnightly or monthly payments")
	}
	if len(offer.Frequencies) > 0 && !slices.Contains(offer.Frequencies, frequency) {
		return layawayRefused(connect.CodeInvalidArgument,
			fmt.Sprintf("%s layaway is not offered for these items", frequencyName(frequency)))
	}
	n := choice.GetInstalments()
	if n < layawayMinInstalments || n > layawayMaxInstalments {
		return layawayRefused(connect.CodeInvalidArgument, "a layaway plan has between 2 and 24 payments")
	}
	if len(offer.InstalmentOptions) > 0 && !slices.Contains(offer.InstalmentOptions, n) {
		return layawayRefused(connect.CodeInvalidArgument,
			fmt.Sprintf("a plan of %d payments is not offered for these items", n))
	}
	if choice.GetFlexible() && !offer.AllowFlexible {
		return layawayRefused(connect.CodeInvalidArgument, "flexible layaway plans are not offered for these items")
	}
	return nil
}

// layawayDeposit is the deposit asked of billing: the buyer's, raised to
// the order policy's minimum. It must leave something to pay later.
func layawayDeposit(
	choice *commercev1.LayawayChoice,
	policy *models.PaymentPolicy,
	currency string,
	total int64,
) (int64, error) {
	var deposit int64
	if m := choice.GetDeposit(); m != nil && (m.GetUnits() != 0 || m.GetNanos() != 0) {
		if !strings.EqualFold(m.GetCurrencyCode(), currency) {
			return 0, layawayRefused(connect.CodeInvalidArgument, "the deposit must be in "+currency)
		}
		units, nanos := models.RoundToCents(m.GetUnits(), m.GetNanos())
		deposit = models.MoneyNanos(units, nanos)
		if deposit < 0 {
			return 0, layawayRefused(connect.CodeInvalidArgument, "the deposit must not be negative")
		}
	}
	if policy != nil {
		deposit = max(deposit, percentOfCeilCents(total, policy.MinDepositPercent))
	}
	if deposit >= total {
		return 0, layawayRefused(connect.CodeInvalidArgument,
			"a deposit of the whole order is a payment in full; pay in full instead")
	}
	return deposit, nil
}

// depositWindowHours is the order's payment window in whole hours, with
// room for the checkout session that may extend it, so billing never lapses
// a plan whose deposit page is still open.
func depositWindowHours(window time.Duration) int32 {
	hours := (window + sessionTTL + time.Hour - 1) / time.Hour
	return int32(min(max(hours, 1), maxDepositWindowHours))
}

// maxDepositWindowHours is billing's limit on the deposit window.
const maxDepositWindowHours = 720

// --- checkout progress ---

// entryStatusName is a schedule entry's status as checkout shows it.
func entryStatusName(status int32) string {
	switch commercev1.LayawayEntryStatus(status) { //nolint:exhaustive // the rest are upcoming
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID:
		return "paid"
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PART_PAID:
		return "part_paid"
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_DUE:
		return "due"
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_MISSED:
		return "missed"
	default:
		return "upcoming"
	}
}

// instalmentProgress is the plan card hosted checkout shows above the
// amount; nil when the plan has no schedule.
func instalmentProgress(order *models.Order) *checkoutv1.InstalmentProgress {
	plan := order.LayawayPlan
	if plan == nil || len(plan.Schedule) == 0 || len(plan.Schedule) > progressMaxEntries {
		return nil
	}
	entries := int32(len(plan.Schedule)) //nolint:gosec // at most 52
	progress := checkoutv1.InstalmentProgress_builder{
		Label:   layawayLabel,
		Entry:   min(plan.EntriesPaid+1, entries),
		Entries: entries,
		Paid:    models.MoneyFromNanos(order.TotalCurrency, order.LayawayPaidNanos),
		Total:   models.MoneyFromNanos(order.TotalCurrency, order.TotalNanosValue()),
	}
	if progress.Paid == nil {
		progress.Paid = models.MoneyFromNanos(order.TotalCurrency, 0)
	}
	if order.LayawayNextDueAt != nil {
		progress.NextDueAt = order.LayawayNextDueAt.UTC().Format(time.RFC3339)
	}
	if order.LayawayGraceEndsAt != nil {
		progress.GraceEndsAt = order.LayawayGraceEndsAt.UTC().Format(time.RFC3339)
	}
	for _, entry := range plan.Schedule {
		progress.Schedule = append(progress.Schedule, checkoutv1.InstalmentProgressEntry_builder{
			Number: entry.Number,
			DueAt:  entry.DueAt.UTC().Format(time.RFC3339),
			Amount: models.MoneyFromNanos(order.TotalCurrency, entry.AmountNanos),
			Status: entryStatusName(entry.Status),
		}.Build())
	}
	return progress.Build()
}

// --- paying instalments ---

// layawayInstalment reads the plan fresh from billing and checks the amount
// the buyer asked to pay now against what billing accepts: the next minimum
// up to the balance. Empty asks for the next minimum. It returns the amount
// to suggest and the bounds the buyer may choose between.
func (pb *paymentBusiness) layawayInstalment(
	ctx context.Context,
	order *models.Order,
	requested *commonv1.Money,
) (int64, *amountBounds, error) {
	if !pb.readLayaway(ctx, order) {
		return 0, nil, connect.NewError(connect.CodeUnavailable,
			"your layaway plan could not be read just now; please try again")
	}
	if !models.LayawayRunning(order.LayawayStatus) {
		return 0, nil, connect.NewError(connect.CodeFailedPrecondition,
			"this layaway plan is no longer taking payments")
	}
	if order.LayawayStatus == models.LayawayAwaitingDeposit && depositWindowClosing(order, time.Now()) {
		// A page opened now could still take money after billing voids the
		// plan.
		return 0, nil, connect.NewError(connect.CodeFailedPrecondition,
			"the time to pay this layaway deposit is almost over; please place the order again")
	}
	balance := min(order.LayawayBalanceNanos, order.BalanceNanos())
	if balance <= 0 {
		return 0, nil, connect.NewError(connect.CodeFailedPrecondition, "this layaway plan is paid in full")
	}
	minimum := min(max(order.LayawayNextMinimumNanos, nanosPerCent), balance)
	bounds := &amountBounds{min: minimum, max: balance}
	if requested == nil || (requested.GetUnits() == 0 && requested.GetNanos() == 0) {
		return minimum, bounds, nil
	}
	if !strings.EqualFold(requested.GetCurrencyCode(), order.TotalCurrency) {
		return 0, nil, connect.NewError(connect.CodeInvalidArgument,
			fmt.Sprintf("amount must be in %s", order.TotalCurrency))
	}
	units, nanos := models.RoundToCents(requested.GetUnits(), requested.GetNanos())
	amount := models.MoneyNanos(units, nanos)
	if amount < minimum || amount > balance {
		return 0, nil, connect.NewError(connect.CodeInvalidArgument,
			fmt.Sprintf("pay between %s and %s %s now",
				formatMoneyNanos(minimum), formatMoneyNanos(balance), order.TotalCurrency))
	}
	return amount, bounds, nil
}

// depositWindowClosing reports whether less than a checkout session's
// life is left of the plan's deposit window, counted from the plan's start.
func depositWindowClosing(order *models.Order, now time.Time) bool {
	if order.LayawayTerms == nil || order.LayawayTerms.DepositWindowHours <= 0 {
		return false
	}
	start := order.CreatedAt
	if plan := order.LayawayPlan; plan != nil && plan.StartedAt != nil {
		start = *plan.StartedAt
	} else if plan != nil && len(plan.Schedule) > 0 {
		start = plan.Schedule[0].DueAt
	}
	deadline := start.Add(time.Duration(order.LayawayTerms.DepositWindowHours) * time.Hour)
	return deadline.Sub(now) < sessionTTL
}

// makeVariable lets the buyer choose what to pay of a layaway plan on the
// checkout page, between bounds, and shows them the plan.
func makeVariable(
	req *checkoutv1.CreateCheckoutSessionRequest,
	order *models.Order,
	amount int64,
	bounds amountBounds,
) {
	req.SetAmountOption(checkoutv1.AmountOption_AMOUNT_OPTION_VARIABLE)
	req.SetAmount(models.MoneyFromNanos(order.TotalCurrency, amount))
	req.SetAmountMin(models.MoneyFromNanos(order.TotalCurrency, bounds.min))
	req.SetAmountMax(models.MoneyFromNanos(order.TotalCurrency, bounds.max))
	req.SetDescription(truncateRunes(fmt.Sprintf("Layaway instalment towards %s %s for order %s",
		order.TotalCurrency, formatMoneyNanos(order.TotalNanosValue()), order.OrderNumber), sessionDescriptionMaxLen))
	if progress := instalmentProgress(order); progress != nil {
		req.SetProgress(progress)
	}
}

// readLayaway reads the order's plan from billing onto order and stores
// it. It reports false when billing could not be read.
func (pb *paymentBusiness) readLayaway(ctx context.Context, order *models.Order) bool {
	if pb.billing == nil {
		return false
	}
	invoice, err := pb.billing.LayawayInvoice(ctx, order)
	if err != nil || invoice.GetLayaway() == nil {
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).
			Warn("layaway: could not read the plan from billing")
		return false
	}
	previous := order.LayawayStatus
	if previous == models.LayawayCompleted && models.LayawayClosed(int32(invoice.GetLayaway().GetStatus())) {
		util.Log(ctx).WithField("order_id", order.GetID()).
			Error("layaway: billing ended a plan commerce saw paid in full")
		if flagErr := pb.orderRepo.FlagPaymentReview(ctx, order.GetID(),
			"billing ended a layaway plan commerce saw paid in full"); flagErr != nil {
			util.Log(ctx).
				WithError(flagErr).
				WithField("order_id", order.GetID()).
				Warn("layaway: could not flag the order")
		}
	}
	applyLayawayPlan(order, invoice.GetLayaway())
	if _, saveErr := pb.orderRepo.SaveLayawayPlan(ctx, order, previous); saveErr != nil {
		util.Log(ctx).WithError(saveErr).WithField("order_id", order.GetID()).
			Warn("layaway: could not store the plan")
	}
	return true
}

// refreshLayaway brings commerce's copy of a plan up to date after a
// payment, best effort: the reconcile sweep reads it again later.
func (pb *paymentBusiness) refreshLayaway(ctx context.Context, order *models.Order) {
	stored, err := pb.orderRepo.GetWithLines(ctx, order.GetID())
	if err != nil {
		return
	}
	if pb.readLayaway(ctx, stored) {
		*order = *stored
	}
}

// --- ending a plan ---

// cancelLayawayOrder cancels a layaway order that has not completed: billing
// ends the plan first (for the buyer or staff), then commerce ends the
// order as billing reports it.
func (pb *paymentBusiness) cancelLayawayOrder(
	ctx context.Context,
	order *models.Order,
	reason string,
	staff bool,
) (*commercev1.Order, error) {
	if pb.billing == nil {
		return nil, layawayUnavailable()
	}
	// A payment that just completed counts towards what is refunded.
	order, err := pb.settleBeforeCancel(ctx, order)
	if err != nil {
		return nil, err
	}
	if order.LayawayStatus == models.LayawayCompleted {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			"the layaway plan has just been paid in full; ask the shop to cancel the order")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = cancelReasonLayawayCancelled
	}

	status := models.LayawayCancelled
	invoice, err := pb.billing.CancelLayaway(ctx, order, staff, reason)
	switch {
	case err == nil && invoice.GetLayaway() != nil:
		previous := order.LayawayStatus
		applyLayawayPlan(order, invoice.GetLayaway())
		if _, saveErr := pb.orderRepo.SaveLayawayPlan(ctx, order, previous); saveErr != nil {
			util.Log(ctx).
				WithError(saveErr).
				WithField("order_id", order.GetID()).
				Warn("layaway: could not store the plan")
		}
		if models.LayawayEnded(order.LayawayStatus) {
			status = order.LayawayStatus
		}
	case err == nil:
		util.Log(ctx).
			WithField("order_id", order.GetID()).
			Warn("layaway: billing cancelled a plan it returned no plan for")
	case order.AmountPaidNanos == 0 && !transientBillingError(err):
		// Nothing was paid: billing voids the plan when its deposit window
		// ends, and commerce takes no payment on a cancelled order.
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).
			Info("layaway: billing did not cancel an unpaid plan; it lapses")
	case transientBillingError(err):
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).Warn("layaway: could not cancel the plan")
		return nil, connect.NewError(connect.CodeUnavailable,
			"the layaway plan could not be cancelled just now; please try again")
	case pb.readLayaway(ctx, order) && models.LayawayClosed(order.LayawayStatus):
		// Billing ended the plan already (a retry after a lost answer, or a
		// forfeit): commerce ends the order as billing has it.
		status = order.LayawayStatus
	case connect.CodeOf(err) == connect.CodePermissionDenied && !staff:
		return nil, connect.NewError(connect.CodePermissionDenied,
			"this shop does not let buyers cancel layaway plans; please contact the shop")
	case connect.CodeOf(err) == connect.CodeUnimplemented:
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).Error("layaway: billing cannot cancel plans")
		return nil, connect.NewError(connect.CodeUnimplemented,
			"layaway plans cannot be cancelled online yet; please contact the shop")
	case connect.CodeOf(err) == connect.CodeFailedPrecondition:
		return nil, connect.NewError(connect.CodeFailedPrecondition, messageOf(err))
	default:
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).Error("layaway: billing refused the cancel")
		return nil, connect.NewError(connect.CodeUnavailable,
			"the layaway plan could not be cancelled just now; please try again")
	}

	shop, err := pb.shopRepo.GetByID(ctx, order.ShopID)
	if err != nil {
		return nil, data.ErrorConvertToAPI(err)
	}
	if err = pb.endLayaway(ctx, shop, order, status, reason, time.Now()); err != nil {
		return nil, err
	}
	return pb.refresh(ctx, order.GetID())
}

// endLayaway ends the order of a plan billing cancelled or forfeited: the
// stock goes back, the cancellation fee becomes the shop's sale and the
// rest of what was paid is paid back to the buyer through the payment
// service (billing gets a REFUND credit note once it is). Every step is
// keyed on the order, so running it again changes nothing.
func (pb *paymentBusiness) endLayaway(
	ctx context.Context,
	shop *models.Shop,
	order *models.Order,
	status int32,
	reason string,
	now time.Time,
) error {
	fee := order.LayawayFeeNanos
	cancelled, plan, err := pb.orderRepo.Cancel(ctx, order.GetID(), now,
		func(current *models.Order, salePaid int64) (*repository.CancelPlan, error) {
			if current.Status == int32(commercev1.OrderStatus_ORDER_STATUS_CANCELLED) {
				return nil, nil //nolint:nilnil // already ended
			}
			if err := cancellable(current); err != nil {
				return nil, err
			}
			kept := min(max(fee, 0), salePaid)
			if status == models.LayawayLapsed {
				kept = 0 // a plan that never started keeps nothing
			}
			// Once commerce saw the plan complete, the whole order was a sale:
			// what goes back reverses it, and the recognition stands.
			recognised := current.LayawayStatus == models.LayawayCompleted || current.LayawayLedgerTxn != "" ||
				(current.LayawayRecogniseAt != nil && current.LayawayRecogniseNanos == current.TotalNanosValue())
			decided := &repository.CancelPlan{
				Reason:                reason,
				LayawayStatus:         status,
				LayawayRecognise:      !recognised,
				LayawayRecogniseNanos: kept,
				Events: []*models.OrderEvent{
					newOrderEvent(shop, current, commercev1.OrderEventType_ORDER_EVENT_TYPE_CANCELLED, 0),
				},
			}
			if owed := salePaid - kept; owed > 0 {
				decided.PaymentStatus = int32(commercev1.PaymentStatus_PAYMENT_STATUS_REFUND_PENDING)
				decided.Refund = &models.OrderRefund{
					Reference:    models.RefundReferencePrefix + current.GetID() + layawayRefundSuffix,
					Currency:     current.TotalCurrency,
					AmountNanos:  owed,
					HeldDeposit:  !recognised,
					ReversesSale: recognised,
				}
			}
			return decided, nil
		})
	if err != nil {
		return data.ErrorConvertToAPI(err)
	}
	if plan == nil {
		return nil
	}
	cancelled.LayawayPlan, cancelled.LayawayFeeNanos = order.LayawayPlan, fee
	cancelled.LayawayRefundDueNanos = 0
	if plan.Refund != nil {
		cancelled.LayawayRefundDueNanos = plan.Refund.AmountNanos
	}
	pb.notifier.LayawayEnded(ctx, shop, cancelled, reason)
	if pb.events != nil {
		pb.events.Publish(ctx, shop, cancelled, nil, plan.Events)
	}
	if plan.Refund != nil {
		pb.sendOrderRefunds(ctx, order.GetID())
	}
	if pb.billing != nil {
		pb.billing.Sync(ctx, order.GetID())
	}
	return nil
}

// isPolicyRefusal says whether billing refused a plan because of the
// seller's limits, with a message fit for the buyer; anything else is
// billing's own business and shown as unavailable.
func isPolicyRefusal(err error) bool {
	switch connect.CodeOf(err) { //nolint:exhaustive // the rest are not about the plan
	case connect.CodeInvalidArgument, connect.CodeFailedPrecondition, connect.CodeOutOfRange:
		return true
	default:
		return false
	}
}

// transientBillingError says whether a billing failure is an outage worth
// retrying rather than an answer to show the caller (a refusal, or a
// permission the buyer does not have, such as cancelling when the seller
// does not let customers cancel).
func transientBillingError(err error) bool {
	var connectErr *connect.Error
	if !errors.As(err, &connectErr) {
		return true
	}
	switch connectErr.Code() { //nolint:exhaustive // the rest are answers
	case connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeUnknown, connect.CodeInternal,
		connect.CodeAborted, connect.CodeResourceExhausted, connect.CodeCanceled, connect.CodeUnauthenticated:
		return true
	default:
		return false
	}
}

// --- the reconcile sweep ---

// reconcileLayaways reads the plans due a look from billing and acts on
// what changed. It returns how many could not be read.
func (pb *paymentBusiness) reconcileLayaways(ctx context.Context, shopID string, now time.Time, limit int) int32 {
	if pb.billing == nil {
		return 0
	}
	due, err := pb.orderRepo.ListLayawayDue(ctx, shopID, now, limit)
	if err != nil {
		util.Log(ctx).WithError(err).Warn("reconcile: could not list layaway plans")
		return 1
	}
	var failed int32
	for _, order := range due {
		if ctx.Err() != nil {
			return failed
		}
		if !pb.reconcileLayaway(ctx, order, now) {
			failed++
		}
	}
	return failed
}

func (pb *paymentBusiness) reconcileLayaway(ctx context.Context, order *models.Order, now time.Time) bool {
	log := util.Log(ctx).WithField("order_id", order.GetID())
	next := now.Add(layawayCheckInterval)
	invoice, err := pb.billing.LayawayInvoice(ctx, order)
	if err != nil || invoice.GetLayaway() == nil {
		log.WithError(err).Warn("reconcile: could not read the layaway plan")
		if deferErr := pb.orderRepo.DeferLayawayCheck(ctx, order.GetID(), next); deferErr != nil {
			log.WithError(deferErr).Warn("reconcile: could not back off the layaway plan")
		}
		return false
	}
	previous := order.LayawayStatus
	applyLayawayPlan(order, invoice.GetLayaway())
	order.LayawayCheckAt = &next
	changed, err := pb.orderRepo.SaveLayawayPlan(ctx, order, previous)
	if err != nil {
		log.WithError(err).Warn("reconcile: could not store the layaway plan")
		return false
	}
	shop, err := pb.shopRepo.GetByID(ctx, order.ShopID)
	if err != nil {
		log.WithError(err).Warn("reconcile: could not load shop")
		return false
	}

	switch {
	case models.LayawayEnded(order.LayawayStatus) ||
		(order.LayawayStatus == models.LayawayLapsed && order.AmountPaidNanos > 0):
		// A lapse after commerce took the deposit (billing's window closed
		// before it heard of the payment) is ended like a cancel, with
		// everything paid back.
		reason := cancelReasonLayawayCancelled
		switch order.LayawayStatus {
		case models.LayawayForfeited:
			reason = cancelReasonLayawayForfeited
		case models.LayawayLapsed:
			reason = cancelReasonLayawayLapsed
		}
		if endErr := pb.endLayaway(ctx, shop, order, order.LayawayStatus, reason, now); endErr != nil {
			log.WithError(endErr).Warn("reconcile: could not end the layaway order")
			return false
		}
	case changed && order.LayawayStatus == models.LayawayOverdue && previous != models.LayawayOverdue:
		pb.notifier.LayawayMissed(ctx, shop, order)
	case order.LayawayStatus == models.LayawayActive:
		pb.remindLayaway(ctx, shop, order, now)
	}
	return true
}

// remindLayaway reminds the buyer once of a payment falling due soon.
func (pb *paymentBusiness) remindLayaway(ctx context.Context, shop *models.Shop, order *models.Order, now time.Time) {
	due := order.LayawayNextDueAt
	if due == nil || due.Sub(now) > layawayReminderLead || order.LayawayNextMinimumNanos <= 0 {
		return
	}
	if order.LayawayRemindedFor != nil && order.LayawayRemindedFor.Equal(*due) {
		return
	}
	marked, err := pb.orderRepo.MarkLayawayReminded(ctx, order.GetID(), *due)
	if err != nil {
		util.Log(ctx).WithError(err).WithField("order_id", order.GetID()).Warn("reconcile: could not record reminder")
		return
	}
	if marked {
		pb.notifier.LayawayReminder(ctx, shop, order)
	}
}
