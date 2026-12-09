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
	"net/url"
	"regexp"

	"connectrpc.com/connect/v2"
	"github.com/pitabwire/util"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// Shopper-facing messages for a buyer's layaway order.
const (
	msgOrderNotFound   = "We could not find this order. Use the link from your latest payment."
	msgNotOnLayaway    = "This order is not on layaway."
	msgPlanNotRunning  = "This layaway plan is no longer taking payments."
	msgBuyerNoCancel   = "This shop does not let buyers cancel layaway plans. Please contact the shop."
	msgNothingToPay    = "Nothing is left to pay on this plan."
	buyerCancelReason  = "Cancelled by the buyer from the order page"
	storefrontOrderTag = "order:"
)

// storefrontRefPattern is the shape of a checkout session ref.
var storefrontRefPattern = regexp.MustCompile(`^[0-9A-Za-z_-]{3,64}$`)

// StorefrontQuote asks what layaway plan a guest's choice of items would
// get. Frequency and instalments are both given or both left empty (the
// shop's default plan).
type StorefrontQuote struct {
	Quantities         map[string]int64
	LayawayFrequency   string
	LayawayInstalments string
	// Deposit is the deposit the guest would pay now; empty is the minimum.
	Deposit string
}

// QuoteLayaway previews the layaway plan quote's items would get from the
// public shop with slug. It creates nothing. Every failure is a
// *StorefrontError; an unavailable plan is an answer, not a failure.
func (sb *storefrontBusiness) QuoteLayaway(
	ctx context.Context,
	slug string,
	quote StorefrontQuote,
) (*commercev1.QuoteOrderLayawayResponse, error) {
	lines, err := storefrontLines(quote.Quantities)
	if err != nil {
		return nil, shopperError(connect.CodeInvalidArgument, sentence(messageOf(err)))
	}
	ctx, shop, err := sb.openShop(ctx, slug, "")
	if err != nil {
		return nil, shopperError(connect.CodeNotFound, msgShopNotFound)
	}
	deposit, err := parseStorefrontAmount(shop.Currency, quote.Deposit)
	if err != nil {
		return nil, shopperError(connect.CodeInvalidArgument, sentence(messageOf(err)))
	}
	var choice *commercev1.LayawayChoice
	if (quote.LayawayFrequency == "") != (quote.LayawayInstalments == "") {
		return nil, shopperError(connect.CodeInvalidArgument, "Choose how often to pay and how many payments.")
	}
	if quote.LayawayFrequency != "" {
		choice, err = storefrontLayaway(StorefrontOrder{
			LayawayFrequency: quote.LayawayFrequency, LayawayInstalments: quote.LayawayInstalments,
		}, deposit)
		if err != nil {
			return nil, shopperError(connect.CodeInvalidArgument, sentence(messageOf(err)))
		}
	}
	resp, err := sb.orders.QuoteOrderLayaway(ctx, &commercev1.QuoteOrderLayawayRequest{
		ShopId: shop.GetID(), Lines: lines, Choice: choice,
	})
	if err != nil {
		return nil, orderFailure(ctx, shop.GetID(), err)
	}
	return resp, nil
}

// BuyerOrder opens a guest's order from the shop with slug. sessionRef, one
// of the order's checkout sessions, is the capability: the buyer has it
// from the link hosted checkout sent them back with. A payment that has
// just completed is applied first, so the page shows it.
func (sb *storefrontBusiness) BuyerOrder(
	ctx context.Context,
	slug, orderID, sessionRef string,
) (*commercev1.Order, error) {
	ctx, shop, err := sb.openShop(ctx, slug, "")
	if err != nil {
		return nil, shopperError(connect.CodeNotFound, msgShopNotFound)
	}
	if !storefrontIDPattern.MatchString(orderID) || !storefrontRefPattern.MatchString(sessionRef) {
		return nil, shopperError(connect.CodeNotFound, msgOrderNotFound)
	}
	result, err := sb.payments.HandlePaymentReturn(ctx, orderID, sessionRef)
	switch code := connect.CodeOf(err); {
	case err == nil:
	case code == connect.CodeNotFound, code == connect.CodeInvalidArgument, code == connect.CodePermissionDenied:
		return nil, shopperError(connect.CodeNotFound, msgOrderNotFound)
	case code == connect.CodeUnimplemented:
		return nil, shopperError(code, msgNotTakingOrders)
	default:
		util.Log(ctx).WithError(err).WithField("order_id", orderID).Warn("storefront order page failed")
		return nil, shopperError(connect.CodeUnavailable, msgUnavailable)
	}
	if result.Order.GetShopId() != shop.GetID() {
		return nil, shopperError(connect.CodeNotFound, msgOrderNotFound)
	}
	return result.Order, nil
}

