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

package models

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// Layaway plan statuses, mirroring commercev1.LayawayStatus (and billing's
// LayawayStatus, which has the same values).
const (
	LayawayAwaitingDeposit = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_AWAITING_DEPOSIT)
	LayawayActive          = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_ACTIVE)
	LayawayOverdue         = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_OVERDUE)
	LayawayCompleted       = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_COMPLETED)
	LayawayLapsed          = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_LAPSED)
	LayawayCancelled       = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_CANCELLED)
	LayawayForfeited       = int32(commercev1.LayawayStatus_LAYAWAY_STATUS_FORFEITED)
)

// LayawayRunning reports whether a plan in status still takes payments.
func LayawayRunning(status int32) bool {
	return status == LayawayAwaitingDeposit || status == LayawayActive || status == LayawayOverdue
}

// LayawayEnded reports whether a plan in status ended without completing
// after money was taken: the money paid, less any fee, is owed back.
func LayawayEnded(status int32) bool {
	return status == LayawayCancelled || status == LayawayForfeited
}

// LayawayClosed reports whether a plan in status no longer takes money:
// it ended early or lapsed. A payment that lands anyway is owed back.
func LayawayClosed(status int32) bool {
	return LayawayEnded(status) || status == LayawayLapsed
}

// LayawayOffer is the stored form of commercev1.LayawayOffer.
type LayawayOffer struct {
	Enabled           bool    `json:"enabled,omitempty"`
	Frequencies       []int32 `json:"frequencies,omitempty"`
	InstalmentOptions []int32 `json:"instalment_options,omitempty"`
	AllowFlexible     bool    `json:"allow_flexible,omitempty"`
}

// LayawayOfferFromAPI converts the API form; nil stays nil. Lists are sorted
// and deduplicated.
func LayawayOfferFromAPI(o *commercev1.LayawayOffer) *LayawayOffer {
	if o == nil {
		return nil
	}
	frequencies := make([]int32, 0, len(o.GetFrequencies()))
	for _, f := range o.GetFrequencies() {
		frequencies = append(frequencies, int32(f))
	}
	return &LayawayOffer{
		Enabled:           o.GetEnabled(),
		Frequencies:       sortedUnique(frequencies),
		InstalmentOptions: sortedUnique(slices.Clone(o.GetInstalmentOptions())),
		AllowFlexible:     o.GetAllowFlexible(),
	}
}

// ToAPI converts to the API form; nil stays nil.
func (o *LayawayOffer) ToAPI() *commercev1.LayawayOffer {
	if o == nil {
		return nil
	}
	frequencies := make([]commercev1.LayawayFrequency, 0, len(o.Frequencies))
	for _, f := range o.Frequencies {
		frequencies = append(frequencies, commercev1.LayawayFrequency(f))
	}
	return &commercev1.LayawayOffer{
		Enabled:           o.Enabled,
		Frequencies:       frequencies,
		InstalmentOptions: slices.Clone(o.InstalmentOptions),
		AllowFlexible:     o.AllowFlexible,
	}
}

func sortedUnique(values []int32) []int32 {
	if len(values) == 0 {
		return nil
	}
	slices.Sort(values)
	return slices.Compact(values)
}

// LayawayTerms is the plan a buyer chose when ordering on layaway.
type LayawayTerms struct {
	Frequency   int32 `json:"frequency"`
	Instalments int32 `json:"instalments"`
	// DepositNanos is the deposit asked of billing: the buyer's, raised to
	// the order policy's minimum. Billing may raise it to its own minimum.
	DepositNanos int64 `json:"deposit_nanos,omitempty"`
	Flexible     bool  `json:"flexible,omitempty"`
	// DepositWindowHours is how long billing waits for the deposit before
	// the plan lapses: the order's payment window.
	DepositWindowHours int32 `json:"deposit_window_hours,omitempty"`
}

func (*LayawayTerms) GormDataType() string { return gormJSONB }

func (*LayawayTerms) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	return jsonColumnType(db)
}

func (t *LayawayTerms) Value() (driver.Value, error) { return jsonValue(t, t == nil) }

func (t *LayawayTerms) Scan(value any) error { return jsonScan(value, t) }

// LayawayEntry is one scheduled payment of a plan, as billing last reported
// it.
type LayawayEntry struct {
	Number          int32     `json:"n"`
	DueAt           time.Time `json:"due_at"`
	AmountNanos     int64     `json:"amount_nanos"`
	CumulativeNanos int64     `json:"cumulative_nanos"`
	Status          int32     `json:"status"`
}

// LayawayPlan is the snapshot of an order's plan billing last reported,
// besides the columns lists and sweeps query.
type LayawayPlan struct {
	Frequency       int32          `json:"frequency,omitempty"`
	Entries         int32          `json:"entries,omitempty"`
	EntriesPaid     int32          `json:"entries_paid,omitempty"`
	Flexible        bool           `json:"flexible,omitempty"`
	GraceDays       int32          `json:"grace_days,omitempty"`
	MinPaymentNanos int64          `json:"min_payment_nanos,omitempty"`
	Schedule        []LayawayEntry `json:"schedule,omitempty"`
	StartedAt       *time.Time     `json:"started_at,omitempty"`
	EndedAt         *time.Time     `json:"ended_at,omitempty"`
	EndReason       string         `json:"end_reason,omitempty"`
	EndedBy         int32          `json:"ended_by,omitempty"`
	// From the seller's billing layaway policy when the order was placed.
	CustomerCanCancel      bool  `json:"customer_can_cancel,omitempty"`
	CancellationFeePercent int32 `json:"cancellation_fee_percent,omitempty"`
}

