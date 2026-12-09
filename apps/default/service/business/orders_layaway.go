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
	"slices"
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3/data"
	"github.com/pitabwire/util"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// placeLayaway makes order a layaway order: it checks the choice against
// the lines' merged offer, holds the order to the layaway policy and has
// billing create the plan, synchronously. This is the one order flow that
// waits on billing (a plan cannot be shown or enforced without its
// schedule); when billing cannot take it the order is refused before
// anything is stored or reserved.
func (ob *orderBusiness) placeLayaway(
	ctx context.Context,
	shop *models.Shop,
	order *models.Order,
	lines []*models.OrderLine,
	choice *commercev1.LayawayChoice,
) error {
	policy := order.PaymentPolicy
	var offer *models.LayawayOffer
	if policy != nil {
		offer = policy.Layaway
	}
	if err := checkLayawayChoice(choice, offer); err != nil {
		return err
	}
	deposit, err := layawayDeposit(choice, policy, order.TotalCurrency, order.TotalNanosValue())
	if err != nil {
		return err
	}
	if ob.billing == nil {
		return layawayUnavailable()
	}

	now := time.Now()
	due := now.Add(ob.policy.PaymentWindow)
	order.Layaway = true
	order.PaymentPolicy = layawaySnapshot(policy)
	order.Status = int32(commercev1.OrderStatus_ORDER_STATUS_PENDING_PAYMENT)
	order.PaymentDueAt = &due
	order.LayawayStatus = models.LayawayAwaitingDeposit
	order.LayawayTerms = &models.LayawayTerms{
		Frequency:          int32(choice.GetFrequency()),
		Instalments:        choice.GetInstalments(),
		DepositNanos:       deposit,
		Flexible:           choice.GetFlexible(),
		DepositWindowHours: depositWindowHours(ob.policy.PaymentWindow),
	}
	// The id and tenancy the order will be stored under name the invoice.
	order.GenID(ctx)
	order.Lines = lines

	billingPolicy, err := ob.billing.LayawayPolicy(ctx, shop)
	if err != nil {
		util.Log(ctx).WithError(err).WithField("shop_id", shop.GetID()).
			Warn("layaway: could not read the seller's policy")
		return layawayUnavailable()
	}
	if !billingPolicy.GetEnabled() {
		return layawayRefused(connect.CodeFailedPrecondition, "this shop does not offer layaway just now")
	}

	invoice, err := ob.billing.CreateLayawayInvoice(ctx, order)
	switch {
	case err != nil && billingRetryable(err):
		util.Log(ctx).
			WithError(err).
			WithField("shop_id", shop.GetID()).
			Warn("layaway: billing could not create the plan")
		return layawayUnavailable()
	case err != nil && isPolicyRefusal(err):
		// Billing refused the plan itself; its message names the limit.
		return layawayRefused(connect.CodeOf(err), messageOf(err))
	case err != nil:
		util.Log(ctx).WithError(err).WithField("shop_id", shop.GetID()).Error("layaway: billing refused the plan")
		return layawayUnavailable()
	case invoice.GetLayaway() == nil || len(invoice.GetLayaway().GetSchedule()) == 0:
		util.Log(ctx).WithField("invoice_id", invoice.GetId()).
			Error("layaway: billing issued the invoice without a plan; it is not used")
		return layawayUnavailable()
	}

	order.BillingInvoiceID = invoice.GetId()
	order.BillingInvoiceURL = invoice.GetHostedUrl()
	order.BillingDirty = false
	snapshotLayawayPolicy(order, billingPolicy)
	applyLayawayPlan(order, invoice.GetLayaway())
	check := now.Add(layawayCheckInterval)
	order.LayawayCheckAt = &check
	return nil
}

