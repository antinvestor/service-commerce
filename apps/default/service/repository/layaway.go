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

package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
)

const (
	columnLayawayStatus         = "layaway_status"
	columnLayawayRecogniseAt    = "layaway_recognise_at"
	columnLayawayRecogniseNanos = "layaway_recognise_nanos"
	columnLayawayCheckAt        = "layaway_check_at"
)

// layawayDueClause selects layaway orders whose plan the reconcile sweep
// should read from billing: not yet cancelled in commerce, with a plan that
// is running or that billing ended (so commerce has to end the order too;
// a lapsed plan only when commerce took money on it, an unpaid one expires
// with its payment window), and whose next look is due.
const layawayDueClause = `layaway AND status <> ? AND billing_invoice_id <> ''
	AND layaway_status IN ? AND (layaway_status <> ? OR amount_paid_nanos > 0)
	AND (layaway_check_at IS NULL OR layaway_check_at <= ?)`

func layawayDueArgs(now time.Time) []any {
	return []any{
		orderStatusCancelled,
		[]int32{
			models.LayawayAwaitingDeposit, models.LayawayActive, models.LayawayOverdue,
			models.LayawayCancelled, models.LayawayForfeited, models.LayawayLapsed,
		},
		models.LayawayLapsed,
		now,
	}
}

