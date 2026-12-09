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

package handlers

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"github.com/pitabwire/util"
	"google.golang.org/protobuf/types/known/timestamppb"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/models"
)

const (
	// quoteSuffix reaches a storefront's layaway quote, as JSON.
	quoteSuffix = "/layaway-quote"
	// ordersSegment follows a storefront's address to reach a buyer's order.
	ordersSegment = "/orders/"

	// A visitor may ask for this many layaway quotes a minute from one
	// instance. Each one asks billing, so the limit is below the pages'.
	storefrontQuotesPerMinute = 30
	// One shop may be quoted this many times a minute from one instance,
	// whoever asks.
	storefrontShopQuotesPerMinute = 600

	// confirmCancel asks the order page to show the cancel confirmation.
	confirmCancel = "cancel"
	// previewAction is the checkout form button that previews a plan.
	previewAction = "preview"

	layawayDateLayout = "2 Jan 2006"
	titleNoOrder      = "Order not found"
	titlePleaseWait   = "Please wait"

	// Tones a status is shown in.
	toneGood  = "good"
	toneWarn  = "warn"
	toneBad   = "bad"
	toneMuted = "muted"
)

// quoteAllowed reports whether r's visitor may ask for another quote now.
func (h *StorefrontHandler) quoteAllowed(r *http.Request) bool {
	return h.quotes.Allow(r.Context(), business.VisitorGroup(visitorAddress(r)))
}

// shopQuoteAllowed reports whether r's shop may be quoted for again now:
// a cap across visitors, so many addresses cannot multiply billing's load.
func (h *StorefrontHandler) shopQuoteAllowed(r *http.Request) bool {
	return h.shopQuotes.Allow(r.Context(), r.PathValue("slug"))
}

// formQuantities reads the qty.<variant> fields of a form or query.
func formQuantities(values url.Values) map[string]int64 {
	quantities := map[string]int64{}
	for field, vals := range values {
		variantID, ok := strings.CutPrefix(field, storefrontQuantityField)
		if !ok || len(vals) == 0 || strings.TrimSpace(vals[0]) == "" {
			continue
		}
		quantity, err := strconv.ParseInt(strings.TrimSpace(vals[0]), 10, 64)
		if err != nil {
			quantity = -1 // reported as an invalid quantity
		}
		quantities[variantID] = quantity
	}
	return quantities
}

// quote answers with the layaway plan a choice of items would get, for the
// shop widget to show before the order is placed. Like the catalogue it
// carries no credentials and needs none.
func (h *StorefrontHandler) quote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if !h.pageAllowed(r) || !h.quoteAllowed(r) || !h.shopQuoteAllowed(r) {
		writeJSON(w, http.StatusTooManyRequests,
			map[string]string{jsonError: "Too many requests. Please try again in a minute."})
		return
	}
	query := r.URL.Query()
	resp, err := h.storefront.QuoteLayaway(r.Context(), r.PathValue("slug"), business.StorefrontQuote{
		Quantities:         formQuantities(query),
		LayawayFrequency:   query.Get("frequency"),
		LayawayInstalments: query.Get("instalments"),
		Deposit:            query.Get("deposit"),
	})
	if err != nil {
		failure := storefrontFailure(r.Context(), r.PathValue("slug"), err)
		writeJSON(w, statusOf(failure.Code), map[string]string{jsonError: failure.Message})
		return
	}
	writeJSON(w, http.StatusOK, quoteJSONOf(resp))
}

type quoteJSON struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	// Summary is the plan in one line: "Deposit KES 3,000 today, then 3 ×
	// KES 3,000 weekly".
	Summary                string          `json:"summary,omitempty"`
	Currency               string          `json:"currency,omitempty"`
	Total                  string          `json:"total,omitempty"`
	Deposit                string          `json:"deposit,omitempty"`
	Frequency              string          `json:"frequency,omitempty"`
	Instalments            int32           `json:"instalments,omitempty"`
	Schedule               []quoteEntry    `json:"schedule,omitempty"`
	ReservedUntil          string          `json:"reserved_until,omitempty"`
	GraceDays              int32           `json:"grace_days"`
	CancellationFeePercent int32           `json:"cancellation_fee_percent"`
	CustomerCanCancel      bool            `json:"customer_can_cancel"`
	MinDepositPercent      int32           `json:"min_deposit_percent,omitempty"`
	Offer                  *quoteOfferJSON `json:"offer,omitempty"`
}

