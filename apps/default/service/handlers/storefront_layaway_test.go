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

package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/handlers"
)

func (s *stubStorefront) QuoteLayaway(
	_ context.Context,
	slug string,
	quote business.StorefrontQuote,
) (*commercev1.QuoteOrderLayawayResponse, error) {
	s.gotSlug = slug
	s.gotQuotes = append(s.gotQuotes, quote)
	return s.quote, s.quoteErr
}

func (s *stubStorefront) BuyerOrder(_ context.Context, slug, _, ref string) (*commercev1.Order, error) {
	s.gotSlug = slug
	s.gotRefs = append(s.gotRefs, ref)
	return s.order, s.orderErr
}

func (s *stubStorefront) PayNextInstalment(_ context.Context, _, _, ref, _ string) (string, error) {
	s.gotRefs = append(s.gotRefs, ref)
	return s.payTarget, s.payErr
}

func (s *stubStorefront) CancelLayaway(_ context.Context, _, _, ref, _ string) (*commercev1.Order, error) {
	s.gotRefs = append(s.gotRefs, ref)
	if s.cancelErr == nil {
		s.cancelled++
	}
	return s.order, s.cancelErr
}

func kes(units int64) *commonv1.Money { return &commonv1.Money{CurrencyCode: "KES", Units: units} }

func day(d int) *timestamppb.Timestamp {
	return timestamppb.New(time.Date(2026, time.December, d, 10, 0, 0, 0, time.UTC))
}

// workedQuote is the spec's worked plan: KES 12,000, weekly, 4 payments.
func workedQuote() *commercev1.QuoteOrderLayawayResponse {
	return &commercev1.QuoteOrderLayawayResponse{
		Available:         true,
		MinDepositPercent: 25,
		Offer: &commercev1.LayawayOffer{
			Enabled: true, InstalmentOptions: []int32{2, 3, 4},
			Frequencies: []commercev1.LayawayFrequency{
				commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY,
				commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_MONTHLY,
			},
		},
		Plan: &commercev1.LayawayQuote{
			Frequency: commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY, Instalments: 4,
			Total: kes(12000), Deposit: kes(3000), GraceDays: 7, CustomerCanCancel: true,
			ReservedUntil: timestamppb.New(time.Date(2027, time.January, 1, 10, 0, 0, 0, time.UTC)),
			Schedule: []*commercev1.OrderLayawayEntry{
				{Number: 1, DueAt: day(4), Amount: kes(3000)},
				{Number: 2, DueAt: day(11), Amount: kes(3000)},
				{Number: 3, DueAt: day(18), Amount: kes(3000)},
				{Number: 4, DueAt: day(25), Amount: kes(3000)},
			},
		},
	}
}

// workedOrder is the worked plan after its second payment: KES 6,000 of
// 12,000 paid, next KES 3,000 due 18 Dec.
func workedOrder() *commercev1.Order {
	return &commercev1.Order{
		Id:          "order-7",
		OrderNumber: "ORD-000007",
		Total:       kes(12000),
		Lines: []*commercev1.OrderLine{
			{NameSnapshot: "Sofa <3 seat>", Quantity: 1},
			{NameSnapshot: "Cushion", Quantity: 2},
		},
		Layaway: &commercev1.OrderLayaway{
			Status: commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE, Instalments: 4, InstalmentsPaid: 2,
			Paid: kes(6000), Balance: kes(6000), Total: kes(12000), NextMinimum: kes(3000), NextDueAt: day(18),
			PaidPercent: 50, CustomerCanCancel: true, CancellationFeePercent: 10,
			ReservedUntil: timestamppb.New(time.Date(2027, time.January, 1, 10, 0, 0, 0, time.UTC)),
			InvoiceUrl:    "https://pay.example/d/inv_1",
			Schedule: []*commercev1.OrderLayawayEntry{
				{
					Number: 1,
					DueAt:  day(4),
					Amount: kes(3000),
					Status: commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID,
				},
				{
					Number: 2,
					DueAt:  day(11),
					Amount: kes(3000),
					Status: commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID,
				},
				{
					Number: 3,
					DueAt:  day(18),
					Amount: kes(3000),
					Status: commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_UPCOMING,
				},
				{
					Number: 4,
					DueAt:  day(25),
					Amount: kes(3000),
					Status: commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_UPCOMING,
				},
			},
		},
	}
}

