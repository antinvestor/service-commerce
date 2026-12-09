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

// Package messages declares every notification commerce sends, once, in code.
// The setup job registers them with the notification service through
// notification.RegisterTemplateSync, and the runtime sends by template name
// with a payload. Bodies are Go text/template; the short form is the SMS body
// and the long form the email body.
package messages

import "github.com/antinvestor/common/notification"

// Owner is the template namespace segment for this service.
const Owner = "commerce"

// Template names. Follow template.<service>.<entity>.<event>; init checks
// each against the notification module's naming rule.
const (
	OrderPlacedBuyer     = "template.commerce.order.placed_buyer"
	OrderPlacedSeller    = "template.commerce.order.placed_seller"
	OrderPaidBuyer       = "template.commerce.order.paid_buyer"
	OrderPaidSeller      = "template.commerce.order.paid_seller"
	OrderPaymentExpired  = "template.commerce.order.payment_expired"
	OrderCancelledBuyer  = "template.commerce.order.cancelled_buyer"
	OrderCancelledSeller = "template.commerce.order.cancelled_seller"
	OrderShipped         = "template.commerce.fulfilment.shipped"
	OrderDelivered       = "template.commerce.fulfilment.delivered"
	LedgerDayPosted      = "template.commerce.ledger.day_posted"

	InstalmentReceivedBuyer  = "template.commerce.order.instalment_buyer"
	InstalmentReceivedSeller = "template.commerce.order.instalment_seller"
	PaymentThresholdSeller   = "template.commerce.order.threshold_seller"
	BalanceOverdueBuyer      = "template.commerce.order.overdue_buyer"
	BalanceOverdueSeller     = "template.commerce.order.overdue_seller"

	// Layaway: commerce tells the buyer about their plan itself, because
	// billing issues commerce's invoices without delivering them.
	LayawayReminderBuyer = "template.commerce.order.layaway_reminder"
	LayawayMissedBuyer   = "template.commerce.order.layaway_missed"
	LayawayEndedBuyer    = "template.commerce.order.layaway_ended"
)

// Payload keys shared by the templates.
const (
	VarShopName     = "shop_name"
	VarOrderNumber  = "order_number"
	VarAmount       = "amount"
	VarCurrency     = "currency"
	VarCheckoutURL  = "checkout_url"
	VarReason       = "reason"
	VarCarrier      = "carrier"
	VarTracking     = "tracking_number"
	VarTradingDay   = "trading_day"
	VarOrderCount   = "order_count"
	VarSalesAmount  = "sales_amount"
	VarRefundAmount = "refund_amount"

	VarPaymentAmount = "payment_amount"
	VarAmountPaid    = "amount_paid"
	VarBalance       = "balance"
	VarBalanceDue    = "balance_due"
	VarThreshold     = "threshold"

	// Billing's hosted documents. Billing issues the invoice and receipts;
	// commerce's messages link them and never stand in for them. Empty
	// while billing has not issued the document.
	VarInvoiceURL = "invoice_url"
	VarReceiptURL = "receipt_url"

	// Layaway plans. The progress line reads "KES 6,000 of 12,000 paid ·
	// next KES 3,000 due 18 Dec"; the schedule link is the plan's hosted
	// invoice. Both are empty for an order not sold on layaway.
	VarLayawayProgress = "layaway_progress"
	VarScheduleURL     = "schedule_url"
	VarGraceEnds       = "grace_ends"
	VarRefundDue       = "refund_due"
	VarFee             = "fee"
)

//nolint:gochecknoglobals // template registry is declared once at package init
var registry = notification.NewRegistry(Owner)

