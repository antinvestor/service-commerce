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

// Package paymentchart names the payment core's per-partition ledger
// accounts that commerce posts against, following service-payment's
// pkg/ledgerchart (docs/ledger-money-movement.md §1).
//
// The payment core books every successful checkout payment as
// DR <partition>-operator-<ccy> / CR <partition>-suspense-<ccy>. Commerce's
// end-of-day posting matches that money to its sales by debiting the same
// suspense account, so the cash is counted once.
//
// The ids are a documented, stable contract. They are restated here rather
// than imported because ledgerchart lives inside the service-payments
// module, whose dependency tree commerce should not take on for three
// string formats; the tests pin them to the documented examples.
package paymentchart

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// System ledger and account codes of the payment core.
const (
	// LedgerLiabilities holds what a partition owes from payments.
	LedgerLiabilities = "pay_liabilities"
	// AccountSuspense is money received and not yet matched to a sale.
	AccountSuspense = "suspense"
)

// ErrNotChartable reports a partition or currency that cannot name a chart id.
var ErrNotChartable = errors.New("paymentchart: partition or currency cannot name a payment chart id")

var (
	// A partition id is an xid: 20 characters of [0-9a-v].
	partitionPattern = regexp.MustCompile(`^[0-9a-v]{20}$`)
	currencyPattern  = regexp.MustCompile(`^[a-z0-9]{3,10}$`)
)

// LiabilitiesLedgerID is the partition's payment liabilities ledger:
// "<partition>-pay_liabilities".
func LiabilitiesLedgerID(partitionID string) (string, error) {
	if !partitionPattern.MatchString(partitionID) {
		return "", fmt.Errorf("%w: partition %q", ErrNotChartable, partitionID)
	}
	return partitionID + "-" + LedgerLiabilities, nil
}

// SuspenseAccountID is the partition's suspense account in currency:
// "<partition>-suspense-<currency, lower case>".
func SuspenseAccountID(partitionID, currency string) (string, error) {
	currency = strings.ToLower(strings.TrimSpace(currency))
	if !partitionPattern.MatchString(partitionID) || !currencyPattern.MatchString(currency) {
		return "", fmt.Errorf("%w: partition %q currency %q", ErrNotChartable, partitionID, currency)
	}
	return strings.Join([]string{partitionID, AccountSuspense, currency}, "-"), nil
}