func (*LayawayPlan) GormDataType() string { return gormJSONB }

func (*LayawayPlan) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	return jsonColumnType(db)
}

func (p *LayawayPlan) Value() (driver.Value, error) { return jsonValue(p, p == nil) }

func (p *LayawayPlan) Scan(value any) error { return jsonScan(value, p) }

// LastDueAt is the due date of the plan's last entry, zero without a
// schedule.
func (p *LayawayPlan) LastDueAt() time.Time {
	if p == nil || len(p.Schedule) == 0 {
		return time.Time{}
	}
	return p.Schedule[len(p.Schedule)-1].DueAt
}

// DepositNanos is the plan's first entry.
func (p *LayawayPlan) DepositNanos() int64 {
	if p == nil || len(p.Schedule) == 0 {
		return 0
	}
	return p.Schedule[0].AmountNanos
}

// ReservedUntil is how long the plan holds the goods: the last due date
// plus grace. Zero without a schedule.
func (p *LayawayPlan) ReservedUntil() time.Time {
	last := p.LastDueAt()
	if last.IsZero() {
		return last
	}
	return last.AddDate(0, 0, int(p.GraceDays))
}

// Column types of the JSON-backed fields.
const (
	gormJSONB       = "jsonb"
	dialectPostgres = "postgres"
	columnJSONB     = "JSONB"
	columnJSON      = "JSON"
)

func jsonColumnType(db *gorm.DB) string {
	if db.Dialector.Name() == dialectPostgres {
		return columnJSONB
	}
	return columnJSON
}

func jsonValue(v any, isNil bool) (driver.Value, error) {
	if isNil {
		return nil, nil //nolint:nilnil // SQL NULL
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	// A string, as PaymentPolicy does (frame's jsonb parameter handling).
	return string(b), nil
}

func jsonScan(value, into any) error {
	switch v := value.(type) {
	case nil:
		return nil
	case []byte:
		return json.Unmarshal(v, into)
	case string:
		return json.Unmarshal([]byte(v), into)
	default:
		return fmt.Errorf("scan json column: expected []byte, got %T", value)
	}
}

// LayawayToAPI is the order's plan as the API shows it; nil for an order
// not sold on layaway.
func (o *Order) LayawayToAPI() *commercev1.OrderLayaway {
	if !o.Layaway {
		return nil
	}
	currency := o.TotalCurrency
	plan := o.LayawayPlan
	if plan == nil {
		plan = &LayawayPlan{}
	}
	api := &commercev1.OrderLayaway{
		Status:                 commercev1.LayawayStatus(o.LayawayStatus),
		Frequency:              commercev1.LayawayFrequency(plan.Frequency),
		Instalments:            plan.Entries,
		InstalmentsPaid:        plan.EntriesPaid,
		Paid:                   MoneyFromNanos(currency, o.LayawayPaidNanos),
		Balance:                MoneyFromNanos(currency, o.LayawayBalanceNanos),
		NextMinimum:            MoneyFromNanos(currency, o.LayawayNextMinimumNanos),
		RefundDue:              MoneyFromNanos(currency, o.LayawayRefundDueNanos),
		Fee:                    MoneyFromNanos(currency, o.LayawayFeeNanos),
		Refunded:               MoneyFromNanos(currency, o.LayawayRefundedNanos),
		Total:                  MoneyFromNanos(currency, o.TotalNanosValue()),
		Deposit:                MoneyFromNanos(currency, plan.DepositNanos()),
		InvoiceId:              o.BillingInvoiceID,
		InvoiceUrl:             o.BillingInvoiceURL,
		Flexible:               plan.Flexible,
		PaidPercent:            o.LayawayPaidPercent(),
		CustomerCanCancel:      plan.CustomerCanCancel && LayawayRunning(o.LayawayStatus),
		GraceDays:              plan.GraceDays,
		CancellationFeePercent: plan.CancellationFeePercent,
	}
	if o.LayawayNextDueAt != nil {
		api.NextDueAt = timestamppb.New(*o.LayawayNextDueAt)
	}
	if o.LayawayGraceEndsAt != nil {
		api.GraceEndsAt = timestamppb.New(*o.LayawayGraceEndsAt)
	}
	if reserved := plan.ReservedUntil(); !reserved.IsZero() {
		api.ReservedUntil = timestamppb.New(reserved)
	}
	for _, entry := range plan.Schedule {
		api.Schedule = append(api.Schedule, &commercev1.OrderLayawayEntry{
			Number:     entry.Number,
			DueAt:      timestamppb.New(entry.DueAt),
			Amount:     MoneyFromNanos(currency, entry.AmountNanos),
			Status:     commercev1.LayawayEntryStatus(entry.Status),
			Cumulative: MoneyFromNanos(currency, entry.CumulativeNanos),
		})
	}
	return api
}

// LayawayPaidPercent is the paid share of the plan, rounded down; 100 only
// once the plan is completed.
func (o *Order) LayawayPaidPercent() int32 {
	if o.LayawayStatus == LayawayCompleted {
		return 100 //nolint:mnd // percent
	}
	return min(PercentOf(o.LayawayPaidNanos, o.TotalNanosValue()), 99) //nolint:mnd // below 100 until completed
}
