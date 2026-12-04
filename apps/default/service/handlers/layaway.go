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
	"github.com/pitabwire/frame/v3/security/authorizer"

	"github.com/antinvestor/service-commerce/pkg/errorutil"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"
)

// QuoteOrderLayaway previews an order's layaway plan. A buyer may quote
// their own cart; anything else needs order_manage on the shop.
func (cs *CommerceServer) QuoteOrderLayaway(
	ctx context.Context,
	req *commercev1.QuoteOrderLayawayRequest,
) (*commercev1.QuoteOrderLayawayResponse, error) {
	if req.GetCartId() != "" {
		cart, err := cs.authorizedCart(ctx, req.GetCartId(), true)
		if err != nil {
			return nil, err
		}
		if cart.GetShopId() != req.GetShopId() {
			return nil, connect.NewError(connect.CodeInvalidArgument, "the cart belongs to another shop")
		}
	} else if err := cs.authz.CanOrdersManage(ctx, req.GetShopId()); err != nil {
		return nil, authorizer.ToConnectError(err)
	}
	resp, err := cs.orderBusiness.QuoteOrderLayaway(ctx, req)
	if err != nil {
		return nil, errorutil.CleanErr(err)
	}
	return resp, nil
}