type quoteEntry struct {
	Number int32  `json:"number"`
	Due    string `json:"due"`
	Amount string `json:"amount"`
}

type quoteOfferJSON struct {
	Frequencies []string `json:"frequencies"`
	Instalments []int32  `json:"instalments"`
	Flexible    bool     `json:"flexible"`
}

func quoteJSONOf(resp *commercev1.QuoteOrderLayawayResponse) quoteJSON {
	out := quoteJSON{Available: resp.GetAvailable(), Reason: resp.GetReason(),
		MinDepositPercent: resp.GetMinDepositPercent()}
	if offer := resp.GetOffer(); offer != nil {
		o := &quoteOfferJSON{Instalments: offer.GetInstalmentOptions(), Flexible: offer.GetAllowFlexible()}
		for _, f := range offer.GetFrequencies() {
			o.Frequencies = append(o.Frequencies, frequencyWord(f))
		}
		out.Offer = o
	}
	plan := resp.GetPlan()
	if !resp.GetAvailable() || plan == nil {
		return out
	}
	out.Summary = planSummary(plan)
	out.Currency = plan.GetTotal().GetCurrencyCode()
	out.Total = humanMoney(plan.GetTotal())
	out.Deposit = humanMoney(plan.GetDeposit())
	out.Frequency = frequencyWord(plan.GetFrequency())
	out.Instalments = plan.GetInstalments()
	out.GraceDays = plan.GetGraceDays()
	out.CancellationFeePercent = plan.GetCancellationFeePercent()
	out.CustomerCanCancel = plan.GetCustomerCanCancel()
	out.ReservedUntil = layawayDate(lastDue(plan.GetSchedule(), plan.GetReservedUntil()))
	for _, entry := range plan.GetSchedule() {
		out.Schedule = append(out.Schedule, quoteEntry{
			Number: entry.GetNumber(), Due: layawayDate(entry.GetDueAt()), Amount: humanMoney(entry.GetAmount()),
		})
	}
	return out
}

// planSummary is a quoted plan in one line: "Deposit KES 3,000 today, then
// 3 × KES 3,000 weekly". Instalments that differ by a cent from rounding
// are shown as a range.
func planSummary(plan *commercev1.LayawayQuote) string {
	deposit := "Deposit " + humanMoney(plan.GetDeposit()) + " today"
	rest := plan.GetSchedule()
	if len(rest) > 0 {
		rest = rest[1:]
	}
	frequency := frequencyWord(plan.GetFrequency())
	if len(rest) == 0 {
		return deposit
	}
	if plan.GetFlexible() {
		return fmt.Sprintf("%s, then pay any amount %s, reaching each target by its date", deposit, frequency)
	}
	low, high := moneyNanosOf(rest[0].GetAmount()), moneyNanosOf(rest[0].GetAmount())
	for _, entry := range rest {
		low = min(low, moneyNanosOf(entry.GetAmount()))
		high = max(high, moneyNanosOf(entry.GetAmount()))
	}
	currency := plan.GetTotal().GetCurrencyCode()
	amount := currency + " " + humanAmount(low, currency)
	if humanAmount(high, currency) != humanAmount(low, currency) {
		amount = fmt.Sprintf("%s %s–%s", currency, humanAmount(low, currency), humanAmount(high, currency))
	}
	return fmt.Sprintf("%s, then %d × %s %s", deposit, len(rest), amount, frequency)
}

func moneyNanosOf(m *commonv1.Money) int64 { return models.MoneyNanos(m.GetUnits(), m.GetNanos()) }

