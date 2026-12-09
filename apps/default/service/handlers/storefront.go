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
	"encoding/json"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3/cache"
	"github.com/pitabwire/frame/v3/ratelimiter"
	"github.com/pitabwire/util"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
)

const (
	// storefrontFormLimit caps a checkout form body.
	storefrontFormLimit = 64 << 10
	// storefrontQuantityField prefixes each variant's quantity input.
	storefrontQuantityField = "qty."

	// A visitor may load this many pages a minute from one instance.
	// Pages only read, and cost a fixed few queries; the shared limits are
	// on checkout.
	storefrontPagesPerMinute = 120

	// checkoutSuffix follows a storefront's address to reach its checkout;
	// catalogueSuffix reaches the same catalogue as JSON, for embedding.
	checkoutSuffix  = "/checkout"
	catalogueSuffix = "/catalogue"

	// jsonError carries a catalogue failure.
	jsonError = "error"
)

// MountStorefront serves shops' public pages on mux: the catalogue at
// /shop/{slug} and guest checkout at /shop/{slug}/checkout.
func (cs *CommerceServer) MountStorefront(mux *http.ServeMux) {
	NewStorefrontHandler(cs.storefront).Mount(mux)
}

// StorefrontHandler renders storefront pages. Pages carry no credentials:
// the shop's own opt-in is what makes them public.
type StorefrontHandler struct {
	storefront business.StorefrontBusiness
	pages      *ratelimiter.WindowLimiter
	quotes     *ratelimiter.WindowLimiter
	shopQuotes *ratelimiter.WindowLimiter
}

// NewStorefrontHandler builds the storefront pages over storefront.
func NewStorefrontHandler(storefront business.StorefrontBusiness) *StorefrontHandler {
	// An in-memory cache always supports per-key expiry, so this cannot
	// fail.
	pages, _ := ratelimiter.NewWindowLimiter(cache.NewInMemoryCache(), &ratelimiter.WindowConfig{
		WindowDuration: time.Minute,
		MaxPerWindow:   storefrontPagesPerMinute,
		KeyPrefix:      "storefront-page",
	})
	quotes, _ := ratelimiter.NewWindowLimiter(cache.NewInMemoryCache(), &ratelimiter.WindowConfig{
		WindowDuration: time.Minute,
		MaxPerWindow:   storefrontQuotesPerMinute,
		KeyPrefix:      "storefront-quote",
	})
	shopQuotes, _ := ratelimiter.NewWindowLimiter(cache.NewInMemoryCache(), &ratelimiter.WindowConfig{
		WindowDuration: time.Minute,
		MaxPerWindow:   storefrontShopQuotesPerMinute,
		KeyPrefix:      "storefront-shop-quote",
	})
	return &StorefrontHandler{storefront: storefront, pages: pages, quotes: quotes, shopQuotes: shopQuotes}
}

// Mount registers the storefront routes on mux.
func (h *StorefrontHandler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET "+business.StorefrontPath+"{slug}", h.page)
	mux.HandleFunc("POST "+business.StorefrontPath+"{slug}"+checkoutSuffix, h.checkout)
	mux.HandleFunc("GET "+business.StorefrontPath+"{slug}"+catalogueSuffix, h.catalogue)
	mux.HandleFunc("GET "+business.StorefrontPath+"{slug}"+quoteSuffix, h.quote)
	mux.HandleFunc("GET "+business.StorefrontPath+"{slug}"+ordersSegment+"{order}", h.orderPage)
	mux.HandleFunc("POST "+business.StorefrontPath+"{slug}"+ordersSegment+"{order}/pay", h.payNext)
	mux.HandleFunc("POST "+business.StorefrontPath+"{slug}"+ordersSegment+"{order}/cancel", h.cancelPlan)
}

// pageAllowed reports whether r's visitor may load another page now.
func (h *StorefrontHandler) pageAllowed(r *http.Request) bool {
	return h.pages.Allow(r.Context(), business.VisitorGroup(visitorAddress(r)))
}