// notStored reports whether a create error means the order was certainly
// not stored. Anything else (a commit whose answer was lost) may have
// stored it, so its plan is left alone: unpaid, it lapses anyway.
func notStored(err error) bool {
	return errors.Is(err, repository.ErrInsufficientStock) || errors.Is(err, repository.ErrCartNotConvertible) ||
		errors.Is(err, repository.ErrGuestHoldLimit) || data.ErrorIsDuplicateKey(err)
}

// abandonLayaway cancels the plan billing created for an order that was
// then not stored (out of stock, or a concurrent duplicate won), best
// effort: nothing was paid, so a plan left behind lapses at the end of its
// deposit window anyway.
func (ob *orderBusiness) abandonLayaway(ctx context.Context, order *models.Order, cause error) {
	log := util.Log(ctx).WithError(cause).WithField("order_id", order.GetID()).
		WithField("invoice_id", order.BillingInvoiceID)
	if _, err := ob.billing.CancelLayaway(ctx, order, true, "order not placed"); err != nil {
		log.WithField("cancel_error", err.Error()).
			Warn("layaway order not stored and its plan not cancelled; it lapses unpaid")
		return
	}
	log.Info("layaway order not stored; its plan was cancelled")
}

func (ob *orderBusiness) layawayTotals(
	ctx context.Context,
	shopID string,
	filter repository.OrderStatusFilter,
) (*commercev1.LayawayTotals, error) {
	totals, err := ob.orderRepo.SumLayaway(ctx, shopID, filter)
	if err != nil {
		return nil, data.ErrorConvertToAPI(err)
	}
	currency := ""
	if shop, shopErr := ob.shopRepo.GetByID(ctx, shopID); shopErr == nil {
		currency = shop.Currency
	}
	return &commercev1.LayawayTotals{
		DepositsHeld:       models.MoneyFromNanos(currency, totals.DepositsHeldNanos),
		BalanceOutstanding: models.MoneyFromNanos(currency, totals.BalanceOutstandingNanos),
		RefundPending:      models.MoneyFromNanos(currency, totals.RefundPendingNanos),
		Plans:              int32(totals.Plans),   //nolint:gosec // a shop's plans
		Overdue:            int32(totals.Overdue), //nolint:gosec // a shop's plans
	}, nil
}

// --- quote ---

func (ob *orderBusiness) QuoteOrderLayaway(
	ctx context.Context,
	req *commercev1.QuoteOrderLayawayRequest,
) (*commercev1.QuoteOrderLayawayResponse, error) {
	shop, err := ob.shopRepo.GetByID(ctx, req.GetShopId())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, "shop not found")
	}
	if shop.Status != int32(commercev1.ShopStatus_SHOP_STATUS_ACTIVE) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, "shop is not active")
	}
	lines, customer, err := ob.quoteLines(ctx, req)
	if err != nil {
		return nil, err
	}
	_, policies, currency, units, nanos, err := ob.buildOrderLines(ctx, shop.GetID(), customer, lines)
	if err != nil {
		return nil, err
	}
	total := models.MoneyNanos(units, nanos)
	policy := orderPolicy(shop, policies)

	resp := &commercev1.QuoteOrderLayawayResponse{}
	unavailable := func(why commercev1.LayawayQuoteUnavailable, reason string) *commercev1.QuoteOrderLayawayResponse {
		resp.Available = false
		resp.Unavailable = why
		resp.Reason = sentence(reason)
		return resp
	}
	if policy == nil || policy.Layaway == nil {
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_NOT_OFFERED,
			"layaway is not offered for these items"), nil
	}
	if ob.billing == nil {
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_BILLING_UNAVAILABLE,
			MsgLayawayUnavailable), nil
	}
	billingPolicy, err := ob.billing.LayawayPolicy(ctx, shop)
	if err != nil {
		util.Log(ctx).WithError(err).WithField("shop_id", shop.GetID()).Warn("layaway quote: could not read the policy")
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_BILLING_UNAVAILABLE,
			MsgLayawayUnavailable), nil
	}
	if !billingPolicy.GetEnabled() {
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_SELLER_DISABLED,
			"this shop does not offer layaway just now"), nil
	}

	return ob.quotePlan(ctx, shop, policy, billingPolicy, currency, total, req.GetChoice(), resp), nil
}