// humanMoney is "KES 3,000", with cents only when there are any.
func humanMoney(m *commonv1.Money) string {
	if m == nil {
		return ""
	}
	return m.GetCurrencyCode() + " " + humanAmount(moneyNanosOf(m), m.GetCurrencyCode())
}

func layawayDate(ts *timestamppb.Timestamp) string {
	if ts == nil || !ts.IsValid() || ts.AsTime().IsZero() {
		return ""
	}
	return ts.AsTime().UTC().Format(layawayDateLayout)
}

// frequencyWord is "weekly", "fortnightly" or "monthly".
func frequencyWord(f commercev1.LayawayFrequency) string {
	return strings.ToLower(strings.TrimPrefix(f.String(), "LAYAWAY_FREQUENCY_"))
}

// --- the buyer's order page ---

// orderPage shows a guest their order and, on layaway, their plan: the
// same six facts as every other place a plan is shown, with the next
// instalment to pay and, when the shop allows it, a way to cancel.
func (h *StorefrontHandler) orderPage(w http.ResponseWriter, r *http.Request) {
	if !h.pageAllowed(r) {
		renderReturnPage(w, http.StatusTooManyRequests, returnPage{Title: titlePleaseWait,
			Message: "Too many pages have been loaded from your connection. Please wait a minute and try again."})
		return
	}
	query := r.URL.Query()
	view := orderView{Session: query.Get("session"), ConfirmCancel: query.Get("confirm") == confirmCancel}
	view.Notice = paymentNotice(query.Get("payment"))
	h.renderOrder(r.Context(), w, r.PathValue("slug"), r.PathValue("order"), http.StatusOK, view)
}