func (h *StorefrontHandler) page(w http.ResponseWriter, r *http.Request) {
	if !h.pageAllowed(r) {
		renderReturnPage(w, http.StatusTooManyRequests, returnPage{Title: titlePleaseWait,
			Message: "Too many pages have been loaded from your connection. Please wait a minute and try again."})
		return
	}
	view := storefrontView{Key: util.IDString()}
	switch r.URL.Query().Get("payment") {
	case returnStatePaid:
		view.Notice = "Payment received. Thank you, the shop has your order and will be in touch."
	case returnStatePartPaid:
		view.Notice = "Payment received. Thank you, the shop has your order and will be in touch about the balance."
	case returnStateUnpaid:
		view.Notice = "Your payment did not go through and nothing was charged. You can try again below."
	case returnStatePending:
		view.Notice = "We are still confirming your payment. You will hear from the shop once it is through."
	case returnStateCancelled:
		view.Notice = "That order was cancelled. You can place a new one below."
	}
	h.render(r.Context(), w, r.PathValue("slug"), http.StatusOK, view)
}

func (h *StorefrontHandler) checkout(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	r.Body = http.MaxBytesReader(w, r.Body, storefrontFormLimit)
	if err := r.ParseForm(); err != nil {
		h.render(r.Context(), w, slug, http.StatusBadRequest, storefrontView{
			Key: util.IDString(), Error: "We could not read that form. Please try again.",
		})
		return
	}

	order := business.StorefrontOrder{
		Name:    r.PostForm.Get("name"),
		Contact: r.PostForm.Get("contact"),
		Deposit: r.PostForm.Get("deposit"),
		Key:     r.PostForm.Get("key"),

		LayawayFrequency:   r.PostForm.Get("layaway_frequency"),
		LayawayInstalments: r.PostForm.Get("layaway_instalments"),
		Quantities:         formQuantities(r.PostForm),
		Visitor:            visitorAddress(r),
	}
	// Echo what was typed if the page has to be shown again.
	view := storefrontView{
		Key: order.Key, Name: order.Name, Contact: order.Contact, Deposit: order.Deposit,
		Quantities: order.Quantities, LayawayFrequency: order.LayawayFrequency,
		LayawayInstalments: order.LayawayInstalments,
	}

	if r.PostForm.Get("action") == previewAction {
		h.preview(w, r, slug, order, view)
		return
	}

	target, err := h.storefront.Checkout(r.Context(), slug, order)
	if err != nil {
		failure := storefrontFailure(r.Context(), slug, err)
		status := statusOf(failure.Code)
		if status == http.StatusNotFound {
			renderReturnPage(w, status, returnPage{Title: "Shop not found", Message: failure.Message})
			return
		}
		view.Error = failure.Message
		// Nothing was placed unless the failure says so: a fresh key lets
		// the corrected form through as a new order.
		if !failure.KeepKey {
			view.Key = util.IDString()
		}
		h.render(r.Context(), w, slug, status, view)
		return
	}
	// The target is the https checkout page the payment service issued for
	// this order, never anything from the request.
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusSeeOther)
}

// preview shows the layaway plan the form's choice would get, without
// placing anything, so the page works without scripts.
func (h *StorefrontHandler) preview(
	w http.ResponseWriter,
	r *http.Request,
	slug string,
	order business.StorefrontOrder,
	view storefrontView,
) {
	if !h.pageAllowed(r) || !h.quoteAllowed(r) || !h.shopQuoteAllowed(r) {
		view.Error = "Too many plan previews just now. Please wait a minute and try again."
		h.render(r.Context(), w, slug, http.StatusTooManyRequests, view)
		return
	}
	// "Pay now, no layaway" previews the shop's default plan.
	quote := business.StorefrontQuote{Quantities: order.Quantities, Deposit: order.Deposit}
	if order.LayawayFrequency != "" {
		quote.LayawayFrequency, quote.LayawayInstalments = order.LayawayFrequency, order.LayawayInstalments
	}
	resp, err := h.storefront.QuoteLayaway(r.Context(), slug, quote)
	if err != nil {
		failure := storefrontFailure(r.Context(), slug, err)
		view.Error = failure.Message
		h.render(r.Context(), w, slug, statusOf(failure.Code), view)
		return
	}
	preview := quoteJSONOf(resp)
	view.Quote = &preview
	h.render(r.Context(), w, slug, http.StatusOK, view)
}