// quotePlan quotes the plan the choice (or the default plan) gets within
// the seller's billing policy.
func (ob *orderBusiness) quotePlan(
	ctx context.Context,
	shop *models.Shop,
	policy *models.PaymentPolicy,
	billingPolicy *billingv1.LayawayPolicy,
	currency string,
	total int64,
	choice *commercev1.LayawayChoice,
	resp *commercev1.QuoteOrderLayawayResponse,
) *commercev1.QuoteOrderLayawayResponse {
	unavailable := func(why commercev1.LayawayQuoteUnavailable, reason string) *commercev1.QuoteOrderLayawayResponse {
		resp.Available = false
		resp.Unavailable = why
		resp.Reason = sentence(reason)
		return resp
	}
	offer := resolvedOffer(policy.Layaway, billingPolicy)
	resp.Offer = offer.ToAPI()
	resp.MinDepositPercent = max(policy.MinDepositPercent, billingPolicy.GetMinDepositPercent())
	resp.MaxTermDays = billingPolicy.GetMaxTermDays()
	if len(offer.Frequencies) == 0 || len(offer.InstalmentOptions) == 0 {
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_NOT_OFFERED,
			"the plans these items offer are outside the shop's layaway limits")
	}

	if choice == nil {
		choice = &commercev1.LayawayChoice{
			Frequency:   commercev1.LayawayFrequency(offer.Frequencies[0]),
			Instalments: offer.InstalmentOptions[0],
		}
	}
	if err := checkLayawayChoice(choice, offer); err != nil {
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_CHOICE_NOT_ALLOWED,
			messageOf(err))
	}
	deposit, err := layawayDeposit(choice, policy, currency, total)
	if err != nil {
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_CHOICE_NOT_ALLOWED,
			messageOf(err))
	}
	terms := billingv1.LayawayTerms_builder{
		Frequency:   billingv1.LayawayFrequency(choice.GetFrequency()),
		Instalments: choice.GetInstalments(),
		Flexible:    choice.GetFlexible(),
	}
	if deposit > 0 {
		terms.Deposit = models.MoneyFromNanos(currency, deposit)
	}
	quote, err := ob.billing.QuoteLayaway(ctx, shop, models.MoneyFromNanos(currency, total), terms.Build())
	switch {
	case err != nil && !isPolicyRefusal(err):
		util.Log(ctx).WithError(err).WithField("shop_id", shop.GetID()).Warn("layaway quote: billing unavailable")
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_BILLING_UNAVAILABLE,
			MsgLayawayUnavailable)
	case err != nil:
		return unavailable(commercev1.LayawayQuoteUnavailable_LAYAWAY_QUOTE_UNAVAILABLE_CHOICE_NOT_ALLOWED,
			messageOf(err))
	}

	resp.Available = true
	resp.Plan = layawayQuote(quote.GetData(), billingPolicy, currency, total, choice)
	return resp
}