//nolint:gochecknoinits // registers the immutable template catalogue
func init() {
	for _, name := range []string{
		OrderPlacedBuyer, OrderPlacedSeller, OrderPaidBuyer, OrderPaidSeller, OrderPaymentExpired,
		OrderCancelledBuyer, OrderCancelledSeller, OrderShipped, OrderDelivered, LedgerDayPosted,
		InstalmentReceivedBuyer, InstalmentReceivedSeller, PaymentThresholdSeller,
		BalanceOverdueBuyer, BalanceOverdueSeller,
		LayawayReminderBuyer, LayawayMissedBuyer, LayawayEndedBuyer,
	} {
		if err := notification.ValidateName(name); err != nil {
			panic(err)
		}
	}
	registry.MustAdd(instalmentTemplates()...)
	registry.MustAdd(layawayTemplates()...)
	registry.MustAdd(
		notification.New(OrderPlacedBuyer,
			"Order {{.order_number}} at {{.shop_name}}",
			"{{.shop_name}}: order {{.order_number}} received, {{.currency}} {{.amount}}. Pay here: {{.checkout_url}}",
			"Thank you for your order {{.order_number}} at {{.shop_name}}.\n\n"+
				"Total: {{.currency}} {{.amount}}\n\n"+
				"Complete payment to reserve your items: {{.checkout_url}}\n"+
				"{{if .layaway_progress}}\nLayaway: {{.layaway_progress}}\n{{end}}"+
				"{{if .schedule_url}}Your payment schedule: {{.schedule_url}}\n{{end}}"+
				"{{if .invoice_url}}\nYour invoice: {{.invoice_url}}\n{{end}}",
			VarShopName, VarOrderNumber, VarAmount, VarCurrency, VarCheckoutURL, VarInvoiceURL,
			VarLayawayProgress, VarScheduleURL),
		notification.New(OrderPlacedSeller,
			"New order {{.order_number}}",
			"{{.shop_name}}: new order {{.order_number}} for {{.currency}} {{.amount}} awaiting payment.",
			"A new order {{.order_number}} for {{.currency}} {{.amount}} was placed at {{.shop_name}} "+
				"and is awaiting payment.\n",
			VarShopName, VarOrderNumber, VarAmount, VarCurrency),
		notification.New(
			OrderPaidBuyer,
			"Payment received for {{.order_number}}",
			"{{.shop_name}}: order {{.order_number}} is paid in full ({{.currency}} {{.amount}}). We are preparing it."+
				"{{if .receipt_url}} Receipt: {{.receipt_url}}{{end}}",
			"Order {{.order_number}} at {{.shop_name}} is paid in full ({{.currency}} {{.amount}}). "+
				"Your order is now being prepared.\n"+
				"{{if .layaway_progress}}\nLayaway: {{.layaway_progress}}\n{{end}}"+
				"{{if .schedule_url}}Your payment schedule: {{.schedule_url}}\n{{end}}"+
				"{{if .receipt_url}}\nYour receipt: {{.receipt_url}}\n{{end}}",
			VarShopName,
			VarOrderNumber,
			VarAmount,
			VarCurrency,
			VarReceiptURL,
			VarLayawayProgress,
			VarScheduleURL,
		),
		notification.New(OrderPaidSeller,
			"Order {{.order_number}} paid",
			"{{.shop_name}}: order {{.order_number}} paid, {{.currency}} {{.amount}}. Ready to fulfil.",
			"Order {{.order_number}} at {{.shop_name}} has been paid ({{.currency}} {{.amount}}) "+
				"and is ready to fulfil.\n",
			VarShopName, VarOrderNumber, VarAmount, VarCurrency),
		notification.New(OrderPaymentExpired,
			"Order {{.order_number}} expired",
			"{{.shop_name}}: order {{.order_number}} was not paid in time and has been released.",
			"Order {{.order_number}} at {{.shop_name}} was not paid within the payment window, "+
				"so the items have been released back to stock. You can place a new order any time.\n",
			VarShopName, VarOrderNumber),
		notification.New(OrderCancelledBuyer,
			"Order {{.order_number}} cancelled",
			"{{.shop_name}}: order {{.order_number}} was cancelled. {{.reason}}",
			"Order {{.order_number}} at {{.shop_name}} has been cancelled.\n\nReason: {{.reason}}\n",
			VarShopName, VarOrderNumber, VarReason),
		notification.New(OrderCancelledSeller,
			"Order {{.order_number}} cancelled",
			"{{.shop_name}}: order {{.order_number}} cancelled. {{.reason}}",
			"Order {{.order_number}} at {{.shop_name}} was cancelled.\n\nReason: {{.reason}}\n",
			VarShopName, VarOrderNumber, VarReason),
		notification.New(OrderShipped,
			"Order {{.order_number}} shipped",
			"{{.shop_name}}: order {{.order_number}} shipped via {{.carrier}} {{.tracking_number}}.",
			"Your order {{.order_number}} from {{.shop_name}} is on its way.\n\n"+
				"Carrier: {{.carrier}}\nTracking: {{.tracking_number}}\n",
			VarShopName, VarOrderNumber, VarCarrier, VarTracking),
		notification.New(OrderDelivered,
			"Order {{.order_number}} delivered",
			"{{.shop_name}}: order {{.order_number}} was delivered. Thank you!",
			"Your order {{.order_number}} from {{.shop_name}} has been delivered. Thank you for shopping with us.\n",
			VarShopName, VarOrderNumber),
		notification.New(
			LedgerDayPosted,
			"{{.shop_name}} daily takings for {{.trading_day}}",
			"{{.shop_name}} {{.trading_day}}: {{.order_count}} orders, sales {{.currency}} {{.sales_amount}}, refunds {{.currency}} {{.refund_amount}}.",
			"Daily takings for {{.shop_name}} on {{.trading_day}} have been posted to the ledger.\n\n"+
				"Orders: {{.order_count}}\nSales: {{.currency}} {{.sales_amount}}\nRefunds: {{.currency}} {{.refund_amount}}\n",
			VarShopName,
			VarTradingDay,
			VarOrderCount,
			VarCurrency,
			VarSalesAmount,
			VarRefundAmount,
		),
	)
}

