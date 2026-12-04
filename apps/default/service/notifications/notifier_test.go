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

package notifications_test

import (
	"context"
	"testing"
	"time"

	notificationv1 "buf.build/gen/go/antinvestor/notification/protocolbuffers/go/notification/v1"
	"github.com/antinvestor/common/notification"
	"github.com/stretchr/testify/require"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
	"github.com/antinvestor/service-commerce/apps/default/service/notifications"
	"github.com/antinvestor/service-commerce/pkg/messages"
)

type capturingSender struct {
	sent []*notificationv1.Notification
}

func (c *capturingSender) Send(_ context.Context, n *notificationv1.Notification) error {
	c.sent = append(c.sent, n)
	return nil
}

// Every message the notifier sends must name a registered template and carry
// every variable that template renders, so a sync'd template and the code
// that fills it can never drift apart unnoticed.
func TestNotifierPayloadsMatchTemplates(t *testing.T) {
	t.Parallel()
	sender := &capturingSender{}
	n := notifications.New(sender)
	ctx := context.Background()

	due := time.Date(2026, 10, 6, 0, 0, 0, 0, time.UTC)
	shop := &models.Shop{Name: "Duka", ContactID: "seller-contact"}
	order := &models.Order{
		OrderNumber: "ORD-000001", ProfileID: "buyer", ContactID: "buyer-contact",
		TotalCurrency: "KES", TotalUnits: 21, AmountPaidNanos: 7_000_000_000, BalanceDueAt: &due,
		CheckoutURL: "https://pay.example/c/1",
	}
	payment := &models.OrderPayment{AmountNanos: 7_000_000_000}
	fulfilment := &models.Fulfilment{Carrier: "G4S", TrackingNumber: "T-1"}
	posting := &models.LedgerPosting{TradingDay: "2026-09-29", Currency: "KES", SalesNanos: 21_000_000_000}

	n.OrderPlaced(ctx, shop, order)
	n.OrderPaid(ctx, shop, order, payment)
	n.OrderPaymentExpired(ctx, shop, order)
	n.OrderCancelled(ctx, shop, order, "out of stock")
	n.OrderShipped(ctx, shop, order, fulfilment)
	n.OrderDelivered(ctx, shop, order)
	n.LedgerDayPosted(ctx, shop, posting)
	n.InstalmentReceived(ctx, shop, order, payment)
	n.PaymentThresholdReached(ctx, shop, order, 50)
	n.BalanceOverdue(ctx, shop, order)
	n.LayawayReminder(ctx, shop, layawayOrder())
	n.LayawayMissed(ctx, shop, layawayOrder())
	n.LayawayEnded(ctx, shop, layawayOrder(), "layaway cancelled")
	n.InstalmentReceived(ctx, shop, layawayOrder(), payment)

	reg := messages.Registry()
	used := map[string]bool{}
	for _, msg := range sender.sent {
		tpl, ok := reg.Lookup(msg.GetTemplate())
		require.True(t, ok, "unregistered template %s", msg.GetTemplate())
		used[msg.GetTemplate()] = true

		vars := msg.GetPayload().AsMap()
		for _, channel := range []string{notification.ChannelSMS, notification.ChannelEmail} {
			out, err := tpl.Render(channel, vars)
			require.NoError(t, err)
			require.NotContains(t, out, "<no value>", "%s/%s", tpl.Name, channel)
		}
		require.NotEmpty(t, msg.GetRecipient().GetContactId()+msg.GetRecipient().GetProfileId())
	}
	require.Len(t, used, reg.Len(), "every registered template is sent by some notifier method")
}

func TestNotifierWithoutSenderIsSilent(t *testing.T) {
	t.Parallel()
	require.NotPanics(t, func() {
		notifications.New(nil).OrderPaid(context.Background(), &models.Shop{}, &models.Order{}, nil)
	})
}

// A storefront guest's contact is only what someone typed; nothing is sent
// to it until money has been paid towards the order. The seller still
// hears of the order.
func TestGuestHearsNothingUntilTheyPay(t *testing.T) {
	t.Parallel()
	sender := &capturingSender{}
	n := notifications.New(sender)
	ctx := context.Background()
	shop := &models.Shop{Name: "Duka", ContactID: "seller-contact"}
	order := &models.Order{
		OrderNumber: "ORD-000002", ProfileID: "guest", ContactID: "typed-contact", Guest: true,
		TotalCurrency: "KES", TotalUnits: 21, CheckoutURL: "https://pay.example/c/2",
	}

	n.OrderPlaced(ctx, shop, order)
	n.OrderPaymentExpired(ctx, shop, order)
	n.OrderCancelled(ctx, shop, order, "expired")
	for _, msg := range sender.sent {
		require.Equal(t, "seller-contact", msg.GetRecipient().GetContactId(), msg.GetTemplate())
		require.Empty(t, msg.GetRecipient().GetProfileId(), msg.GetTemplate())
	}

	sender.sent = nil
	order.AmountPaidNanos = 21_000_000_000
	n.OrderPaid(ctx, shop, order, nil)
	var toBuyer int
	for _, msg := range sender.sent {
		if msg.GetRecipient().GetProfileId() == "guest" {
			toBuyer++
		}
	}
	require.Equal(t, 1, toBuyer, "once paid, the buyer hears of it")
}