// quoteLines are the lines to quote and whom to price them for: the cart's
// buyer, or list prices for lines given directly.
func (ob *orderBusiness) quoteLines(
	ctx context.Context,
	req *commercev1.QuoteOrderLayawayRequest,
) ([]*commercev1.CreateOrderLine, string, error) {
	if req.GetCartId() == "" {
		if len(req.GetLines()) == 0 {
			return nil, "", connect.NewError(connect.CodeInvalidArgument, "give a cart or lines to quote")
		}
		return req.GetLines(), "", nil
	}
	cart, err := ob.cartRepo.GetWithLines(ctx, req.GetCartId())
	if err != nil {
		return nil, "", data.ErrorConvertToAPI(err)
	}
	if cart.ShopID != req.GetShopId() {
		return nil, "", connect.NewError(connect.CodeInvalidArgument, "the cart belongs to another shop")
	}
	if cart.Status != int32(commercev1.CartStatus_CART_STATUS_ACTIVE) {
		return nil, "", connect.NewError(connect.CodeFailedPrecondition, "cart is not active")
	}
	if len(cart.Lines) == 0 {
		return nil, "", connect.NewError(connect.CodeInvalidArgument, "cart has no items")
	}
	lines := make([]*commercev1.CreateOrderLine, 0, len(cart.Lines))
	for _, line := range cart.Lines {
		lines = append(lines, &commercev1.CreateOrderLine{VariantId: line.ProductVariantID, Quantity: line.Quantity})
	}
	return lines, cart.ProfileID, nil
}

// resolvedOffer is the lines' offer within the seller's billing policy,
// with empty lists replaced by what the policy allows.
func resolvedOffer(offer *models.LayawayOffer, policy *billingv1.LayawayPolicy) *models.LayawayOffer {
	allowed := allLayawayFrequencies()
	if len(policy.GetFrequencies()) > 0 {
		allowed = nil
		for _, f := range policy.GetFrequencies() {
			allowed = append(allowed, int32(f))
		}
	}
	frequencies := allowed
	if len(offer.Frequencies) > 0 {
		frequencies = nil
		for _, f := range offer.Frequencies {
			if slices.Contains(allowed, f) {
				frequencies = append(frequencies, f)
			}
		}
	}
	maxN := policy.GetMaxInstalments()
	if maxN <= 0 {
		maxN = defaultLayawayMaxInstalments
	}
	var options []int32
	if len(offer.InstalmentOptions) > 0 {
		for _, n := range offer.InstalmentOptions {
			if n <= maxN {
				options = append(options, n)
			}
		}
	} else {
		for n := int32(layawayMinInstalments); n <= maxN; n++ {
			options = append(options, n)
		}
	}
	slices.Sort(frequencies)
	return &models.LayawayOffer{
		Enabled:           true,
		Frequencies:       frequencies,
		InstalmentOptions: options,
		AllowFlexible:     offer.AllowFlexible && policy.GetFlexible(),
	}
}

func layawayQuote(
	plan *billingv1.LayawayPlan,
	policy *billingv1.LayawayPolicy,
	currency string,
	total int64,
	choice *commercev1.LayawayChoice,
) *commercev1.LayawayQuote {
	quote := &commercev1.LayawayQuote{
		Frequency:              choice.GetFrequency(),
		Instalments:            choice.GetInstalments(),
		Flexible:               choice.GetFlexible(),
		Total:                  models.MoneyFromNanos(currency, total),
		MinPayment:             plan.GetMinPayment(),
		GraceDays:              plan.GetGraceDays(),
		CancellationFeePercent: policy.GetCancellationFeePercent(),
		CustomerCanCancel:      !policy.HasCustomerCancel() || policy.GetCustomerCancel(),
	}
	if quote.GetGraceDays() == 0 {
		quote.GraceDays = policy.GetGraceDays()
	}
	var last time.Time
	for _, entry := range plan.GetSchedule() {
		if entry.GetNumber() == 1 || quote.GetDeposit() == nil {
			quote.Deposit = entry.GetAmount()
		}
		quote.Schedule = append(quote.Schedule, &commercev1.OrderLayawayEntry{
			Number:     entry.GetNumber(),
			DueAt:      entry.GetDueAt(),
			Amount:     entry.GetAmount(),
			Cumulative: entry.GetCumulative(),
			Status:     commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_UPCOMING,
		})
		last = entry.GetDueAt().AsTime()
	}
	if !last.IsZero() {
		quote.ReservedUntil = timestamppb.New(last.AddDate(0, 0, int(quote.GetGraceDays())))
	}
	return quote
}