// ListLayawayDue returns layaway orders whose plan is due a look, least
// recently looked at first.
func (r *orderRepository) ListLayawayDue(
	ctx context.Context,
	shopID string,
	now time.Time,
	limit int,
) ([]*models.Order, error) {
	var orders []*models.Order
	query := r.Pool().DB(ctx, false).
		Where(layawayDueClause, layawayDueArgs(now)...).
		Order("COALESCE(layaway_check_at, created_at) ASC")
	if shopID != "" {
		query = query.Where("shop_id = ?", shopID)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Find(&orders).Error; err != nil {
		return nil, fmt.Errorf("list layaway plans due a look: %w", err)
	}
	return orders, nil
}

// SaveLayawayPlan stores the plan billing reported on order, but only while
// the stored plan status is still expectedStatus and the read is not older
// than the stored one. It reports whether it
// wrote, so of two readers who saw the same change only one acts on it.
func (r *orderRepository) SaveLayawayPlan(
	ctx context.Context,
	order *models.Order,
	expectedStatus int32,
) (bool, error) {
	updates := map[string]any{
		columnLayawayStatus:          order.LayawayStatus,
		"layaway_next_due_at":        order.LayawayNextDueAt,
		"layaway_next_minimum_nanos": order.LayawayNextMinimumNanos,
		"layaway_balance_nanos":      order.LayawayBalanceNanos,
		"layaway_paid_nanos":         order.LayawayPaidNanos,
		"layaway_refund_due_nanos":   order.LayawayRefundDueNanos,
		"layaway_refunded_nanos":     order.LayawayRefundedNanos,
		"layaway_fee_nanos":          order.LayawayFeeNanos,
		"layaway_grace_ends_at":      order.LayawayGraceEndsAt,
		"layaway_plan":               order.LayawayPlan,
		columnLayawayCheckAt:         order.LayawayCheckAt,
		columnModifiedAt:             time.Now(),
	}
	if order.BalanceDueAt != nil {
		updates["balance_due_at"] = order.BalanceDueAt
	}
	result := r.Pool().DB(ctx, false).
		Model(&models.Order{}).
		// Billing's paid amount only grows: a read older than the stored one
		// (two readers racing) never lands over it.
		Where("id = ? AND layaway AND layaway_status = ? AND layaway_paid_nanos <= ?",
			order.GetID(), expectedStatus, order.LayawayPaidNanos).
		UpdateColumns(updates)
	if result.Error != nil {
		return false, fmt.Errorf("save layaway plan: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

// DeferLayawayCheck sets when the plan is next read from billing.
func (r *orderRepository) DeferLayawayCheck(ctx context.Context, orderID string, next time.Time) error {
	return r.Pool().DB(ctx, false).
		Model(&models.Order{}).
		Where("id = ?", orderID).
		UpdateColumn(columnLayawayCheckAt, next).Error
}

// MarkLayawayReminded records that the buyer was reminded of the payment
// due at dueAt. It reports false when they already were.
func (r *orderRepository) MarkLayawayReminded(ctx context.Context, orderID string, dueAt time.Time) (bool, error) {
	result := r.Pool().DB(ctx, false).
		Model(&models.Order{}).
		Where("id = ? AND (layaway_reminded_for IS NULL OR layaway_reminded_for <> ?)", orderID, dueAt).
		UpdateColumn("layaway_reminded_for", dueAt)
	if result.Error != nil {
		return false, fmt.Errorf("mark layaway reminder: %w", result.Error)
	}
	return result.RowsAffected > 0, nil
}

// LayawayFilter narrows an order list to layaway plans.
type LayawayFilter struct {
	// Only lists layaway orders; implied by the other fields.
	Only     bool
	Statuses []int32
	// DueBefore keeps plans with a payment due before it.
	DueBefore *time.Time
	// RefundPending keeps ended plans with deposits still to pay back.
	RefundPending bool
}

func (f LayawayFilter) active() bool {
	return f.Only || len(f.Statuses) > 0 || f.DueBefore != nil || f.RefundPending
}

func (f LayawayFilter) apply(query *gorm.DB) *gorm.DB {
	if !f.active() {
		return query
	}
	query = query.Where("layaway")
	if len(f.Statuses) > 0 {
		query = query.Where("layaway_status IN ?", f.Statuses)
	}
	if f.DueBefore != nil {
		query = query.Where("layaway_next_due_at < ?", *f.DueBefore)
	}
	if f.RefundPending {
		query = query.Where("layaway_status IN ? AND "+heldRefundOpen,
			[]int32{models.LayawayCancelled, models.LayawayForfeited, models.LayawayLapsed}, models.RefundConfirmed)
	}
	return query
}

// heldRefundOpen holds when an order has a deposit refund not yet confirmed.
const heldRefundOpen = `EXISTS (SELECT 1 FROM order_refunds r WHERE r.order_id = orders.id
	AND r.held_deposit AND r.status <> ? AND r.deleted_at IS NULL)`

// LayawayTotals sum the layaway plans an order list matches.
type LayawayTotals struct {
	// DepositsHeldNanos is paid towards running plans.
	DepositsHeldNanos int64
	// BalanceOutstandingNanos is left to pay on running plans.
	BalanceOutstandingNanos int64
	// RefundPendingNanos is owed back on ended plans and not yet paid.
	RefundPendingNanos int64
	Plans              int64
	Overdue            int64
}

// SumLayaway totals every layaway order of the shop the filters match.
func (r *orderRepository) SumLayaway(
	ctx context.Context,
	shopID string,
	filter OrderStatusFilter,
) (*LayawayTotals, error) {
	running := []int32{models.LayawayAwaitingDeposit, models.LayawayActive, models.LayawayOverdue}
	matching := filter.apply(r.Pool().DB(ctx, true).Model(&models.Order{}).
		Where("shop_id = ? AND layaway", shopID)).Select("id")

	totals := &LayawayTotals{}
	err := r.Pool().DB(ctx, true).Raw(`
		SELECT
			COALESCE(SUM(CASE WHEN o.layaway_status IN ? THEN o.amount_paid_nanos ELSE 0 END), 0)
				AS deposits_held_nanos,
			COALESCE(SUM(CASE WHEN o.layaway_status IN ?
				THEN GREATEST(o.total_units * 1000000000 + o.total_nanos - o.amount_paid_nanos, 0) ELSE 0 END), 0)
				AS balance_outstanding_nanos,
			COALESCE((SELECT SUM(r.amount_nanos) FROM order_refunds r
				WHERE r.order_id IN (?) AND r.held_deposit AND r.status <> ? AND r.deleted_at IS NULL), 0)
				AS refund_pending_nanos,
			COUNT(*) AS plans,
			COUNT(*) FILTER (WHERE o.layaway_status = ?) AS overdue
		FROM orders o WHERE o.id IN (?)`,
		running, running, matching, models.RefundConfirmed, models.LayawayOverdue, matching,
	).Scan(totals).Error
	if err != nil {
		return nil, fmt.Errorf("sum layaway plans: %w", err)
	}
	return totals, nil
}