// Registry returns the template catalogue for setup-time registration.
func Registry() *notification.Registry { return registry }

// instalmentTemplates are the messages for orders paid in instalments.
func instalmentTemplates() []notification.Template {
	return []notification.Template{
		notification.New(
			InstalmentReceivedBuyer,
			"Payment received for {{.order_number}}",
			"{{.shop_name}}: {{.currency}} {{.payment_amount}} received for order {{.order_number}}. "+
				"{{if .layaway_progress}}Layaway: {{.layaway_progress}}.{{else}}"+
				"Paid {{.amount_paid}} of {{.amount}}, balance {{.balance}}{{if .balance_due}} due {{.balance_due}}{{end}}.{{end}}"+
				"{{if .schedule_url}} Schedule: {{.schedule_url}}{{end}}"+
				"{{if .receipt_url}} Receipt: {{.receipt_url}}{{end}}",
			"We received {{.currency}} {{.payment_amount}} for order {{.order_number}} at {{.shop_name}}.\n\n"+
				"{{if .layaway_progress}}Layaway: {{.layaway_progress}}\n{{else}}"+
				"Paid so far: {{.currency}} {{.amount_paid}} of {{.amount}}\n"+
				"Balance: {{.currency}} {{.balance}}\n"+
				"{{if .balance_due}}Please pay the balance by {{.balance_due}}.\n{{end}}{{end}}"+
				"{{if .schedule_url}}Your payment schedule: {{.schedule_url}}\n{{end}}"+
				"{{if .receipt_url}}\nYour receipt: {{.receipt_url}}\n{{end}}",
			VarShopName,
			VarOrderNumber,
			VarAmount,
			VarCurrency,
			VarPaymentAmount,
			VarAmountPaid,
			VarBalance,
			VarBalanceDue,
			VarReceiptURL,
			VarLayawayProgress,
			VarScheduleURL,
		),
		notification.New(
			InstalmentReceivedSeller,
			"Instalment on order {{.order_number}}",
			"{{.shop_name}}: {{.currency}} {{.payment_amount}} paid on order {{.order_number}}, "+
				"{{.amount_paid}} of {{.amount}} so far.",
			"An instalment of {{.currency}} {{.payment_amount}} was paid on order {{.order_number}} at {{.shop_name}}.\n\n"+
				"Paid so far: {{.currency}} {{.amount_paid}} of {{.amount}}\nBalance: {{.currency}} {{.balance}}\n",
			VarShopName,
			VarOrderNumber,
			VarAmount,
			VarCurrency,
			VarPaymentAmount,
			VarAmountPaid,
			VarBalance,
		),
		notification.New(
			PaymentThresholdSeller,
			"Order {{.order_number}} is {{.threshold}}% paid",
			"{{.shop_name}}: order {{.order_number}} reached {{.threshold}}% paid ({{.currency}} {{.amount_paid}} of {{.amount}}).",
			"Order {{.order_number}} at {{.shop_name}} has reached {{.threshold}}% paid.\n\n"+
				"Paid so far: {{.currency}} {{.amount_paid}} of {{.amount}}\nBalance: {{.currency}} {{.balance}}\n",
			VarShopName,
			VarOrderNumber,
			VarAmount,
			VarCurrency,
			VarAmountPaid,
			VarBalance,
			VarThreshold,
		),
		notification.New(
			BalanceOverdueBuyer,
			"Balance overdue on {{.order_number}}",
			"{{.shop_name}}: the balance of {{.currency}} {{.balance}} on order {{.order_number}} was due {{.balance_due}}.",
			"The balance of {{.currency}} {{.balance}} on order {{.order_number}} at {{.shop_name}} "+
				"was due on {{.balance_due}}.\n\nPaid so far: {{.currency}} {{.amount_paid}} of {{.amount}}\n",
			VarShopName,
			VarOrderNumber,
			VarAmount,
			VarCurrency,
			VarAmountPaid,
			VarBalance,
			VarBalanceDue,
		),
		notification.New(BalanceOverdueSeller,
			"Balance overdue on {{.order_number}}",
			"{{.shop_name}}: order {{.order_number}} is overdue with {{.currency}} {{.balance}} unpaid.",
			"Order {{.order_number}} at {{.shop_name}} passed its balance deadline ({{.balance_due}}) "+
				"with {{.currency}} {{.balance}} unpaid.\n",
			VarShopName, VarOrderNumber, VarAmount, VarCurrency, VarAmountPaid, VarBalance, VarBalanceDue),
	}
}

