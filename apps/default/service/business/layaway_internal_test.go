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
	"testing"
	"time"

	billingv1 "buf.build/gen/go/antinvestor/billing/protocolbuffers/go/v1"
	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"connectrpc.com/connect/v2"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

const (
	weeklyF      = int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY)
	fortnightlyF = int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_FORTNIGHTLY)
	monthlyF     = int32(commercev1.LayawayFrequency_LAYAWAY_FREQUENCY_MONTHLY)
)

func offerPolicy(offer *models.LayawayOffer) *models.PaymentPolicy {
	return &models.PaymentPolicy{Layaway: offer}
}

func TestOrderPolicy_LayawayMerge(t *testing.T) {
	t.Parallel()

	shopOffer := &models.LayawayOffer{Enabled: true, Frequencies: []int32{weeklyF, monthlyF}, AllowFlexible: true}
	cases := []struct {
		name  string
		shop  *models.PaymentPolicy
		lines []*models.PaymentPolicy
		want  *models.LayawayOffer
	}{
		{
			name: "every line on the shop's offer", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{nil, nil}, want: shopOffer,
		},
		{
			name: "an override without layaway inherits the shop's", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{{AllowInstalments: true}, nil}, want: shopOffer,
		},
		{
			name: "an override that turns it off wins", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{offerPolicy(&models.LayawayOffer{Enabled: false}), nil},
		},
		{
			name: "a line of a shop without layaway", shop: nil,
			lines: []*models.PaymentPolicy{offerPolicy(shopOffer), nil},
		},
		{
			name: "lists intersect", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{
				offerPolicy(&models.LayawayOffer{
					Enabled: true, Frequencies: []int32{monthlyF, fortnightlyF},
					InstalmentOptions: []int32{3, 4, 6},
				}),
				offerPolicy(
					&models.LayawayOffer{Enabled: true, InstalmentOptions: []int32{4, 6, 8}, AllowFlexible: true},
				),
			},
			want: &models.LayawayOffer{
				Enabled: true, Frequencies: []int32{monthlyF, fortnightlyF}, InstalmentOptions: []int32{4, 6},
			},
		},
		{
			name: "an empty list offers everything", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{
				offerPolicy(&models.LayawayOffer{Enabled: true}),
				offerPolicy(&models.LayawayOffer{Enabled: true, Frequencies: []int32{weeklyF}}),
			},
			want: &models.LayawayOffer{Enabled: true, Frequencies: []int32{weeklyF}},
		},
		{
			name: "two lists sharing nothing mean no layaway", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{
				offerPolicy(&models.LayawayOffer{Enabled: true, InstalmentOptions: []int32{3}}),
				offerPolicy(&models.LayawayOffer{Enabled: true, InstalmentOptions: []int32{4}}),
			},
		},
		{
			name: "frequencies sharing nothing", shop: offerPolicy(shopOffer),
			lines: []*models.PaymentPolicy{
				offerPolicy(&models.LayawayOffer{Enabled: true, Frequencies: []int32{weeklyF}}),
				offerPolicy(&models.LayawayOffer{Enabled: true, Frequencies: []int32{monthlyF}}),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			merged := orderPolicy(&models.Shop{PaymentPolicy: tc.shop}, tc.lines)
			var got *models.LayawayOffer
			if merged != nil {
				got = merged.Layaway
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestLayawaySnapshotForcesTheLayawayRules(t *testing.T) {
	t.Parallel()
	in := &models.PaymentPolicy{
		MinDepositPercent: 30, FulfilAtPercent: 50, CancelWhenOverdue: true, BalanceDueDays: 7,
		Layaway: &models.LayawayOffer{Enabled: true},
	}
	out := layawaySnapshot(in)
	require.True(t, out.AllowInstalments)
	require.Equal(t, int32(100), fulfilMark(out), "never released before paid in full")
	require.False(t, out.CancelWhenOverdue)
	require.Zero(t, out.BalanceDueDays)
	require.Equal(t, int32(30), out.MinDepositPercent)
	require.Equal(t, int32(50), in.FulfilAtPercent, "the line policy is not changed")
	require.True(t, layawaySnapshot(nil).AllowInstalments)
}

func TestValidateLayawayOffer(t *testing.T) {
	t.Parallel()
	freq := func(f ...commercev1.LayawayFrequency) []commercev1.LayawayFrequency { return f }
	cases := []struct {
		name  string
		offer *commercev1.LayawayOffer
		ok    bool
	}{
		{"none", nil, true},
		{
			"all",
			&commercev1.LayawayOffer{Enabled: true, Frequencies: freq(1, 2, 3), InstalmentOptions: []int32{2, 24}},
			true,
		},
		{"unspecified frequency", &commercev1.LayawayOffer{Frequencies: freq(0)}, false},
		{"unknown frequency", &commercev1.LayawayOffer{Frequencies: freq(4)}, false},
		{"repeated frequency", &commercev1.LayawayOffer{Frequencies: freq(1, 1)}, false},
		{"one instalment", &commercev1.LayawayOffer{InstalmentOptions: []int32{1}}, false},
		{"25 instalments", &commercev1.LayawayOffer{InstalmentOptions: []int32{25}}, false},
		{"repeated option", &commercev1.LayawayOffer{InstalmentOptions: []int32{3, 3}}, false},
		{"too many options", &commercev1.LayawayOffer{InstalmentOptions: []int32{2, 3, 4, 5, 6, 7, 8, 9, 10}}, false},
	}
	for _, tc := range cases {
		err := validatePaymentPolicy(&commercev1.PaymentPolicy{Layaway: tc.offer})
		if tc.ok {
			require.NoError(t, err, tc.name)
		} else {
			require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err), tc.name)
		}
	}
}

func TestLayawayDeposit(t *testing.T) {
	t.Parallel()
	const total = int64(42_000_000_000)
	policy := &models.PaymentPolicy{MinDepositPercent: 25}
	choice := func(m *commonv1.Money) *commercev1.LayawayChoice { return &commercev1.LayawayChoice{Deposit: m} }

	got, err := layawayDeposit(choice(nil), policy, "USD", total)
	require.NoError(t, err)
	require.Equal(t, int64(10_500_000_000), got, "raised to the order policy's minimum")
	got, err = layawayDeposit(
		choice(&commonv1.Money{CurrencyCode: "usd", Units: 20, Nanos: 4_000_000}),
		policy,
		"USD",
		total,
	)
	require.NoError(t, err)
	require.Equal(t, int64(20_000_000_000), got, "rounded to the cent")
	_, err = layawayDeposit(choice(&commonv1.Money{CurrencyCode: "KES", Units: 20}), policy, "USD", total)
	require.ErrorIs(t, err, ErrLayawayRefused)
	_, err = layawayDeposit(choice(&commonv1.Money{CurrencyCode: "USD", Units: 42}), policy, "USD", total)
	require.ErrorIs(t, err, ErrLayawayRefused, "the whole order is not layaway")
}

func TestDepositWindowCoversTheSession(t *testing.T) {
	t.Parallel()
	require.Equal(t, int32(1), depositWindowHours(30*time.Minute))
	require.Equal(t, int32(2), depositWindowHours(45*time.Minute))
	require.Equal(t, int32(25), depositWindowHours(24*time.Hour))
	require.Equal(t, int32(720), depositWindowHours(90*24*time.Hour))
}

func TestApplyLayawayPlanKeepsThePolicySnapshot(t *testing.T) {
	t.Parallel()
	due := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	order := &models.Order{
		Layaway: true, TotalCurrency: "KES", TotalUnits: 12_000,
		LayawayPlan: &models.LayawayPlan{CustomerCanCancel: true, CancellationFeePercent: 5},
	}
	kes := func(units int64) *commonv1.Money { return &commonv1.Money{CurrencyCode: "KES", Units: units} }
	applyLayawayPlan(order, billingv1.LayawayPlan_builder{
		Status: billingv1.LayawayStatus_LAYAWAY_STATUS_ACTIVE, Entries: 2, EntriesPaid: 1, GraceDays: 7,
		Paid: kes(6000), Balance: kes(6000), NextMinimum: kes(6000),
		Terms: billingv1.LayawayTerms_builder{Frequency: billingv1.LayawayFrequency_LAYAWAY_FREQUENCY_WEEKLY}.Build(),
		Schedule: []*billingv1.LayawayEntry{
			billingv1.LayawayEntry_builder{Number: 1, Amount: kes(6000), Cumulative: kes(6000),
				Status: billingv1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID}.Build(),
			billingv1.LayawayEntry_builder{Number: 2, Amount: kes(6000), Cumulative: kes(12000)}.Build(),
		},
	}.Build())
	order.LayawayPlan.Schedule[1].DueAt = due
	require.Equal(t, models.LayawayActive, order.LayawayStatus)
	require.Equal(t, int64(6_000_000_000_000), order.LayawayPaidNanos)
	require.True(t, order.LayawayPlan.CustomerCanCancel)
	require.Equal(t, int32(5), order.LayawayPlan.CancellationFeePercent)
	require.Equal(t, due.AddDate(0, 0, 7), order.LayawayPlan.ReservedUntil())
	api := order.LayawayToAPI()
	require.Equal(t, int32(50), api.GetPaidPercent())
	require.Equal(t, commercev1.LayawayEntryStatus_LAYAWAY_ENTRY_STATUS_PAID, api.GetSchedule()[0].GetStatus())

	// Paid in full only shows 100 once billing says the plan completed.
	order.LayawayPaidNanos = order.TotalNanosValue()
	require.Equal(t, int32(99), order.LayawayPaidPercent())
	order.LayawayStatus = models.LayawayCompleted
	require.Equal(t, int32(100), order.LayawayPaidPercent())

	snapshotLayawayPolicy(order, billingv1.LayawayPolicy_builder{CustomerCancel: proto.Bool(false)}.Build())
	require.False(t, order.LayawayPlan.CustomerCanCancel)
}

func TestNextLayawayStatusNeverRestartsAFinishedPlan(t *testing.T) {
	t.Parallel()
	require.Equal(t, models.LayawayActive, nextLayawayStatus(models.LayawayAwaitingDeposit, models.LayawayActive))
	require.Equal(t, models.LayawayOverdue, nextLayawayStatus(models.LayawayActive, models.LayawayOverdue))
	require.Equal(t, models.LayawayActive, nextLayawayStatus(models.LayawayOverdue, models.LayawayActive))
	require.Equal(t, models.LayawayCompleted, nextLayawayStatus(models.LayawayCompleted, models.LayawayActive),
		"billing has not receipted the last payment yet")
	require.Equal(t, models.LayawayForfeited, nextLayawayStatus(models.LayawayForfeited, models.LayawayOverdue))
	require.Equal(t, models.LayawayCompleted, nextLayawayStatus(models.LayawayCompleted, models.LayawayForfeited),
		"a plan commerce saw paid in full is for staff, never ended by the sweep")
	require.Equal(t, models.LayawayCancelled, nextLayawayStatus(models.LayawayActive, models.LayawayCancelled))
	require.Equal(t, models.LayawayActive, nextLayawayStatus(0, models.LayawayActive))
}
