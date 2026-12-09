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

	"github.com/stretchr/testify/require"

	"github.com/antinvestor/service-commerce/apps/default/service/models"
)

func TestStorefrontPage_OnlyTheShopsOwnPage(t *testing.T) {
	shop := &models.Shop{Slug: "corner"}
	cases := map[string]bool{
		"https://api.example/commerce/shop/corner":  true,
		"https://api.example/commerce/shop/corner/": true,
		"https://api.example/shop/corner":           true,
		"https://store.example/en/shop/sofas":       false,
		"https://store.example/shop/corner-sofas":   false,
		"https://api.example/shop/corner?x=1":       false,
		"https://store.example/thanks":              false,
		"::":                                        false,
	}
	for target, want := range cases {
		require.Equal(t, want, storefrontPage(shop, target), target)
	}
	require.False(t, storefrontPage(nil, "https://api.example/shop/corner"))
}
