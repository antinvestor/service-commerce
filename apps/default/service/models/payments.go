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
	"strings"
	"time"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"github.com/pitabwire/frame/v3/data"
	"google.golang.org/protobuf/types/known/timestamppb"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// PaymentPolicy is the stored form of commercev1.PaymentPolicy. A nil
// *PaymentPolicy column means "not set".
type PaymentPolicy struct {
	AllowInstalments     bool    `json:"allow_instalments,omitempty"`
	MinDepositPercent    int32   `json:"min_deposit_percent,omitempty"`
	MinInstalmentPercent int32   `json:"min_instalment_percent,omitempty"`
	BalanceDueDays       int32   `json:"balance_due_days,omitempty"`
	FulfilAtPercent      int32   `json:"fulfil_at_percent,omitempty"`
	SignalThresholds     []int32 `json:"signal_thresholds,omitempty"`
	CancelWhenOverdue    bool    `json:"cancel_when_overdue,omitempty"`
	// Layaway is the layaway offer. On a product override nil inherits the
	// shop's offer.
	Layaway *LayawayOffer `json:"layaway,omitempty"`
}

func (*PaymentPolicy) GormDataType() string { return "jsonb" }

func (*PaymentPolicy) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "postgres" {
		return "JSONB"
	}
	return "JSON"
}