// layawayTemplates are the buyer's messages about their layaway plan, sent
// from the plan state commerce reads from billing.
func layawayTemplates() []notification.Template {
	return []notification.Template{
		notification.New(
			LayawayReminderBuyer,
			"Layaway payment due soon for {{.order_number}}",
			"{{.shop_name}}: layaway order {{.order_number}}: {{.layaway_progress}}.{{if .schedule_url}} {{.schedule_url}}{{end}}",
			"A payment on your layaway plan for order {{.order_number}} at {{.shop_name}} is due soon.\n\n"+
				"{{.layaway_progress}}\n"+
				"{{if .schedule_url}}\nYour payment schedule: {{.schedule_url}}\n{{end}}",
			VarShopName,
			VarOrderNumber,
			VarLayawayProgress,
			VarScheduleURL,
		),
		notification.New(
			LayawayMissedBuyer,
			"Layaway payment missed on {{.order_number}}",
			"{{.shop_name}}: a layaway payment on order {{.order_number}} was missed. "+
				"Pay by {{.grace_ends}} to keep your plan. {{.layaway_progress}}."+
				"{{if .schedule_url}} {{.schedule_url}}{{end}}",
			"A payment on your layaway plan for order {{.order_number}} at {{.shop_name}} was not made on time.\n\n"+
				"Pay by {{.grace_ends}} to keep your plan and your reserved items.\n\n"+
				"{{.layaway_progress}}\n"+
				"{{if .schedule_url}}\nYour payment schedule: {{.schedule_url}}\n{{end}}",
			VarShopName, VarOrderNumber, VarLayawayProgress, VarScheduleURL, VarGraceEnds,
		),
		notification.New(
			LayawayEndedBuyer,
			"Layaway plan ended for {{.order_number}}",
			"{{.shop_name}}: your layaway plan for order {{.order_number}} has ended ({{.reason}}). "+
				"{{.currency}} {{.refund_due}} will be refunded to you{{if .fee}}; a fee of {{.currency}} {{.fee}} was kept{{end}}.",
			"Your layaway plan for order {{.order_number}} at {{.shop_name}} has ended.\n\n"+
				"Reason: {{.reason}}\n\n"+
				"{{.currency}} {{.refund_due}} will be refunded to you."+
				"{{if .fee}} A cancellation fee of {{.currency}} {{.fee}} was kept.{{end}}\n"+
				"The reserved items have been released.\n",
			VarShopName, VarOrderNumber, VarCurrency, VarReason, VarRefundDue, VarFee,
		),
	}
}
