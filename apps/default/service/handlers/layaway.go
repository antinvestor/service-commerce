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

	"connectrpc.com/connect/v2"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// QuoteOrderLayaway previews an order's layaway plan. The plan comes from
// billing's layaway support, which lands in a later change; until then it
// is unimplemented.
func (cs *CommerceServer) QuoteOrderLayaway(
	_ context.Context,
	_ *commercev1.QuoteOrderLayawayRequest,
) (*commercev1.QuoteOrderLayawayResponse, error) {
	return nil, connect.NewError(connect.CodeUnimplemented, "layaway is not available yet")
}
