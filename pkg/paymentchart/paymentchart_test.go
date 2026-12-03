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

package paymentchart_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/antinvestor/service-commerce/pkg/paymentchart"
)

const partition = "d4ab7cs9kr4s73b0c1dg"

func TestSuspenseAccountID_MatchesThePaymentCoreChart(t *testing.T) {
	cases := []struct {
		name      string
		partition string
		currency  string
		want      string
		wantErr   bool
	}{
		{name: "upper case currency", partition: partition, currency: "KES", want: partition + "-suspense-kes"},
		{name: "lower case currency", partition: partition, currency: "ugx", want: partition + "-suspense-ugx"},
		{name: "padded currency", partition: partition, currency: " usd ", want: partition + "-suspense-usd"},
		{name: "not an xid", partition: "partition-1", currency: "KES", wantErr: true},
		{name: "empty partition", partition: "", currency: "KES", wantErr: true},
		{name: "bad currency", partition: partition, currency: "K$", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := paymentchart.SuspenseAccountID(tc.partition, tc.currency)
			if tc.wantErr {
				require.ErrorIs(t, err, paymentchart.ErrNotChartable)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			require.LessOrEqual(t, len(got), 40, "ledger ids are at most 40 characters")
		})
	}
}

func TestLiabilitiesLedgerID(t *testing.T) {
	got, err := paymentchart.LiabilitiesLedgerID(partition)
	require.NoError(t, err)
	require.Equal(t, partition+"-pay_liabilities", got)

	_, err = paymentchart.LiabilitiesLedgerID("shop-partition")
	require.ErrorIs(t, err, paymentchart.ErrNotChartable)
}