// Billing issues the invoice and receipts; the buyer's messages link them
// when billing has issued them, and read cleanly when it has not.
func TestBuyerMessagesLinkBillingDocuments(t *testing.T) {
	t.Parallel()
	shop := &models.Shop{Name: "Duka", ContactID: "seller-contact"}
	order := &models.Order{
		OrderNumber: "ORD-000003", ProfileID: "buyer", TotalCurrency: "KES", TotalUnits: 21,
		AmountPaidNanos: 7_000_000_000, CheckoutURL: "https://pay.example/c/3",
		BillingInvoiceURL: "https://pay.example/d/invoice-3",
	}
	paid := &models.OrderPayment{AmountNanos: 7_000_000_000, ReceiptURL: "https://pay.example/d/receipt-3"}

	cases := []struct {
		name     string
		template string
		send     func(notifications.Notifier, *models.Order, *models.OrderPayment)
		link     string
	}{
		{
			name: "placed links the invoice", template: messages.OrderPlacedBuyer, link: order.BillingInvoiceURL,
			send: func(n notifications.Notifier, o *models.Order, _ *models.OrderPayment) {
				n.OrderPlaced(context.Background(), shop, o)
			},
		},
		{
			name: "paid links the receipt", template: messages.OrderPaidBuyer, link: paid.ReceiptURL,
			send: func(n notifications.Notifier, o *models.Order, p *models.OrderPayment) {
				n.OrderPaid(context.Background(), shop, o, p)
			},
		},
		{
			name: "instalment links the receipt", template: messages.InstalmentReceivedBuyer, link: paid.ReceiptURL,
			send: func(n notifications.Notifier, o *models.Order, p *models.OrderPayment) {
				n.InstalmentReceived(context.Background(), shop, o, p)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			render := func(o *models.Order, p *models.OrderPayment) string {
				sender := &capturingSender{}
				tc.send(notifications.New(sender), o, p)
				for _, msg := range sender.sent {
					if msg.GetTemplate() != tc.template {
						continue
					}
					tpl, ok := messages.Registry().Lookup(tc.template)
					require.True(t, ok)
					out, err := tpl.Render(notification.ChannelEmail, msg.GetPayload().AsMap())
					require.NoError(t, err)
					return out
				}
				t.Fatalf("%s was not sent", tc.template)
				return ""
			}

			require.Contains(t, render(order, paid), tc.link)

			without := *order
			without.BillingInvoiceURL = ""
			out := render(&without, &models.OrderPayment{AmountNanos: paid.AmountNanos})
			require.NotContains(t, out, "https://pay.example/d/")
			require.NotContains(t, out, "<no value>")
			require.NotContains(t, out, "Your invoice")
			require.NotContains(t, out, "Your receipt")
		})
	}
}

// layawayOrder is the worked example of the layaway design (§5): KES
// 12,000, KES 6,000 paid, next KES 3,000 due 18 Dec.
func layawayOrder() *models.Order {
	next := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	grace := next.AddDate(0, 0, 7)
	return &models.Order{
		OrderNumber: "ORD-000002", ProfileID: "buyer", ContactID: "buyer-contact",
		TotalCurrency: "KES", TotalUnits: 12_000, AmountPaidNanos: 6_000_000_000_000,
		Layaway: true, LayawayStatus: models.LayawayActive, LayawayPaidNanos: 6_000_000_000_000,
		LayawayNextMinimumNanos: 3_000_000_000_000, LayawayNextDueAt: &next, LayawayGraceEndsAt: &grace,
		LayawayRefundDueNanos: 6_000_000_000_000, BillingInvoiceURL: "https://pay.example/d/inv_1",
	}
}

func TestLayawayProgressLine(t *testing.T) {
	t.Parallel()
	order := layawayOrder()
	require.Equal(t, "KES 6,000 of 12,000 paid · next KES 3,000 due 18 Dec", notifications.LayawayProgress(order))

	order.LayawayStatus = models.LayawayCompleted
	order.LayawayPaidNanos = 12_000_000_000_000
	require.Equal(t, "KES 12,000 of 12,000 paid · paid in full", notifications.LayawayProgress(order))

	for nanos, want := range map[int64]string{
		0: "0", 2_666_670_000_000: "2,666.67", 1_000_000_000_000_000: "1,000,000", 999_000_000_000: "999",
		-1_500_500_000_000: "-1,500.50",
	} {
		require.Equal(t, want, notifications.HumanAmount(nanos))
	}
}

// The buyer's instalment message on a layaway order carries the progress
// line and the schedule link.
func TestLayawayInstalmentMessageCarriesProgress(t *testing.T) {
	t.Parallel()
	sender := &capturingSender{}
	notifications.New(sender).InstalmentReceived(context.Background(), &models.Shop{Name: "Duka"},
		layawayOrder(), &models.OrderPayment{AmountNanos: 3_000_000_000_000})
	require.NotEmpty(t, sender.sent)
	vars := sender.sent[0].GetPayload().AsMap()
	require.Equal(t, "KES 6,000 of 12,000 paid · next KES 3,000 due 18 Dec", vars[messages.VarLayawayProgress])
	require.Equal(t, "https://pay.example/d/inv_1", vars[messages.VarScheduleURL])
	tpl, _ := messages.Registry().Lookup(sender.sent[0].GetTemplate())
	out, err := tpl.Render(notification.ChannelSMS, vars)
	require.NoError(t, err)
	require.Contains(t, out, "Layaway: KES 6,000 of 12,000 paid · next KES 3,000 due 18 Dec.")
}
