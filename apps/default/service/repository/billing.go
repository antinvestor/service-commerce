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
	"gorm.io/gorm/clause"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
)

const (
	columnBillingDirty  = "billing_dirty"
	columnBillingNextAt = "billing_next_attempt_at"
)

// markBillingDirty flags an order for the billing sweep, but only an order
// whose documents billing keeps.
func markBillingDirty() clause.Expr {
	return gorm.Expr("billing_sync")
}

// BillingSyncOutcome is how one attempt to bring an order's billing
// documents up to date ended.
type BillingSyncOutcome struct {
	// Retry is set when billing could not be reached (or refused for a
	// reason that may pass); the order stays dirty until NextAttemptAt.
	Retry         bool
	NextAttemptAt time.Time
	// Error is the last failure, empty when every document is in place.
	Error string
}

func (r *orderRepository) SetBillingInvoice(ctx context.Context, orderID, invoiceID, hostedURL string) error {
	updates := map[string]any{"billing_invoice_id": invoiceID}
	if hostedURL != "" {
		updates["billing_invoice_url"] = hostedURL
	}
	return r.updateBilling(ctx, &models.Order{}, orderID, updates)
}

func (r *orderRepository) SetBillingCancelNote(ctx context.Context, orderID, creditNoteID string) error {
	return r.updateBilling(ctx, &models.Order{}, orderID, map[string]any{"billing_cancel_note_id": creditNoteID})
}

func (r *orderRepository) SetPaymentReceipt(ctx context.Context, paymentID, receiptID, promptID string) error {
	return r.updateBilling(ctx, &models.OrderPayment{}, paymentID,
		map[string]any{"billing_receipt_id": receiptID, "billing_prompt_id": promptID})
}

func (r *orderRepository) SetRefundCreditNote(ctx context.Context, refundID, creditNoteID string) error {
	return r.updateBilling(ctx, &models.OrderRefund{}, refundID, map[string]any{"billing_credit_note_id": creditNoteID})
}

// updateBilling writes billing bookkeeping columns. They are not the
// order's own state, so the version is left alone: a concurrent payment or
// cancellation is not made to retry over them.
func (r *orderRepository) updateBilling(ctx context.Context, model any, id string, updates map[string]any) error {
	if err := r.Pool().DB(ctx, false).Model(model).Where("id = ?", id).UpdateColumns(updates).Error; err != nil {
		return fmt.Errorf("record billing document: %w", err)
	}
	return nil
}

func (r *orderRepository) FinishBillingSync(
	ctx context.Context,
	orderID string,
	readVersion uint,
	outcome BillingSyncOutcome,
) error {
	db := r.Pool().DB(ctx, false).Model(&models.Order{})
	if outcome.Retry {
		// Dirty again even when the sync was not asked for by a change (a
		// clean order synced on demand), so the sweep picks it up.
		err := db.Where("id = ?", orderID).UpdateColumns(map[string]any{
			columnBillingDirty:  markBillingDirty(),
			columnBillingNextAt: outcome.NextAttemptAt,
			"billing_attempts":  gorm.Expr("billing_attempts + 1"),
			"billing_error":     truncate(outcome.Error, billingErrorMaxLen),
		}).Error
		if err != nil {
			return fmt.Errorf("defer billing sync: %w", err)
		}
		return nil
	}
	// A change that landed while billing was being called set the flag
	// again under a new version; that change has not been sent yet.
	err := db.Where("id = ? AND version = ?", orderID, readVersion).UpdateColumns(map[string]any{
		columnBillingDirty:  false,
		columnBillingNextAt: nil,
		"billing_attempts":  0,
		"billing_error":     truncate(outcome.Error, billingErrorMaxLen),
	}).Error
	if err != nil {
		return fmt.Errorf("finish billing sync: %w", err)
	}
	return nil
}

func (r *orderRepository) ListBillingDue(
	ctx context.Context,
	shopID string,
	now time.Time,
	limit int,
) ([]*models.Order, error) {
	var orders []*models.Order
	query := r.Pool().DB(ctx, true).
		Where("billing_dirty AND (billing_next_attempt_at IS NULL OR billing_next_attempt_at <= ?)", now).
		Order("billing_next_attempt_at ASC NULLS FIRST, created_at ASC")
	if shopID != "" {
		query = query.Where("shop_id = ?", shopID)
	}
	if limit > 0 {
		query = query.Limit(limit)
	}
	if err := query.Find(&orders).Error; err != nil {
		return nil, fmt.Errorf("list orders due a billing sync: %w", err)
	}
	return orders, nil
}

// billingErrorMaxLen is the billing_error column's width.
const billingErrorMaxLen = 500

func truncate(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}