// storefrontFailure is the shopper-facing form of a checkout error. Only a
// business.StorefrontError's message is ever shown; anything else is a
// failure on our side and gets fixed text.
func storefrontFailure(ctx context.Context, slug string, err error) *business.StorefrontError {
	var failure *business.StorefrontError
	if errors.As(err, &failure) {
		return failure
	}
	util.Log(ctx).WithError(err).WithField("slug", slug).Warn("storefront checkout failed")
	return &business.StorefrontError{
		Code:    connect.CodeUnavailable,
		Message: "We could not start your payment just now. Please try again.",
		KeepKey: true,
	}
}

func statusOf(code connect.Code) int {
	switch code { //nolint:exhaustive // every other code is a failure on our side
	case connect.CodeNotFound:
		return http.StatusNotFound
	case connect.CodeInvalidArgument, connect.CodeFailedPrecondition, connect.CodeAlreadyExists:
		return http.StatusUnprocessableEntity
	case connect.CodeResourceExhausted:
		return http.StatusTooManyRequests
	default:
		return http.StatusServiceUnavailable
	}
}

func (h *StorefrontHandler) render(
	ctx context.Context,
	w http.ResponseWriter,
	slug string,
	status int,
	view storefrontView,
) {
	front, err := h.storefront.Storefront(ctx, slug)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			renderReturnPage(w, http.StatusNotFound, returnPage{Title: "Shop not found",
				Message: "This shop is not available."})
			return
		}
		util.Log(ctx).WithError(err).WithField("slug", slug).Warn("storefront page failed")
		renderReturnPage(w, http.StatusServiceUnavailable, returnPage{Title: "Shop unavailable",
			Message: "This shop could not be loaded just now. Please try again shortly."})
		return
	}
	view.fill(front)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy",
		"default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = storefrontTemplate.Execute(w, view)
}

// catalogue serves what the page shows as JSON, for a shop's own site to
// embed (web/ai-shop-module). It carries no credentials and needs none:
// buying goes through the same public checkout form as the page.
func (h *StorefrontHandler) catalogue(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json")
	if !h.pageAllowed(r) {
		writeJSON(
			w,
			http.StatusTooManyRequests,
			map[string]string{jsonError: "too many requests; try again in a minute"},
		)
		return
	}
	slug := r.PathValue("slug")
	front, err := h.storefront.Storefront(r.Context(), slug)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			writeJSON(w, http.StatusNotFound, map[string]string{jsonError: "shop not found"})
			return
		}
		util.Log(r.Context()).WithError(err).WithField("slug", slug).Warn("storefront catalogue failed")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{jsonError: "shop unavailable"})
		return
	}
	var view storefrontView
	view.fill(front)
	w.Header().Set("Cache-Control", "public, max-age=30")
	writeJSON(w, http.StatusOK, catalogueOf(front, view))
}

type catalogueJSON struct {
	Shop  catalogueShop   `json:"shop"`
	Items []catalogueItem `json:"items"`
}

type catalogueShop struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Currency    string `json:"currency"`
	// CheckoutURL is where the order form is posted; relative to the
	// commerce address when the storefront's public address is not set.
	CheckoutURL       string `json:"checkout_url"`
	Instalments       bool   `json:"instalments"`
	MinDepositPercent int32  `json:"min_deposit_percent,omitempty"`
	// Layaway is set when the shop offers layaway: what a buyer may choose
	// and where to ask for a quote (relative like CheckoutURL).
	Layaway *catalogueLayaway `json:"layaway,omitempty"`
}

type catalogueLayaway struct {
	QuoteURL    string   `json:"quote_url"`
	Frequencies []string `json:"frequencies"`
	Instalments []int32  `json:"instalments"`
}

type catalogueItem struct {
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	MediaIDs    []string           `json:"media_ids,omitempty"`
	Variants    []catalogueVariant `json:"variants"`
	// Layaway is set when this item may be bought on layaway.
	Layaway bool `json:"layaway"`
}

type catalogueVariant struct {
	// Field is the form field that carries this variant's quantity.
	Field    string `json:"field"`
	Name     string `json:"name"`
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
	InStock  bool   `json:"in_stock"`
}