// payNext sends the buyer to pay the next instalment of their plan.
func (h *StorefrontHandler) payNext(w http.ResponseWriter, r *http.Request) {
	slug, orderID := r.PathValue("slug"), r.PathValue("order")
	if !h.pageAllowed(r) {
		renderReturnPage(w, http.StatusTooManyRequests, returnPage{Title: titlePleaseWait,
			Message: "Too many requests have come from your connection. Please wait a minute and try again."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, storefrontFormLimit)
	if err := r.ParseForm(); err != nil {
		renderReturnPage(w, http.StatusBadRequest, returnPage{Title: titleNoOrder,
			Message: "We could not read that form. Please go back and try again."})
		return
	}
	session := r.PostForm.Get("session")
	target, err := h.storefront.PayNextInstalment(r.Context(), slug, orderID, session, visitorAddress(r))
	if err != nil {
		failure := storefrontFailure(r.Context(), slug, err)
		h.renderOrder(r.Context(), w, slug, orderID, statusOf(failure.Code),
			orderView{Session: session, Error: failure.Message})
		return
	}
	// The target is the https checkout page the payment service issued.
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusSeeOther)
}

// cancelPlan cancels the buyer's plan once they have confirmed it.
func (h *StorefrontHandler) cancelPlan(w http.ResponseWriter, r *http.Request) {
	slug, orderID := r.PathValue("slug"), r.PathValue("order")
	if !h.pageAllowed(r) {
		renderReturnPage(w, http.StatusTooManyRequests, returnPage{Title: titlePleaseWait,
			Message: "Too many requests have come from your connection. Please wait a minute and try again."})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, storefrontFormLimit)
	if err := r.ParseForm(); err != nil {
		renderReturnPage(w, http.StatusBadRequest, returnPage{Title: titleNoOrder,
			Message: "We could not read that form. Please go back and try again."})
		return
	}
	session := r.PostForm.Get("session")
	if r.PostForm.Get("confirm") != "yes" {
		h.renderOrder(r.Context(), w, slug, orderID, http.StatusOK, orderView{Session: session, ConfirmCancel: true})
		return
	}
	cancelled, err := h.storefront.CancelLayaway(r.Context(), slug, orderID, session, visitorAddress(r))
	if err != nil {
		failure := storefrontFailure(r.Context(), slug, err)
		h.renderOrder(r.Context(), w, slug, orderID, statusOf(failure.Code),
			orderView{Session: session, Error: failure.Message})
		return
	}
	notice := "Your plan is cancelled. Nothing was paid, so nothing is owed to you."
	if due := cancelled.GetLayaway().GetRefundDue(); moneyNanosOf(due) > 0 {
		notice = "Your plan is cancelled. " + humanMoney(due) +
			" is on its way back to you; you will hear from the shop."
	}
	h.renderOrder(r.Context(), w, slug, orderID, http.StatusOK, orderView{Session: session, Notice: notice})
}

func (h *StorefrontHandler) renderOrder(
	ctx context.Context,
	w http.ResponseWriter,
	slug, orderID string,
	status int,
	view orderView,
) {
	order, err := h.storefront.BuyerOrder(ctx, slug, orderID, view.Session)
	if err != nil {
		failure := storefrontFailure(ctx, slug, err)
		renderReturnPage(w, statusOf(failure.Code), returnPage{Title: titleNoOrder, Message: failure.Message})
		return
	}
	front, err := h.storefront.Storefront(ctx, slug)
	if err != nil {
		util.Log(ctx).WithError(err).WithField("slug", slug).Warn("storefront order page: shop failed")
		renderReturnPage(w, http.StatusServiceUnavailable, returnPage{Title: "Shop unavailable",
			Message: "This shop could not be loaded just now. Please try again shortly."})
		return
	}
	view.Shop = front.Shop.GetName()
	view.ShopURL = business.StorefrontPath + url.PathEscape(slug)
	if public := front.Shop.GetStorefrontUrl(); public != "" {
		view.ShopURL = public
	}
	view.Action = view.ShopURL + ordersSegment + url.PathEscape(order.GetId())
	view.OrderNumber = order.GetOrderNumber()
	view.Total = humanMoney(order.GetTotal())
	view.Plan = planViewOf(order)
	if view.Plan == nil || !view.Plan.CanCancel {
		view.ConfirmCancel = false
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = orderTemplate.Execute(w, view)
}

func paymentNotice(state string) string {
	switch state {
	case returnStatePaid:
		return "Payment received. Thank you, your plan is paid in full."
	case returnStatePartPaid:
		return "Payment received. Thank you, your plan is up to date below."
	case returnStateUnpaid:
		return "Your payment did not go through and nothing was charged. You can try again below."
	case returnStatePending:
		return "We are still confirming your payment. Reload this page in a moment."
	case returnStateCancelled:
		return "This order was cancelled."
	default:
		return ""
	}
}

// orderView is a guest's order page.
type orderView struct {
	Shop          string
	ShopURL       string
	Action        string
	Session       string
	OrderNumber   string
	Total         string
	Notice        string
	Error         string
	ConfirmCancel bool
	Plan          *planView
}

// planView is a layaway plan as the buyer sees it: the six facts in the
// same words as the console and billing's documents.
type planView struct {
	Items       []string
	Status      string
	Tone        string // good, warn, bad or muted
	PaidPercent int32
	Paid        string
	Total       string
	Balance     string
	// Next is the next payment and its date, or how to keep an overdue
	// plan; empty once the plan has ended.
	Next     string
	Overdue  bool
	Schedule []planEntryView
	Reserved string
	Outcome  []string

	CanPay     bool
	PayLabel   string
	CanCancel  bool
	CancelNote string
	// ContactToCancel: the plan runs but buyers may not cancel it here.
	ContactToCancel bool
	InvoiceURL      string
}

type planEntryView struct {
	Number int32
	Due    string
	Amount string
	Status string
	Tone   string
}

func planViewOf(order *commercev1.Order) *planView {
	plan := order.GetLayaway()
	if plan == nil {
		return nil
	}
	view := &planView{
		PaidPercent: plan.GetPaidPercent(),
		Paid:        humanMoney(plan.GetPaid()),
		Total:       humanMoney(plan.GetTotal()),
		Balance:     humanMoney(plan.GetBalance()),
		InvoiceURL:  plan.GetInvoiceUrl(),
	}
	if view.Total == "" {
		view.Total = humanMoney(order.GetTotal())
	}
	for _, line := range order.GetLines() {
		item := line.GetNameSnapshot()
		if line.GetQuantity() > 1 {
			item = fmt.Sprintf("%d × %s", line.GetQuantity(), item)
		}
		view.Items = append(view.Items, item)
	}
	view.Status, view.Tone = layawayStatusWords(plan.GetStatus())
	running := planRunning(plan.GetStatus())

	switch {
	case plan.GetStatus() == commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE:
		view.Overdue = true
		view.Next = overdueLine(plan)
	case running && plan.GetNextDueAt() != nil:
		view.Next = "Next payment " + humanMoney(plan.GetNextMinimum()) + " due " + layawayDate(plan.GetNextDueAt())
	}

	for _, entry := range plan.GetSchedule() {
		words, tone := entryStatusWords(entry.GetStatus())
		view.Schedule = append(view.Schedule, planEntryView{
			Number: entry.GetNumber(), Due: layawayDate(entry.GetDueAt()),
			Amount: humanMoney(entry.GetAmount()), Status: words, Tone: tone,
		})
	}

	if until := layawayDate(lastDue(plan.GetSchedule(), plan.GetReservedUntil())); until != "" && running {
		view.Reserved = "Reserved for you until " + until
	}
	view.Outcome = planOutcome(plan)

	if running && moneyNanosOf(plan.GetBalance()) > 0 {
		view.CanPay = true
		view.PayLabel = "Pay next instalment"
		if next := plan.GetNextMinimum(); moneyNanosOf(next) > 0 {
			view.PayLabel += " (" + humanMoney(next) + ")"
		}
	}
	view.ContactToCancel = running && !plan.GetCustomerCanCancel()
	if running && plan.GetCustomerCanCancel() {
		view.CanCancel = true
		view.CancelNote = cancelNote(plan)
	}
	return view
}

// overdueLine is "Overdue since 18 Dec 2026, pay by 25 Dec 2026 to keep
// your plan", from the first payment still due and the end of grace.
func overdueLine(plan *commercev1.OrderLayaway) string {
	var line strings.Builder
	line.WriteString("Overdue")
	for _, entry := range plan.GetSchedule() {
		status := entry.GetStatus()
		if status == commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_DUE ||
			status == commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_MISSED {
			if since := layawayDate(entry.GetDueAt()); since != "" {
				line.WriteString(" since " + since)
			}
			break
		}
	}
	if end := layawayDate(plan.GetGraceEndsAt()); end != "" {
		line.WriteString(", pay by " + end + " to keep your plan")
	} else {
		line.WriteString(", pay now to keep your plan")
	}
	return line.String()
}

// lastDue is the due date of a plan's last payment, which the goods are
// reserved until; fallback when the plan has no schedule.
func lastDue(schedule []*commercev1.OrderLayawayEntry, fallback *timestamppb.Timestamp) *timestamppb.Timestamp {
	if len(schedule) == 0 {
		return fallback
	}
	return schedule[len(schedule)-1].GetDueAt()
}

func planRunning(status commercev1.LayawayStatus) bool {
	switch status { //nolint:exhaustive // every other status has ended
	case commercev1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT,
		commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE,
		commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE:
		return true
	default:
		return false
	}
}

// cancelNote says what cancelling the plan now pays back.
func cancelNote(plan *commercev1.OrderLayaway) string {
	paid := moneyNanosOf(plan.GetPaid())
	if paid <= 0 {
		return "Nothing has been paid yet, so nothing is charged. The items go back on sale."
	}
	currency := plan.GetPaid().GetCurrencyCode()
	fee := paid * int64(plan.GetCancellationFeePercent()) / 100 //nolint:mnd // percent
	// The fee is rounded down to the cent, as billing does.
	fee -= fee % minorNanos(currency)
	back := paid - fee
	human := func(n int64) string { return humanAmount(n, currency) }
	note := fmt.Sprintf("You have paid %s %s.", currency, human(paid))
	if fee > 0 {
		note += fmt.Sprintf(" The shop keeps a cancellation fee of %d%% (%s %s), and %s %s is paid back to you.",
			plan.GetCancellationFeePercent(), currency, human(fee), currency, human(back))
	} else {
		note += fmt.Sprintf(" All of it, %s %s, is paid back to you.", currency, human(back))
	}
	return note + " The items go back on sale."
}

// planOutcome says how an ended plan ended and what happens to the money.
func planOutcome(plan *commercev1.OrderLayaway) []string {
	switch plan.GetStatus() { //nolint:exhaustive // running plans have no outcome yet
	case commercev1.LayawayStatus_LAYAWAY_STATUS_COMPLETED:
		return []string{"Paid in full. The shop will release your items."}
	case commercev1.LayawayStatus_LAYAWAY_STATUS_LAPSED:
		return []string{"The deposit was not paid in time, so the plan ended. Nothing was charged."}
	case commercev1.LayawayStatus_LAYAWAY_STATUS_CANCELLED, commercev1.LayawayStatus_LAYAWAY_STATUS_FORFEITED:
	default:
		return nil
	}
	var lines []string
	if plan.GetStatus() == commercev1.LayawayStatus_LAYAWAY_STATUS_FORFEITED {
		lines = append(lines, "The plan ended because an instalment was not paid in time.")
	} else {
		lines = append(lines, "The plan was cancelled.")
	}
	if fee := plan.GetFee(); moneyNanosOf(fee) > 0 {
		lines = append(lines, "Fee kept: "+humanMoney(fee))
	}
	due, refunded := moneyNanosOf(plan.GetRefundDue()), moneyNanosOf(plan.GetRefunded())
	switch {
	case due > 0 && refunded >= due:
		lines = append(lines, "Refunded: "+humanMoney(plan.GetRefunded()))
	case due > 0:
		lines = append(lines, "Refund due: "+humanMoney(plan.GetRefundDue()))
		if refunded > 0 {
			lines = append(lines, "Refunded so far: "+humanMoney(plan.GetRefunded()))
		}
	}
	return lines
}

func layawayStatusWords(status commercev1.LayawayStatus) (string, string) {
	switch status {
	case commercev1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT:
		return "Awaiting deposit", toneWarn
	case commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE:
		return "Active", toneGood
	case commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE:
		return "Overdue", toneBad
	case commercev1.LayawayStatus_LAYAWAY_STATUS_COMPLETED:
		return "Paid in full", toneGood
	case commercev1.LayawayStatus_LAYAWAY_STATUS_LAPSED:
		return "Lapsed", toneMuted
	case commercev1.LayawayStatus_LAYAWAY_STATUS_CANCELLED:
		return "Cancelled", toneMuted
	case commercev1.LayawayStatus_LAYAWAY_STATUS_FORFEITED:
		return "Forfeited", toneBad
	case commercev1.LayawayStatus_LAYAWAY_STATUS_UNSPECIFIED:
	}
	return "Layaway", toneMuted
}

func entryStatusWords(status commercev1.LayawayEntryStatus) (string, string) {
	switch status {
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID:
		return "Paid ✓", toneGood
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PART_PAID:
		return "Part paid", toneWarn
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_DUE:
		return "Due", toneBad
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_MISSED:
		return "Missed", toneBad
	case commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_UPCOMING,
		commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_UNSPECIFIED:
	}
	return "Upcoming", toneMuted
}

// layawayOrderPage is where a buyer returning from paying a layaway
// instalment goes: their order page under the storefront address the
// session returned to. Only a storefront page (/shop/{slug}) has one.
func layawayOrderPage(raw, orderID, sessionRef, state string) string {
	u, err := url.Parse(raw)
	if err != nil || !storefrontPagePath.MatchString(u.Path) {
		return ""
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + ordersSegment + url.PathEscape(orderID)
	u.RawPath = ""
	q := url.Values{}
	q.Set("session", sessionRef)
	q.Set("payment", state)
	u.RawQuery = q.Encode()
	return u.String()
}

// storefrontPagePath matches a storefront's own page, /…/shop/{slug}.
var storefrontPagePath = regexp.MustCompile(`/shop/[^/]+/?$`)

//nolint:gochecknoglobals // parsed once, immutable afterwards
var orderTemplate = template.Must(template.New("order").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{if .Plan}}Your layaway plan{{else}}Your order{{end}} · {{.Shop}}</title>
<style>` + storefrontStyle + `</style>
</head>
<body>
<main>
<p class="crumb"><a href="{{.ShopURL}}">{{.Shop}}</a></p>
<h1>{{if .Plan}}Your layaway plan{{else}}Your order{{end}}</h1>
<p class="lead">Order {{.OrderNumber}}{{if .Total}} &middot; {{.Total}}{{end}}</p>
{{if .Notice}}<div class="notice" role="status">{{.Notice}}</div>{{end}}
{{if .Error}}<div class="error" role="alert">{{.Error}}</div>{{end}}
{{with .Plan}}
<section class="card plan" aria-labelledby="plan-title">
<div class="plan-head">
<h2 id="plan-title">Layaway</h2>
<span class="pill pill-{{.Tone}}">{{.Status}}</span>
</div>
{{if .Items}}<p class="items">{{range $i, $item := .Items}}{{if $i}}, {{end}}{{$item}}{{end}}</p>{{end}}
<progress max="100" value="{{.PaidPercent}}" aria-label="Share of the plan paid">{{.PaidPercent}}%</progress>
<p class="paid"><strong>{{.Paid}} of {{.Total}} paid</strong> <span class="muted">({{.PaidPercent}}%)</span></p>
<p class="balance">Balance {{.Balance}}</p>
{{if .Next}}<p class="next{{if .Overdue}} overdue{{end}}">{{.Next}}</p>{{end}}
{{range .Outcome}}<p class="outcome">{{.}}</p>{{end}}
{{if .Schedule}}
<details open>
<summary>Schedule</summary>
<ol class="schedule">
{{range .Schedule}}<li><span class="when">{{if eq .Number 1}}Deposit{{else}}Instalment {{.Number}}{{end}} &middot; {{.Due}}</span><span class="amt">{{.Amount}}</span><span class="pill pill-{{.Tone}}">{{.Status}}</span></li>
{{end}}</ol>
</details>
{{end}}
{{if .Reserved}}<p class="reserved">{{.Reserved}}</p>{{end}}
{{if .ContactToCancel}}<p class="muted small">To cancel this plan, contact {{$.Shop}}.</p>{{end}}
{{if .InvoiceURL}}<p class="muted small"><a href="{{.InvoiceURL}}" rel="noopener noreferrer">View the plan invoice and receipts</a></p>{{end}}
</section>
{{end}}
{{if .Plan}}{{if .Plan.CanPay}}
<form method="post" action="{{.Action}}/pay" class="actions">
<input type="hidden" name="session" value="{{.Session}}">
<button type="submit">{{.Plan.PayLabel}}</button>
<p class="hint">You can pay more than this on the payment page, up to the whole balance.</p>
</form>
{{end}}
{{if .Plan.CanCancel}}
{{if .ConfirmCancel}}
<section class="card confirm" role="alertdialog" aria-labelledby="cancel-title" aria-describedby="cancel-note">
<h2 id="cancel-title">Cancel this plan?</h2>
<p id="cancel-note">{{.Plan.CancelNote}}</p>
<form method="post" action="{{.Action}}/cancel">
<input type="hidden" name="session" value="{{.Session}}">
<input type="hidden" name="confirm" value="yes">
<button type="submit" class="danger">Yes, cancel my plan</button>
</form>
<p><a href="{{.Action}}?session={{.Session}}">Keep my plan</a></p>
</section>
{{else}}
<form method="post" action="{{.Action}}/cancel" class="actions">
<input type="hidden" name="session" value="{{.Session}}">
<button type="submit" class="secondary">Cancel plan</button>
</form>
{{end}}
{{end}}{{end}}
</main>
</body>
</html>
`))