// PayNextInstalment starts hosted checkout for the next instalment of a
// guest's layaway order and returns the page to send them to. The buyer
// may still pay more there, up to the balance.
func (sb *storefrontBusiness) PayNextInstalment(
	ctx context.Context,
	slug, orderID, sessionRef, visitor string,
) (string, error) {
	order, err := sb.BuyerOrder(ctx, slug, orderID, sessionRef)
	if err != nil {
		return "", err
	}
	plan := order.GetLayaway()
	switch {
	case plan == nil:
		return "", shopperError(connect.CodeFailedPrecondition, msgNotOnLayaway)
	case !layawayTakesPayments(plan.GetStatus()):
		return "", shopperError(connect.CodeFailedPrecondition, msgPlanNotRunning)
	case moneyNanos(plan.GetBalance()) <= 0:
		return "", shopperError(connect.CodeFailedPrecondition, msgNothingToPay)
	}
	ctx, shop, err := sb.openShop(ctx, slug, order.GetProfileId())
	if err != nil {
		return "", shopperError(connect.CodeNotFound, msgShopNotFound)
	}
	if err = sb.admit(
		ctx,
		shop.GetID(),
		StorefrontOrder{Visitor: visitor, Contact: storefrontOrderTag + orderID},
	); err != nil {
		return "", err
	}
	req := &commercev1.CheckoutOrderRequest{OrderId: orderID, ReturnUrl: StorefrontURL(sb.baseURL, shop.Slug)}
	if next := plan.GetNextMinimum(); moneyNanos(next) > 0 && moneyNanos(next) < moneyNanos(plan.GetBalance()) {
		req.Amount = next
	}
	result, err := sb.payments.CheckoutOrder(ctx, req)
	if err != nil {
		return "", paymentFailure(ctx, orderID, err)
	}
	target, err := url.Parse(result.Order.GetCheckoutUrl())
	if err != nil || target.Host == "" || !securePaymentPage(target) {
		return "", shopperError(connect.CodeFailedPrecondition, msgNoPaymentPage)
	}
	return target.String(), nil
}

// CancelLayaway cancels a guest's layaway plan for them, when the shop
// lets buyers cancel. What was paid, less any cancellation fee, is paid
// back to them.
func (sb *storefrontBusiness) CancelLayaway(
	ctx context.Context,
	slug, orderID, sessionRef, visitor string,
) (*commercev1.Order, error) {
	order, err := sb.BuyerOrder(ctx, slug, orderID, sessionRef)
	if err != nil {
		return nil, err
	}
	plan := order.GetLayaway()
	switch {
	case plan == nil:
		return nil, shopperError(connect.CodeFailedPrecondition, msgNotOnLayaway)
	case !layawayTakesPayments(plan.GetStatus()):
		return nil, shopperError(connect.CodeFailedPrecondition, msgPlanNotRunning)
	case !plan.GetCustomerCanCancel():
		return nil, shopperError(connect.CodePermissionDenied, msgBuyerNoCancel)
	}
	ctx, shop, err := sb.openShop(ctx, slug, order.GetProfileId())
	if err != nil {
		return nil, shopperError(connect.CodeNotFound, msgShopNotFound)
	}
	if err = sb.admit(
		ctx,
		shop.GetID(),
		StorefrontOrder{Visitor: visitor, Contact: storefrontOrderTag + orderID},
	); err != nil {
		return nil, err
	}
	cancelled, err := sb.payments.CancelOrder(ctx, orderID, buyerCancelReason, false)
	if err != nil {
		var connectErr *connect.Error
		switch code := connect.CodeOf(err); {
		case code == connect.CodePermissionDenied:
			return nil, shopperError(code, msgBuyerNoCancel)
		case code == connect.CodeFailedPrecondition && errors.As(err, &connectErr):
			return nil, shopperError(code, sentence(connectErr.Message()))
		default:
			util.Log(ctx).WithError(err).WithField("order_id", orderID).Warn("storefront layaway cancel failed")
			return nil, shopperError(connect.CodeUnavailable,
				"We could not cancel your plan just now. Please try again in a moment.")
		}
	}
	return cancelled, nil
}

// layawayTakesPayments reports whether a plan in status may still be paid
// or cancelled by the buyer.
func layawayTakesPayments(status commercev1.LayawayStatus) bool {
	switch status { //nolint:exhaustive // every other status has ended
	case commercev1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT,
		commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE,
		commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE:
		return true
	default:
		return false
	}
}