func catalogueOf(front *business.Storefront, view storefrontView) catalogueJSON {
	out := catalogueJSON{
		Shop: catalogueShop{
			Name: view.Shop, Description: view.Description, Currency: view.Currency,
			CheckoutURL: view.Action, Instalments: view.Instalments, MinDepositPercent: view.MinDeposit,
		},
		Items: make([]catalogueItem, 0, len(front.Items)),
	}
	if view.Layaway {
		layaway := &catalogueLayaway{
			QuoteURL:    strings.TrimSuffix(view.Action, checkoutSuffix) + quoteSuffix,
			Instalments: view.LayawayCounts,
		}
		for _, f := range view.LayawayFrequencies {
			layaway.Frequencies = append(layaway.Frequencies, f.Value)
		}
		out.Shop.Layaway = layaway
	}
	for _, item := range front.Items {
		ci := catalogueItem{
			Name: item.Product.GetName(), Description: item.Product.GetDescription(),
			MediaIDs: item.Product.GetMediaIds(), Layaway: itemLayaway(front.Shop, item.Product) != nil,
		}
		for _, variant := range item.Variants {
			v := variantView(variant, len(item.Variants), nil)
			price := variant.GetPrice()
			ci.Variants = append(ci.Variants, catalogueVariant{
				Field: v.Field, Name: v.Name, Currency: price.GetCurrencyCode(),
				Amount: formatCents(price.GetUnits(), price.GetNanos()), InStock: v.InStock,
			})
		}
		out.Items = append(out.Items, ci)
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type storefrontView struct {
	Shop        string
	Description string
	Action      string
	Items       []storefrontItemView
	// Instalments shows the pay-now field; MinDeposit is its floor in
	// percent of the order.
	Instalments bool
	MinDeposit  int32
	Currency    string
	// Layaway offers the shop's layaway plans: the frequencies and numbers
	// of payments a buyer may choose.
	Layaway            bool
	LayawayFrequencies []layawayOption
	LayawayCounts      []int32
	// Quote is the plan the form's choice gets, after "Preview my plan".
	Quote *quoteJSON

	LayawayFrequency   string
	LayawayInstalments string

	Notice string
	Error  string

	Key        string
	Name       string
	Contact    string
	Deposit    string
	Quantities map[string]int64
}

// layawayOption is a frequency a buyer may choose: its form value and
// label.
type layawayOption struct {
	Value string
	Label string
}

type storefrontItemView struct {
	Name        string
	Description string
	Variants    []storefrontVariantView
}

type storefrontVariantView struct {
	Field    string
	Name     string
	Price    string
	InStock  bool
	Quantity int64
}

func (v *storefrontView) fill(front *business.Storefront) {
	shop := front.Shop
	v.Shop = shop.GetName()
	v.Description = shop.GetDescription()
	v.Currency = shop.GetCurrency()
	// The page's public address carries any gateway prefix the path here
	// lacks, so post back through it when it is known.
	v.Action = business.StorefrontPath + url.PathEscape(shop.GetSlug()) + checkoutSuffix
	if public := shop.GetStorefrontUrl(); public != "" {
		v.Action = public + checkoutSuffix
	}
	if policy := shop.GetPaymentPolicy(); policy.GetAllowInstalments() {
		v.Instalments = true
		v.MinDeposit = policy.GetMinDepositPercent()
	}
	// Layaway is offered when any item offers it: the shop's offer, or a
	// product's own. The choices shown are the shop's, else the first
	// product's; the quote narrows them to what the order really gets.
	var offer *commercev1.LayawayOffer
	if shopOffer := shop.GetPaymentPolicy().GetLayaway(); shopOffer.GetEnabled() {
		offer = shopOffer
	}
	for _, item := range front.Items {
		if itemOffer := itemLayaway(shop, item.Product); itemOffer != nil && offer == nil {
			offer = itemOffer
		}
	}
	if offer != nil {
		v.Layaway = true
		v.MinDeposit = shop.GetPaymentPolicy().GetMinDepositPercent()
		frequencies := offer.GetFrequencies()
		if len(frequencies) == 0 {
			frequencies = []commercev1.LayawayFrequency{
				commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY,
				commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_FORTNIGHTLY,
				commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_MONTHLY,
			}
		}
		for _, f := range frequencies {
			word := frequencyWord(f)
			v.LayawayFrequencies = append(v.LayawayFrequencies,
				layawayOption{Value: word, Label: strings.ToUpper(word[:1]) + word[1:]})
		}
		v.LayawayCounts = offer.GetInstalmentOptions()
		if len(v.LayawayCounts) == 0 {
			v.LayawayCounts = []int32{2, 3, 4, 6}
		}
	}
	for _, item := range front.Items {
		iv := storefrontItemView{Name: item.Product.GetName(), Description: item.Product.GetDescription()}
		for _, variant := range item.Variants {
			iv.Variants = append(iv.Variants, variantView(variant, len(item.Variants), v.Quantities))
		}
		v.Items = append(v.Items, iv)
	}
}

// itemLayaway is the layaway offer a product is sold with, as orders work
// it out: a product's own policy decides, and one without a layaway offer
// follows the shop's. Nil when it is not offered.
func itemLayaway(shop *commercev1.Shop, product *commercev1.Product) *commercev1.LayawayOffer {
	offer := shop.GetPaymentPolicy().GetLayaway()
	if own := product.GetPaymentPolicy(); own != nil && own.GetLayaway() != nil {
		offer = own.GetLayaway()
	}
	if !offer.GetEnabled() {
		return nil
	}
	return offer
}

func variantView(variant *commercev1.ProductVariant, siblings int, typed map[string]int64) storefrontVariantView {
	name := variant.GetName()
	if siblings == 1 && name == "" {
		name = "Quantity"
	}
	price := variant.GetPrice()
	return storefrontVariantView{
		Field:    storefrontQuantityField + variant.GetId(),
		Name:     name,
		Price:    price.GetCurrencyCode() + " " + formatCents(price.GetUnits(), price.GetNanos()),
		InStock:  variant.GetStockQuantity() > 0,
		Quantity: max(typed[variant.GetId()], 0),
	}
}

// visitorAddress is the caller's IP as reported by infrastructure commerce
// trusts. Cloud Run's front end appends the address it saw to
// X-Forwarded-For, so the last entry cannot be forged by the caller. When
// that address is Cloudflare's, the request came through the API gateway,
// which appends the client it saw just before; anything earlier is the
// caller's to write and is ignored.
func visitorAddress(r *http.Request) string {
	var hops []string
	for _, value := range r.Header.Values("X-Forwarded-For") {
		for hop := range strings.SplitSeq(value, ",") {
			if hop = strings.TrimSpace(hop); hop != "" {
				hops = append(hops, hop)
			}
		}
	}
	if len(hops) == 0 {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return r.RemoteAddr
		}
		return host
	}
	last := hops[len(hops)-1]
	if len(hops) > 1 && isCloudflare(last) {
		return hops[len(hops)-2]
	}
	return last
}

func isCloudflare(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range cloudflareRanges {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// cloudflareRanges are Cloudflare's published edge ranges
// (https://www.cloudflare.com/ips/).
//
//nolint:gochecknoglobals // parsed once, immutable afterwards
var cloudflareRanges = func() []netip.Prefix {
	ranges := []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
		"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
		"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
		"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	}
	prefixes := make([]netip.Prefix, 0, len(ranges))
	for _, r := range ranges {
		prefixes = append(prefixes, netip.MustParsePrefix(r))
	}
	return prefixes
}()

// storefrontStyle is shared by the storefront and a buyer's order page:
// light and dark, phone first.
const storefrontStyle = `
:root{--bg:#f6f7f9;--card:#fff;--fg:#1b1f24;--muted:#5b6470;--line:#e3e6ea;--accent:#1f6feb;--accent-fg:#fff;--bad:#b42318;--warn:#b54708;--good:#067647;--track:#e9ecef}
@media (prefers-color-scheme:dark){:root{--bg:#111418;--card:#1b1f24;--fg:#e6e8eb;--muted:#9aa3ad;--line:#2c323a;--accent:#4c8dff;--accent-fg:#0b1220;--bad:#f97066;--warn:#fdb022;--good:#47cd89;--track:#2c323a}}
*{box-sizing:border-box}
body{margin:0;font-family:system-ui,-apple-system,sans-serif;background:var(--bg);color:var(--fg);line-height:1.5}
main{max-width:44rem;margin:0 auto;padding:2rem 1rem 4rem}
a{color:var(--accent)}
h1{font-size:1.75rem;margin:0 0 .25rem}
h2{font-size:1.1rem;margin:0 0 .25rem}
.lead{color:var(--muted);margin:0 0 1.5rem}
.crumb{margin:0 0 .5rem;font-size:.9rem}
.card{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:1rem 1.25rem;margin:0 0 1rem}
.card p{margin:.25rem 0 .75rem;color:var(--muted)}
.row{display:flex;align-items:center;justify-content:space-between;gap:1rem;padding:.5rem 0;border-top:1px solid var(--line)}
.row:first-of-type{border-top:0}
.price,.amt{font-variant-numeric:tabular-nums;white-space:nowrap}
.out,.muted{color:var(--muted)}
.small{font-size:.9rem}
label,legend{display:block;font-weight:600;margin:.75rem 0 .25rem}
fieldset{border:1px solid var(--line);border-radius:10px;margin:1rem 0 0;padding:.25rem 1rem 1rem}
legend{padding:0 .35rem}
.hint{font-weight:400;color:var(--muted);font-size:.9rem}
input,select{font:inherit;color:inherit;background:var(--bg);border:1px solid var(--line);border-radius:8px;padding:.5rem .6rem;width:100%;min-height:2.75rem}
input[type=number]{width:5rem;text-align:right}
button{font:inherit;font-weight:600;color:var(--accent-fg);background:var(--accent);border:0;border-radius:8px;padding:.75rem 1.25rem;margin-top:1.25rem;width:100%;min-height:2.75rem;cursor:pointer}
button.secondary{background:transparent;color:var(--fg);border:1px solid var(--line)}
button.danger{background:var(--bad);color:#fff}
button:focus-visible,a:focus-visible,input:focus-visible,select:focus-visible,summary:focus-visible{outline:3px solid var(--accent);outline-offset:2px}
.notice,.error{border-radius:8px;padding:.75rem 1rem;margin:0 0 1rem}
.notice{background:color-mix(in srgb,var(--good) 12%,transparent);color:var(--good)}
.error{background:color-mix(in srgb,var(--bad) 12%,transparent);color:var(--bad)}
.empty{color:var(--muted)}
.plan-head{display:flex;align-items:center;justify-content:space-between;gap:.75rem}
.plan .items{color:var(--fg);margin:.25rem 0 .75rem}
.pill{display:inline-block;font-size:.8rem;font-weight:600;border-radius:999px;padding:.1rem .6rem;white-space:nowrap}
.pill-good{color:var(--good);background:color-mix(in srgb,var(--good) 14%,transparent)}
.pill-warn{color:var(--warn);background:color-mix(in srgb,var(--warn) 14%,transparent)}
.pill-bad{color:var(--bad);background:color-mix(in srgb,var(--bad) 14%,transparent)}
.pill-muted{color:var(--muted);background:color-mix(in srgb,var(--muted) 14%,transparent)}
progress{display:block;width:100%;height:.75rem;border:0;border-radius:999px;background:var(--track);overflow:hidden;appearance:none}
progress::-webkit-progress-bar{background:var(--track);border-radius:999px}
progress::-webkit-progress-value{background:var(--good);border-radius:999px}
progress::-moz-progress-bar{background:var(--good);border-radius:999px}
.plan .paid{color:var(--fg);margin:.6rem 0 0}
.plan .balance{margin:0 0 .5rem}
.plan .next{color:var(--fg);font-weight:600}
.plan .next.overdue{color:var(--bad)}
.plan .outcome{color:var(--fg)}
.plan .reserved{color:var(--fg);font-weight:600;margin-top:.75rem}
details{margin:.5rem 0}
summary{cursor:pointer;font-weight:600}
.schedule{list-style:none;margin:.5rem 0 0;padding:0}
.schedule li{display:grid;grid-template-columns:1fr auto;gap:.15rem .75rem;padding:.55rem 0;border-top:1px solid var(--line)}
.schedule .when{color:var(--muted);font-size:.95rem}
.schedule .pill{grid-column:2;justify-self:end}
@media (min-width:36rem){.schedule li{grid-template-columns:1fr auto 7rem;align-items:center}.schedule .pill{grid-column:auto}}
.quote{border-left:4px solid var(--accent)}
.quote .summary{color:var(--fg);font-weight:600}
.actions{margin:0 0 1rem}
.actions .hint{margin:.5rem 0 0}
.confirm{border-color:var(--bad)}
`

//nolint:gochecknoglobals // parsed once, immutable afterwards
var storefrontTemplate = template.Must(template.New("storefront").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Shop}}</title>
<style>` + storefrontStyle + `</style>
</head>
<body>
<main>
<h1>{{.Shop}}</h1>
{{if .Description}}<p class="lead">{{.Description}}</p>{{end}}
{{if .Notice}}<div class="notice" role="status">{{.Notice}}</div>{{end}}
{{if .Error}}<div class="error" role="alert">{{.Error}}</div>{{end}}
{{if .Items}}
<form method="post" action="{{.Action}}">
<input type="hidden" name="key" value="{{.Key}}">
{{range .Items}}
<section class="card">
<h2>{{.Name}}</h2>
{{if .Description}}<p>{{.Description}}</p>{{end}}
{{range .Variants}}
<div class="row">
<span>{{.Name}}</span>
<span class="price">{{.Price}}</span>
{{if .InStock}}<input type="number" name="{{.Field}}" min="0" max="99" value="{{if .Quantity}}{{.Quantity}}{{end}}" placeholder="0" aria-label="Quantity of {{.Name}}">{{else}}<span class="out">Out of stock</span>{{end}}
</div>
{{end}}
</section>
{{end}}
<section class="card">
<h2>Your details</h2>
<label for="name">Name</label>
<input id="name" name="name" autocomplete="name" required maxlength="100" value="{{.Name}}">
<label for="contact">Email or phone <span class="hint">for your receipt and order updates</span></label>
<input id="contact" name="contact" autocomplete="email" required maxlength="254" value="{{.Contact}}">
{{if .Layaway}}
<fieldset>
<legend>Pay with layaway</legend>
<p class="hint">Optional. Reserve the items with a deposit and pay the rest in instalments; they are yours when paid in full.</p>
<label for="layaway_frequency">Payments</label>
<select id="layaway_frequency" name="layaway_frequency">
<option value="">Pay now, no layaway</option>
{{$chosen := .LayawayFrequency}}{{range .LayawayFrequencies}}<option value="{{.Value}}"{{if eq .Value $chosen}} selected{{end}}>{{.Label}}</option>{{end}}
</select>
<label for="layaway_instalments">Number of payments <span class="hint">deposit included</span></label>
<select id="layaway_instalments" name="layaway_instalments">
{{$count := .LayawayInstalments}}{{range .LayawayCounts}}<option value="{{.}}"{{if eq (printf "%d" .) $count}} selected{{end}}>{{.}}</option>{{end}}
</select>
<button type="submit" name="action" value="preview" class="secondary" formnovalidate>Preview my plan</button>
{{with .Quote}}
<div class="card quote" role="status" aria-live="polite">
{{if .Available}}
<p class="summary">{{.Summary}}</p>
<ol class="schedule">
{{range .Schedule}}<li><span class="when">{{if eq .Number 1}}Deposit{{else}}Instalment {{.Number}}{{end}} &middot; {{.Due}}</span><span class="amt">{{.Amount}}</span></li>
{{end}}</ol>
{{if .ReservedUntil}}<p>Reserved for you until {{.ReservedUntil}}. The items are yours once the plan is paid in full.</p>{{end}}
<p class="small">{{if .CustomerCanCancel}}You can cancel at any time{{if .CancellationFeePercent}}; the shop keeps {{.CancellationFeePercent}}% of what you have paid{{else}} and get back everything you paid{{end}}.{{else}}Plans cannot be cancelled online; contact the shop.{{end}}{{if .GraceDays}} A missed payment has {{.GraceDays}} days of grace.{{end}}</p>
{{else}}
<p>{{.Reason}}</p>
{{end}}
</div>
{{end}}
</fieldset>
{{end}}
{{if or .Instalments .Layaway}}
<label for="deposit">Pay now ({{.Currency}}) <span class="hint">optional. Leave empty to pay in full{{if .MinDeposit}}; at least {{.MinDeposit}}% of the order{{end}}</span></label>
<input id="deposit" name="deposit" inputmode="decimal" value="{{.Deposit}}">
{{end}}
<button type="submit">Continue to payment</button>
</section>
</form>
{{else}}
<p class="empty">This shop has nothing for sale right now.</p>
{{end}}
</main>
</body>
</html>
`))