func (p *PaymentPolicy) Value() (driver.Value, error) {
	if p == nil {
		return nil, nil //nolint:nilnil // SQL NULL
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	// A string, as frame's JSONMap does: frame v3.0.1 to v3.0.3 sent []byte
	// jsonb parameters in a form Postgres rejected as invalid json.
	return string(b), nil
}

func (p *PaymentPolicy) Scan(value any) error {
	if value == nil {
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return fmt.Errorf("PaymentPolicy.Scan: expected []byte, got %T", value)
	}
	return json.Unmarshal(b, p)
}

// PaymentPolicyFromAPI converts the API form; nil stays nil. Thresholds are
// sorted and deduplicated.
func PaymentPolicyFromAPI(p *commercev1.PaymentPolicy) *PaymentPolicy {
	if p == nil {
		return nil
	}
	thresholds := slices.Clone(p.GetSignalThresholds())
	slices.Sort(thresholds)
	return &PaymentPolicy{
		AllowInstalments:     p.GetAllowInstalments(),
		MinDepositPercent:    p.GetMinDepositPercent(),
		MinInstalmentPercent: p.GetMinInstalmentPercent(),
		BalanceDueDays:       p.GetBalanceDueDays(),
		FulfilAtPercent:      p.GetFulfilAtPercent(),
		SignalThresholds:     slices.Compact(thresholds),
		CancelWhenOverdue:    p.GetCancelWhenOverdue(),
		Layaway:              LayawayOfferFromAPI(p.GetLayaway()),
	}
}

// ToAPI converts to the API form; nil stays nil.
func (p *PaymentPolicy) ToAPI() *commercev1.PaymentPolicy {
	if p == nil {
		return nil
	}
	return &commercev1.PaymentPolicy{
		AllowInstalments:     p.AllowInstalments,
		MinDepositPercent:    p.MinDepositPercent,
		MinInstalmentPercent: p.MinInstalmentPercent,
		BalanceDueDays:       p.BalanceDueDays,
		FulfilAtPercent:      p.FulfilAtPercent,
		SignalThresholds:     slices.Clone(p.SignalThresholds),
		CancelWhenOverdue:    p.CancelWhenOverdue,
		Layaway:              p.Layaway.ToAPI(),
	}
}

// OrderPayment is one instalment applied to an order. SessionRef or
// Reference is unique per order so a payment is never applied twice.
type OrderPayment struct {
	data.BaseModel
	OrderID  string `gorm:"type:varchar(50);index:idx_order_payment_order;uniqueIndex:idx_order_payment_reference"`
	ShopID   string `gorm:"type:varchar(50);index:idx_order_payment_shop_paid"`
	Source   int32
	Currency string `gorm:"type:varchar(3)"`
	// AmountNanos is the instalment in nanos of Currency.
	AmountNanos int64
	// ExcessNanos is the part of AmountNanos the order did not owe: what
	// went past the total, or all of it on a cancelled order. It is refunded
	// to the buyer and is never booked as a sale.
	ExcessNanos int64
	// HeldDeposit marks a payment towards a layaway plan: the money is the
	// buyer's deposit, held until the plan completes, not yet a sale.
	HeldDeposit bool `gorm:"not null;default:false"`
	// Reference is the checkout session ref or the shop's receipt reference.
	Reference  string    `gorm:"type:varchar(100);uniqueIndex:idx_order_payment_reference"`
	PaymentID  string    `gorm:"type:varchar(64)"`
	PaidAt     time.Time `gorm:"index:idx_order_payment_shop_paid"`
	RecordedBy string    `gorm:"type:varchar(50)"`
	Note       string    `gorm:"type:varchar(500)"`
	// LedgerTransactionID is the end-of-day transaction the instalment was
	// merged into.
	LedgerTransactionID string `gorm:"type:varchar(64);index:idx_order_payment_ledger"`
	// BillingReceiptID is billing's receipt for the payment; BillingPromptID
	// the payment prompt billing verified it against (checkout payments).
	BillingReceiptID string `gorm:"type:varchar(40)"`
	BillingPromptID  string `gorm:"type:varchar(100)"`
	// ReceiptURL is the receipt's hosted page, known only right after
	// billing issued it; it rides along to the buyer's message.
	ReceiptURL string `gorm:"-"`
}

// RecordedReferencePrefix keeps a shop's own receipt references apart from
// checkout session refs, so a recorded payment can never be mistaken for
// (and so block) an online one.
const RecordedReferencePrefix = "recorded:"

// SaleNanos is the part of the payment that pays for the order.
func (op *OrderPayment) SaleNanos() int64 {
	return op.AmountNanos - op.ExcessNanos
}

func (op *OrderPayment) ToAPI() *commercev1.OrderPayment {
	return &commercev1.OrderPayment{
		Id:         op.ID,
		Amount:     MoneyFromNanos(op.Currency, op.AmountNanos),
		Source:     commercev1.OrderPaymentSource(op.Source),
		Reference:  strings.TrimPrefix(op.Reference, RecordedReferencePrefix),
		PaymentId:  op.PaymentID,
		PaidAt:     timestamppb.New(op.PaidAt),
		RecordedBy: op.RecordedBy,
		Note:       op.Note,
	}
}

// Refund states. A refund is raised Pending; the first attempt to send it
// claims it (SentAt) before calling the payment service, so it is never sent
// twice; Sent means the payment service accepted it under PaymentID;
// Confirmed means the money reached the buyer; Failed means the payment
// service gave up on it and staff must settle it.
const (
	RefundPending   int32 = 1
	RefundSent      int32 = 2
	RefundConfirmed int32 = 3
	RefundFailed    int32 = 4
)

// RefundReferencePrefix starts every refund's payment reference.
const RefundReferencePrefix = "commerce-refund:"

// OrderRefund is money owed back to an order's buyer, paid out through the
// payment service to the buyer's profile (and the order's contact, when it
// has one). Reference is deterministic per cause, so the same refund is
// never raised twice.
type OrderRefund struct {
	data.BaseModel
	OrderID   string `gorm:"type:varchar(50);index:idx_order_refund_order"`
	ShopID    string `gorm:"type:varchar(50);index:idx_order_refund_shop_confirmed"`
	Reference string `gorm:"type:varchar(150);uniqueIndex:idx_order_refund_reference"`
	Currency  string `gorm:"type:varchar(3)"`
	// AmountNanos is what is paid back, in nanos of Currency.
	AmountNanos int64
	ProfileID   string `gorm:"type:varchar(50)"`
	ContactID   string `gorm:"type:varchar(50)"`
	// ReversesSale is true when the money refunded was booked as a sale, so
	// the end-of-day ledger reverses it once the refund is confirmed. An
	// excess payment was never a sale and is not reversed.
	ReversesSale bool
	// HeldDeposit marks the refund of a layaway deposit after the plan was
	// cancelled or forfeited: never a sale, it gets a billing credit note
	// like a sale refund but no sales reversal.
	HeldDeposit bool `gorm:"not null;default:false"`
	Status       int32  `gorm:"index:idx_order_refund_status"`
	PaymentID    string `gorm:"type:varchar(64)"`
	// SentAt is the claim on sending: set before the payment service is
	// called, so an attempt that dies mid-call is found by reference rather
	// than sent again.
	SentAt      *time.Time
	ConfirmedAt *time.Time `gorm:"index:idx_order_refund_shop_confirmed"`
	LastError   string     `gorm:"type:varchar(500)"`
	// LedgerTransactionID is the end-of-day transaction the reversal was
	// merged into.
	LedgerTransactionID string `gorm:"type:varchar(64);index:idx_order_refund_ledger"`
	// BillingCreditNoteID is billing's credit note for the refund.
	BillingCreditNoteID string `gorm:"type:varchar(40)"`
	// Attempt counts staff retries of a failed refund; each is a new
	// payment, sent under its own reference.
	Attempt int32
	// ResolvedBy and Note record staff who paid the buyer back themselves.
	ResolvedBy string `gorm:"type:varchar(50)"`
	Note       string `gorm:"type:varchar(500)"`
}

// PaymentReference is the reference the refund's current payment is sent
// under: the payment service pays a reference once, so a retry after a
// failed payment needs a new one.
func (r *OrderRefund) PaymentReference() string {
	if r.Attempt == 0 {
		return r.Reference
	}
	return fmt.Sprintf("%s:retry%d", r.Reference, r.Attempt)
}

func (r *OrderRefund) ToAPI() *commercev1.OrderRefund {
	api := &commercev1.OrderRefund{
		Id:         r.ID,
		Amount:     MoneyFromNanos(r.Currency, r.AmountNanos),
		Status:     commercev1.OrderRefundStatus(r.Status),
		LastError:  r.LastError,
		ResolvedBy: r.ResolvedBy,
		Note:       r.Note,
	}
	if r.ConfirmedAt != nil {
		api.ConfirmedAt = timestamppb.New(*r.ConfirmedAt)
	}
	return api
}

// Order event delivery states, mirroring commercev1.OrderEventDelivery.
const (
	EventDeliveryNotRequired = int32(commercev1.OrderEventDelivery_ORDER_EVENT_DELIVERY_NOT_REQUIRED)
	EventDeliveryPending     = int32(commercev1.OrderEventDelivery_ORDER_EVENT_DELIVERY_PENDING)
	EventDeliveryDelivered   = int32(commercev1.OrderEventDelivery_ORDER_EVENT_DELIVERY_DELIVERED)
	EventDeliveryFailed      = int32(commercev1.OrderEventDelivery_ORDER_EVENT_DELIVERY_FAILED)
)

// OrderEvent is a signal about an order, stored in the same transaction as
// the change that raised it so it is never lost; webhook delivery is tracked
// on the row (a transactional outbox).
type OrderEvent struct {
	data.BaseModel
	ShopID           string `gorm:"type:varchar(50);index:idx_order_event_shop"`
	OrderID          string `gorm:"type:varchar(50);index:idx_order_event_order"`
	OrderNumber      string `gorm:"type:varchar(100)"`
	Type             int32
	ThresholdPercent int32
	PaidPercent      int32
	Currency         string `gorm:"type:varchar(3)"`
	AmountPaidNanos  int64
	BalanceNanos     int64
	PaymentNanos     int64

	Delivery         int32 `gorm:"index:idx_order_event_delivery"`
	DeliveryAttempts int32
	NextAttemptAt    *time.Time `gorm:"index:idx_order_event_delivery"`
	DeliveredAt      *time.Time
	LastError        string `gorm:"type:text"`
}

func (e *OrderEvent) ToAPI() *commercev1.OrderEvent {
	api := &commercev1.OrderEvent{
		Id:               e.ID,
		ShopId:           e.ShopID,
		OrderId:          e.OrderID,
		OrderNumber:      e.OrderNumber,
		Type:             commercev1.OrderEventType(e.Type),
		ThresholdPercent: e.ThresholdPercent,
		PaidPercent:      e.PaidPercent,
		AmountPaid:       MoneyFromNanos(e.Currency, e.AmountPaidNanos),
		Balance:          MoneyFromNanos(e.Currency, e.BalanceNanos),
		CreatedAt:        timestamppb.New(e.CreatedAt),
		Delivery:         commercev1.OrderEventDelivery(e.Delivery),
	}
	if e.PaymentNanos != 0 {
		api.PaymentAmount = MoneyFromNanos(e.Currency, e.PaymentNanos)
	}
	return api
}

// MoneyFromNanos converts a nanos amount to the API money type.
func MoneyFromNanos(currency string, nanos int64) *commonv1.Money {
	return MoneyToProto(currency, nanos/nanosPerUnit, int32(nanos%nanosPerUnit))
}

// MoneyNanos folds units and nanos into one nanos integer.
func MoneyNanos(units int64, nanos int32) int64 {
	return units*nanosPerUnit + int64(nanos)
}