func TestLayawayQuote_AnswersWithThePlanInOneLine(t *testing.T) {
	stub := &stubStorefront{quote: workedQuote()}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(stub), httptest.NewRequest(http.MethodGet,
		"/shop/corner/layaway-quote?qty.v-small=2&frequency=weekly&instalments=4&deposit=3000", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "*", rec.Header().Get("Access-Control-Allow-Origin"))
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, "corner", stub.gotSlug)
	require.Equal(t, business.StorefrontQuote{
		Quantities:       map[string]int64{"v-small": 2},
		LayawayFrequency: "weekly", LayawayInstalments: "4", Deposit: "3000",
	}, stub.gotQuotes[0])

	var got map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, true, got["available"])
	require.Equal(t, "Deposit KES 3,000 today, then 3 × KES 3,000 weekly", got["summary"])
	require.Equal(t, "25 Dec 2026", got["reserved_until"], "the last due date")
	require.Equal(t, "KES 3,000", got["schedule"].([]any)[1].(map[string]any)["amount"])
	require.Equal(t, "11 Dec 2026", got["schedule"].([]any)[1].(map[string]any)["due"])
	offer := got["offer"].(map[string]any)
	require.Equal(t, []any{"weekly", "monthly"}, offer["frequencies"])
}

func TestLayawayQuote_SummaryShowsRoundingAndFlexiblePlans(t *testing.T) {
	quote := workedQuote()
	quote.Plan.Schedule[3].Amount = &commonv1.Money{CurrencyCode: "KES", Units: 2999, Nanos: 990_000_000}
	stub := &stubStorefront{quote: quote}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(stub),
		httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote?qty.v-small=1", nil))
	require.Contains(t, rec.Body.String(), "then 3 × KES 2,999.99–3,000 weekly")

	quote.Plan.Flexible = true
	rec = serveStorefront(t, handlers.NewStorefrontHandler(stub),
		httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote?qty.v-small=1", nil))
	require.Contains(t, rec.Body.String(), "then pay any amount weekly")
}

func TestLayawayQuote_UnavailableAndFailures(t *testing.T) {
	stub := &stubStorefront{quote: &commercev1.QuoteOrderLayawayResponse{
		Reason: "This shop does not offer layaway just now.",
	}}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(stub),
		httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote?qty.v-small=1", nil))
	require.Equal(t, http.StatusOK, rec.Code, "no plan is an answer, not a failure")
	require.Contains(t, rec.Body.String(), `"available":false`)
	require.Contains(t, rec.Body.String(), "does not offer layaway")

	stub = &stubStorefront{quoteErr: &business.StorefrontError{
		Code: connect.CodeInvalidArgument, Message: "Choose at least one item.",
	}}
	rec = serveStorefront(t, handlers.NewStorefrontHandler(stub),
		httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote", nil))
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Contains(t, rec.Body.String(), "Choose at least one item.")

	stub = &stubStorefront{quoteErr: connect.NewError(connect.CodeInternal, "db password is hunter2")}
	rec = serveStorefront(t, handlers.NewStorefrontHandler(stub),
		httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote?qty.v-small=1", nil))
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.NotContains(t, rec.Body.String(), "hunter2", "internal errors are never shown")
}

func TestLayawayQuote_IsRateLimitedPerVisitor(t *testing.T) {
	stub := &stubStorefront{quote: workedQuote()}
	h := handlers.NewStorefrontHandler(stub)
	ask := func(ip string) int {
		req := httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote?qty.v-small=1", nil)
		req.RemoteAddr = ip + ":4000"
		return serveStorefront(t, h, req).Code
	}
	for range 30 {
		require.Equal(t, http.StatusOK, ask("203.0.113.5"))
	}
	require.Equal(t, http.StatusTooManyRequests, ask("203.0.113.5"))
	require.Equal(t, http.StatusOK, ask("203.0.113.6"), "another visitor is not affected")
	require.Len(t, stub.gotQuotes, 31, "a refused quote never reaches billing")
}

func TestStorefrontPage_PreviewsALayawayPlanWithoutScripts(t *testing.T) {
	front := cornerShop()
	front.Shop.PaymentPolicy.Layaway = &commercev1.LayawayOffer{Enabled: true, InstalmentOptions: []int32{2, 4}}
	stub := &stubStorefront{front: front, quote: workedQuote()}
	h := handlers.NewStorefrontHandler(stub)

	page := serveStorefront(t, h, httptest.NewRequest(http.MethodGet, "/shop/corner", nil)).Body.String()
	require.Contains(t, page, `<option value="weekly">Weekly</option>`)
	require.Contains(t, page, `name="action" value="preview"`)
	require.NotContains(t, page, "<script", "the page needs no scripts")

	rec := serveStorefront(t, h, checkoutForm(url.Values{
		"key": {"k-12345678"}, "qty.v-small": {"2"}, "action": {"preview"},
		"layaway_frequency": {"weekly"}, "layaway_instalments": {"4"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, stub.gotOrders, "a preview places nothing")
	body := rec.Body.String()
	require.Contains(t, body, "Deposit KES 3,000 today, then 3 × KES 3,000 weekly")
	require.Contains(t, body, "Reserved for you until 25 Dec 2026")
	require.Contains(t, body, `value="k-12345678"`, "the form keeps its key")
	require.Contains(t, body, `<option value="weekly" selected>`)
	require.Equal(t, "weekly", stub.gotQuotes[0].LayawayFrequency)

	// "Pay now, no layaway" previews the shop's default plan.
	serveStorefront(t, h, checkoutForm(url.Values{
		"key": {"k-12345678"}, "qty.v-small": {"2"}, "action": {"preview"}, "layaway_instalments": {"4"},
	}))
	require.Empty(t, stub.gotQuotes[1].LayawayInstalments)
}

func TestOrderPage_ShowsTheSixFacts(t *testing.T) {
	stub := &stubStorefront{front: cornerShop(), order: workedOrder()}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(stub), httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678&payment=part-paid", nil))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, []string{"Ref12345678"}, stub.gotRefs, "the session ref is the capability")
	body := rec.Body.String()
	for _, fact := range []string{
		"<h2 id=\"plan-title\">Layaway</h2>",
		"Sofa &lt;3 seat&gt;, 2 × Cushion",
		`<progress max="100" value="50"`,
		"KES 6,000 of KES 12,000 paid",
		"Balance KES 6,000",
		"Next payment KES 3,000 due 18 Dec 2026",
		"Instalment 3 &middot; 18 Dec 2026",
		"Paid ✓",
		"Reserved for you until 25 Dec 2026",
		"Pay next instalment (KES 3,000)",
		"Cancel plan",
		"Payment received",
		`name="session" value="Ref12345678"`,
	} {
		require.Contains(t, body, fact)
	}
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	require.NotContains(t, body, "<script")
}

func TestOrderPage_OverdueAndEndedPlans(t *testing.T) {
	order := workedOrder()
	order.Layaway.Status = commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE
	order.Layaway.GraceEndsAt = day(25)
	order.Layaway.Schedule[2].Status = commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_DUE
	stub := &stubStorefront{front: cornerShop(), order: order}
	h := handlers.NewStorefrontHandler(stub)
	body := serveStorefront(t, h, httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678", nil)).Body.String()
	require.Contains(t, body, "Overdue since 18 Dec 2026, pay by 25 Dec 2026 to keep your plan")
	require.Contains(t, body, "pill-bad\">Overdue")

	order.Layaway.Status = commercev1.LayawayStatus_LAYAWAY_STATUS_CANCELLED
	order.Layaway.Fee = kes(600)
	order.Layaway.RefundDue = kes(5400)
	body = serveStorefront(t, h, httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678", nil)).Body.String()
	require.Contains(t, body, "The plan was cancelled.")
	require.Contains(t, body, "Fee kept: KES 600")
	require.Contains(t, body, "Refund due: KES 5,400")
	require.NotContains(t, body, "Pay next instalment")
	require.NotContains(t, body, "Cancel plan")
	require.NotContains(t, body, "Reserved for you", "nothing is held after the plan ended")

	order.Layaway.Refunded = kes(5400)
	body = serveStorefront(t, h, httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678", nil)).Body.String()
	require.Contains(t, body, "Refunded: KES 5,400")

	order.Layaway.Status = commercev1.LayawayStatus_LAYAWAY_STATUS_COMPLETED
	body = serveStorefront(t, h, httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678", nil)).Body.String()
	require.Contains(t, body, "Paid in full. The shop will release your items.")
}

func TestOrderPage_UnknownOrderLooksMissing(t *testing.T) {
	stub := &stubStorefront{front: cornerShop(), orderErr: &business.StorefrontError{
		Code: connect.CodeNotFound, Message: "We could not find this order.",
	}}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(stub), httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=guess", nil))
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Body.String(), "We could not find this order.")
}

func TestOrderPage_PayNextGoesToThePaymentPage(t *testing.T) {
	stub := &stubStorefront{front: cornerShop(), order: workedOrder(), payTarget: "https://pay.example/c/next"}
	h := handlers.NewStorefrontHandler(stub)
	req := httptest.NewRequest(http.MethodPost, "/shop/corner/orders/order-7/pay",
		strings.NewReader(url.Values{"session": {"Ref12345678"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := serveStorefront(t, h, req)
	require.Equal(t, http.StatusSeeOther, rec.Code)
	require.Equal(t, "https://pay.example/c/next", rec.Header().Get("Location"))

	stub.payErr = &business.StorefrontError{Code: connect.CodeFailedPrecondition,
		Message: "This layaway plan is no longer taking payments."}
	req = httptest.NewRequest(http.MethodPost, "/shop/corner/orders/order-7/pay",
		strings.NewReader(url.Values{"session": {"Ref12345678"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = serveStorefront(t, h, req)
	require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	require.Contains(t, rec.Body.String(), "no longer taking payments")
	require.Contains(t, rec.Body.String(), "KES 6,000 of KES 12,000 paid", "the plan is shown again")
}

func TestOrderPage_CancelAsksFirstAndSaysWhatIsRefunded(t *testing.T) {
	stub := &stubStorefront{front: cornerShop(), order: workedOrder()}
	h := handlers.NewStorefrontHandler(stub)
	post := func(values url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/shop/corner/orders/order-7/cancel",
			strings.NewReader(values.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return serveStorefront(t, h, req)
	}

	rec := post(url.Values{"session": {"Ref12345678"}})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Zero(t, stub.cancelled, "the first press only asks")
	body := rec.Body.String()
	require.Contains(t, body, "Cancel this plan?")
	require.Contains(t, body, "You have paid KES 6,000.")
	require.Contains(t, body, "cancellation fee of 10% (KES 600), and KES 5,400 is paid back to you")
	require.Contains(t, body, `name="confirm" value="yes"`)

	stub.order.Layaway.RefundDue = kes(5400)
	rec = post(url.Values{"session": {"Ref12345678"}, "confirm": {"yes"}})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, stub.cancelled)
	require.Contains(t, rec.Body.String(), "Your plan is cancelled. KES 5,400 is on its way back to you")

	stub.order.Layaway.RefundDue = nil
	rec = post(url.Values{"session": {"Ref12345678"}, "confirm": {"yes"}})
	require.Contains(t, rec.Body.String(), "Nothing was paid, so nothing is owed to you.")
	stub.order = workedOrder()

	stub.cancelErr = &business.StorefrontError{Code: connect.CodePermissionDenied,
		Message: "This shop does not let buyers cancel layaway plans. Please contact the shop."}
	rec = post(url.Values{"session": {"Ref12345678"}, "confirm": {"yes"}})
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.Contains(t, rec.Body.String(), "contact the shop")
}

func TestOrderPage_NoCancelWhenTheShopDoesNotAllowIt(t *testing.T) {
	order := workedOrder()
	order.Layaway.CustomerCanCancel = false
	stub := &stubStorefront{front: cornerShop(), order: order}
	body := serveStorefront(t, handlers.NewStorefrontHandler(stub), httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678&confirm=cancel", nil)).Body.String()
	require.NotContains(t, body, "Cancel plan")
	require.NotContains(t, body, "Cancel this plan?")
	require.Contains(t, body, "Pay next instalment")
	require.Contains(t, body, "To cancel this plan, contact Corner &lt;Shop&gt;.")
}

func TestPaymentReturn_LayawayBuyerGoesToTheirPlan(t *testing.T) {
	order := paidOrder()
	order.Layaway = &commercev1.OrderLayaway{Status: commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE}
	stub := &stubPayments{result: &business.PaymentReturn{
		Order: order, RedirectURL: "https://api.example/commerce/shop/corner", StorefrontPage: true,
	}}
	rec := serveReturn(t, stub, http.MethodGet, "/payments/return?order=order-1&session=Ab12Cd34Ef56")
	require.Equal(t, http.StatusSeeOther, rec.Code)
	location, err := url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/commerce/shop/corner/orders/order-1", location.Path)
	require.Equal(t, "Ab12Cd34Ef56", location.Query().Get("session"))
	require.Equal(t, "paid", location.Query().Get("payment"))

	// A shop's own site has no order page, even at a /shop/ path: the
	// usual redirect.
	stub.result.RedirectURL = "https://store.example/en/shop/sofas"
	stub.result.StorefrontPage = false
	rec = serveReturn(t, stub, http.MethodGet, "/payments/return?order=order-1&session=Ab12Cd34Ef56")
	location, err = url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/en/shop/sofas", location.Path)
	require.Empty(t, location.Query().Get("session"))

	stub.result.RedirectURL = "https://store.example/thanks"
	rec = serveReturn(t, stub, http.MethodGet, "/payments/return?order=order-1&session=Ab12Cd34Ef56")
	location, err = url.Parse(rec.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "/thanks", location.Path)
	require.Empty(t, location.Query().Get("session"), "the ref never leaves commerce")
}

func TestCatalogue_SaysWhereToQuoteLayaway(t *testing.T) {
	front := cornerShop()
	front.Shop.StorefrontUrl = "https://api.example/commerce/shop/corner"
	front.Shop.PaymentPolicy.Layaway = &commercev1.LayawayOffer{Enabled: true, InstalmentOptions: []int32{3, 4}}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(&stubStorefront{front: front}),
		httptest.NewRequest(http.MethodGet, "/shop/corner/catalogue", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	var got struct {
		Shop struct {
			Layaway struct {
				QuoteURL    string   `json:"quote_url"`
				Frequencies []string `json:"frequencies"`
				Instalments []int32  `json:"instalments"`
			} `json:"layaway"`
		} `json:"shop"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, "https://api.example/commerce/shop/corner/layaway-quote", got.Shop.Layaway.QuoteURL)
	require.Equal(t, []string{"weekly", "fortnightly", "monthly"}, got.Shop.Layaway.Frequencies)
	require.Equal(t, []int32{3, 4}, got.Shop.Layaway.Instalments)

	front.Shop.PaymentPolicy.Layaway = nil
	rec = serveStorefront(t, handlers.NewStorefrontHandler(&stubStorefront{front: front}),
		httptest.NewRequest(http.MethodGet, "/shop/corner/catalogue", nil))
	require.NotContains(t, rec.Body.String(), "quote_url")
}

func TestCatalogue_MarksEachItemThatOffersLayaway(t *testing.T) {
	front := cornerShop()
	front.Items = append(front.Items, business.StorefrontItem{
		Product: &commercev1.Product{Name: "Sofa", PaymentPolicy: &commercev1.PaymentPolicy{
			Layaway: &commercev1.LayawayOffer{Enabled: true, InstalmentOptions: []int32{4}},
		}},
		Variants: []*commercev1.ProductVariant{{Id: "v-sofa", StockQuantity: 1, Price: kes(12000)}},
	})
	// The shop offers none: only the product's own offer brings layaway.
	rec := serveStorefront(t, handlers.NewStorefrontHandler(&stubStorefront{front: front}),
		httptest.NewRequest(http.MethodGet, "/shop/corner/catalogue", nil))
	var got struct {
		Shop struct {
			Layaway *struct {
				Instalments []int32 `json:"instalments"`
			} `json:"layaway"`
		} `json:"shop"`
		Items []struct {
			Name    string `json:"name"`
			Layaway bool   `json:"layaway"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.NotNil(t, got.Shop.Layaway, "a product offers it")
	require.Equal(t, []int32{4}, got.Shop.Layaway.Instalments)
	require.False(t, got.Items[0].Layaway, "tea follows the shop, which is off")
	require.True(t, got.Items[1].Layaway)

	// The shop offers it and a product turns it off for itself.
	front.Shop.PaymentPolicy.Layaway = &commercev1.LayawayOffer{Enabled: true}
	front.Items[1].Product.PaymentPolicy.Layaway = &commercev1.LayawayOffer{Enabled: false}
	rec = serveStorefront(t, handlers.NewStorefrontHandler(&stubStorefront{front: front}),
		httptest.NewRequest(http.MethodGet, "/shop/corner/catalogue", nil))
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.True(t, got.Items[0].Layaway)
	require.False(t, got.Items[1].Layaway)
}

func TestLayawayMoney_UsesTheCurrencyExponent(t *testing.T) {
	quote := workedQuote()
	bhd := func(units int64, nanos int32) *commonv1.Money {
		return &commonv1.Money{CurrencyCode: "BHD", Units: units, Nanos: nanos}
	}
	quote.Plan.Total = bhd(100, 0)
	quote.Plan.Deposit = bhd(20, 0)
	quote.Plan.Schedule = []*commercev1.OrderLayawayEntry{
		{Number: 1, DueAt: day(4), Amount: bhd(20, 0)},
		{Number: 2, DueAt: day(11), Amount: bhd(26, 667_000_000)},
		{Number: 3, DueAt: day(18), Amount: bhd(26, 667_000_000)},
		{Number: 4, DueAt: day(25), Amount: bhd(26, 666_000_000)},
	}
	rec := serveStorefront(t, handlers.NewStorefrontHandler(&stubStorefront{quote: quote}),
		httptest.NewRequest(http.MethodGet, "/shop/corner/layaway-quote?qty.v-small=1", nil))
	require.Contains(t, rec.Body.String(), "then 3 × BHD 26.666–26.667 weekly")

	order := workedOrder()
	ugx := func(units int64) *commonv1.Money { return &commonv1.Money{CurrencyCode: "UGX", Units: units} }
	order.Total, order.Layaway.Total, order.Layaway.Paid = ugx(100000), ugx(100000), ugx(3333)
	order.Layaway.Balance, order.Layaway.CancellationFeePercent = ugx(96667), 5
	stub := &stubStorefront{front: cornerShop(), order: order}
	body := serveStorefront(t, handlers.NewStorefrontHandler(stub), httptest.NewRequest(http.MethodGet,
		"/shop/corner/orders/order-7?session=Ref12345678&confirm=cancel", nil)).Body.String()
	require.Contains(t, body, "cancellation fee of 5% (UGX 166), and UGX 3,167 is paid back",
		"no fraction of a shilling is kept")
}

func TestOrderPage_PayAndCancelAreRateLimited(t *testing.T) {
	stub := &stubStorefront{front: cornerShop(), order: workedOrder(), payTarget: "https://pay.example/c/next"}
	h := handlers.NewStorefrontHandler(stub)
	post := func(path string) int {
		req := httptest.NewRequest(http.MethodPost, path,
			strings.NewReader(url.Values{"session": {"Ref12345678"}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "203.0.113.9:4000"
		return serveStorefront(t, h, req).Code
	}
	for range 60 {
		require.NotEqual(t, http.StatusTooManyRequests, post("/shop/corner/orders/order-7/pay"))
		require.NotEqual(t, http.StatusTooManyRequests, post("/shop/corner/orders/order-7/cancel"))
	}
	calls := len(stub.gotRefs)
	require.Equal(t, http.StatusTooManyRequests, post("/shop/corner/orders/order-7/pay"))
	require.Equal(t, http.StatusTooManyRequests, post("/shop/corner/orders/order-7/cancel"))
	require.Len(t, stub.gotRefs, calls, "a refused request opens no order")
}
