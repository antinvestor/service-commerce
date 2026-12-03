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

package business_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	commonv1 "buf.build/gen/go/antinvestor/common/protocolbuffers/go/common/v1"
	"connectrpc.com/connect/v2"
	"github.com/pitabwire/frame/v3"
	"github.com/pitabwire/frame/v3/datastore"
	"github.com/pitabwire/frame/v3/frametests/definition"
	"github.com/pitabwire/util"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	commercev1 "github.com/antinvestor/service-commerce/gen/go/commerce/v1"

	"github.com/antinvestor/service-commerce/apps/default/service/business"
	"github.com/antinvestor/service-commerce/apps/default/service/repository"
	"github.com/antinvestor/service-commerce/apps/default/tests"
	"github.com/antinvestor/service-commerce/pkg/dbrole"
)

type BusinessTestSuite struct {
	tests.CommerceBaseTestSuite
}

func TestBusinessSuite(t *testing.T) {
	suite.Run(t, new(BusinessTestSuite))
}

type allBiz struct {
	shopBiz       business.ShopBusiness
	catalogBiz    business.CatalogBusiness
	cartBiz       business.CartBusiness
	orderBiz      business.OrderBusiness
	fulfilmentBiz business.FulfilmentBusiness
	paymentBiz    business.PaymentBusiness
	// returnPaymentBiz routes buyers back through commerce's return page.
	returnPaymentBiz business.PaymentBusiness
	pricingBiz       business.PricingBusiness
	ledgerBiz        business.LedgerBusiness
	eventBiz         business.EventBusiness
	checkout         *fakeCheckout
	refunds          *fakeRefunds
	ledger           *fakeLedger
	notifier         *recordingNotifier
	webhooks         *fakeWebhooks
	billing          *fakeBilling
	orderBilling     business.OrderBilling
}

func (bts *BusinessTestSuite) getBusiness(ctx context.Context, svc *frame.Service) allBiz {
	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
	workMan := svc.WorkManager()

	shopRepo := repository.NewShopRepository(ctx, dbPool, workMan)
	productRepo := repository.NewProductRepository(ctx, dbPool, workMan)
	variantRepo := repository.NewProductVariantRepository(ctx, dbPool, workMan)
	cartRepo := repository.NewCartRepository(ctx, dbPool, workMan)
	cartLineRepo := repository.NewCartLineRepository(ctx, dbPool, workMan)
	orderRepo := repository.NewOrderRepository(ctx, dbPool, workMan)
	orderLineRepo := repository.NewOrderLineRepository(ctx, dbPool, workMan)
	fulfilmentRepo := repository.NewFulfilmentRepository(ctx, dbPool, workMan)
	fulfilmentLineRepo := repository.NewFulfilmentLineRepository(ctx, dbPool, workMan)
	postingRepo := repository.NewLedgerPostingRepository(ctx, dbPool, workMan)
	pricingBiz := business.NewPricingBusiness(
		ctx,
		repository.NewPriceListRepository(ctx, dbPool, workMan),
		repository.NewPriceListEntryRepository(ctx, dbPool, workMan),
		repository.NewCustomerPriceListAssignmentRepository(ctx, dbPool, workMan),
		repository.NewCustomerPriceOverrideRepository(ctx, dbPool, workMan),
		repository.NewDiscountRuleRepository(ctx, dbPool, workMan),
		variantRepo,
		productRepo,
		shopRepo,
	)

	checkout := newFakeCheckout()
	ledger := newFakeLedger()
	notifier := &recordingNotifier{}
	webhooks := &fakeWebhooks{}
	queue := &syncWebhookQueue{}
	eventBiz := business.NewEventBusiness(
		repository.NewOrderEventRepository(ctx, dbPool, workMan), shopRepo, notifier, webhooks, nil, queue)
	queue.events = eventBiz
	refunds := newFakeRefunds()
	billing := newFakeBilling(checkout)
	orderBilling := business.NewOrderBilling(orderRepo, billing)
	paymentPolicy := business.PaymentPolicy{
		DefaultReturnURL: "https://shop.example/orders/{order_id}",
		PaymentWindow:    30 * time.Minute,
		// The deployment's storefront hosts.
		ReturnHosts: []string{"api.example", "store.example"},
	}

	return allBiz{
		shopBiz:    business.NewShopBusiness(ctx, shopRepo, nil, nil, nil, "https://api.example/commerce/"),
		catalogBiz: business.NewCatalogBusiness(ctx, productRepo, variantRepo, shopRepo),
		cartBiz:    business.NewCartBusiness(ctx, cartRepo, cartLineRepo, variantRepo),
		orderBiz: business.NewOrderBusiness(
			ctx,
			orderRepo,
			orderLineRepo,
			variantRepo,
			productRepo,
			shopRepo,
			cartRepo,
			cartLineRepo,
			pricingBiz,
			business.OrderPolicy{PaymentWindow: paymentPolicy.PaymentWindow},
			business.WithOrderBilling(orderBilling),
		),
		fulfilmentBiz: business.NewFulfilmentBusiness(
			ctx,
			fulfilmentRepo,
			fulfilmentLineRepo,
			orderRepo,
			orderLineRepo,
			shopRepo,
			notifier,
		),
		paymentBiz: business.NewPaymentBusiness(
			ctx, orderRepo, shopRepo, checkout, refunds, notifier, eventBiz, paymentPolicy,
			business.WithPaymentBilling(orderBilling)),
		returnPaymentBiz: business.NewPaymentBusiness(ctx, orderRepo, shopRepo, checkout, refunds, notifier, eventBiz,
			business.PaymentPolicy{
				DefaultReturnURL: paymentPolicy.DefaultReturnURL,
				ReturnBaseURL:    "https://api.example/commerce/",
				PaymentWindow:    paymentPolicy.PaymentWindow,
				ReturnHosts:      paymentPolicy.ReturnHosts,
			}, business.WithPaymentBilling(orderBilling)),
		pricingBiz: pricingBiz,
		ledgerBiz: business.NewLedgerBusiness(ctx, orderRepo, shopRepo, postingRepo, ledger, notifier,
			business.LedgerPolicy{BookType: "merchant", Timezone: "UTC"}),
		eventBiz: eventBiz,
		checkout: checkout,
		refunds:  refunds,
		ledger:   ledger,
		notifier: notifier,
		webhooks: webhooks,
		billing:  billing,

		orderBilling: orderBilling,
	}
}

// payOrder drives an order through hosted checkout with the fake gateway:
// it creates the session, completes it, and confirms the payment.
func (bts *BusinessTestSuite) payOrder(ctx context.Context, biz allBiz, orderID string) *commercev1.Order {
	t := bts.T()
	checked, err := checkoutOrder(ctx, biz.paymentBiz, &commercev1.CheckoutOrderRequest{OrderId: orderID})
	require.NoError(t, err)
	require.NotEmpty(t, checked.GetCheckoutUrl())
	biz.checkout.complete(checked.GetPaymentSessionRef(), "pay-"+util.RandomAlphaNumericString(6))
	paid, err := biz.paymentBiz.ConfirmOrderPayment(ctx, orderID)
	require.NoError(t, err)
	require.Equal(t, commercev1.PaymentStatus_PAYMENT_STATUS_PAID, paid.GetPaymentStatus())
	return paid
}

// listFulfilmentsForOrder returns fulfilment IDs for an order via the repository,
// since the business API has no list-by-order operation.
func listFulfilmentsForOrder(ctx context.Context, t *testing.T, svc *frame.Service, orderID string) []string {
	t.Helper()
	dbPool := svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName)
	repo := repository.NewFulfilmentRepository(ctx, dbPool, svc.WorkManager())
	items, err := repo.ListByOrderID(ctx, orderID)
	require.NoError(t, err)
	ids := make([]string, 0, len(items))
	for _, f := range items {
		ids = append(ids, f.GetID())
	}
	return ids
}

func (bts *BusinessTestSuite) createTestShop(ctx context.Context, biz allBiz) *commercev1.Shop {
	t := bts.T()
	shop, err := biz.shopBiz.CreateShop(ctx, &commercev1.CreateShopRequest{
		Name:     "Test Shop " + util.RandomAlphaNumericString(6),
		Slug:     "test-shop-" + util.RandomAlphaNumericString(6),
		Currency: "USD",
	})
	require.NoError(t, err)
	return shop
}

func (bts *BusinessTestSuite) createTestProductWithVariant(
	ctx context.Context,
	biz allBiz,
	shopID string,
) (*commercev1.Product, *commercev1.ProductVariant) {
	t := bts.T()

	product, err := biz.catalogBiz.CreateProduct(ctx, &commercev1.CreateProductRequest{
		ShopId: shopID,
		Name:   "Test Product " + util.RandomAlphaNumericString(6),
	})
	require.NoError(t, err)

	variant, err := biz.catalogBiz.CreateProductVariant(ctx, &commercev1.CreateProductVariantRequest{
		ProductId: product.GetId(),
		Sku:       "SKU-" + util.RandomAlphaNumericString(8),
		Name:      "Test Variant",
		Price: &commonv1.Money{
			CurrencyCode: "USD",
			Units:        10,
			Nanos:        500000000, // $10.50
		},
		StockQuantity: 100,
	})
	require.NoError(t, err)

	return product, variant
}

// --- Shop Business Tests ---

func (bts *BusinessTestSuite) TestCreateShop() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop, err := biz.shopBiz.CreateShop(ctx, &commercev1.CreateShopRequest{
			Name:        "Coffee Corner",
			Slug:        "coffee-corner-" + util.RandomAlphaNumericString(6),
			Description: "A nice coffee shop",
		})
		require.NoError(t, err)
		require.NotEmpty(t, shop.GetId())
		require.Equal(t, "Coffee Corner", shop.GetName())
		require.Equal(t, commercev1.ShopStatus_SHOP_STATUS_ACTIVE, shop.GetStatus())
	})
}

func (bts *BusinessTestSuite) TestCreateShop_EmptyName() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		_, err := biz.shopBiz.CreateShop(ctx, &commercev1.CreateShopRequest{
			Name: "",
		})
		require.Error(t, err)
	})
}

func (bts *BusinessTestSuite) TestCreateShop_DuplicateSlug() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		slug := "unique-slug-" + util.RandomAlphaNumericString(8)

		_, err := biz.shopBiz.CreateShop(ctx, &commercev1.CreateShopRequest{
			Name: "Shop 1",
			Slug: slug,
		})
		require.NoError(t, err)

		_, err = biz.shopBiz.CreateShop(ctx, &commercev1.CreateShopRequest{
			Name: "Shop 2",
			Slug: slug,
		})
		require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))

		// Another tenant's shop holds the slug too: the answer is the same
		// plain AlreadyExists, never the database's constraint error.
		other := bts.WithAuthClaims(ctx, "tenant-"+util.RandomAlphaNumericString(6), "partition-x", "owner-x")
		_, err = biz.shopBiz.CreateShop(other, &commercev1.CreateShopRequest{Name: "Shop 3", Slug: slug})
		require.Equal(t, connect.CodeAlreadyExists, connect.CodeOf(err))
		require.NotContains(t, err.Error(), "duplicate key")
	})
}

func (bts *BusinessTestSuite) TestGetShop() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		// Test not found error path
		_, err := biz.shopBiz.GetShop(ctx, "nonexistent-id")
		require.Error(t, err)

		shop := bts.createTestShop(ctx, biz)

		retrieved, err := biz.shopBiz.GetShop(ctx, shop.GetId())
		require.NoError(t, err)
		require.Equal(t, shop.GetId(), retrieved.GetId())
	})
}

func (bts *BusinessTestSuite) TestUpdateShop() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)

		// Update description
		updated, err := biz.shopBiz.UpdateShop(ctx, &commercev1.UpdateShopRequest{
			Id:          shop.GetId(),
			Description: "Updated description",
		})
		require.NoError(t, err)
		require.Equal(t, "Updated description", updated.GetDescription())

		// Update status
		updated, err = biz.shopBiz.UpdateShop(ctx, &commercev1.UpdateShopRequest{
			Id:     shop.GetId(),
			Status: commercev1.ShopStatus_SHOP_STATUS_DISABLED,
		})
		require.NoError(t, err)
		require.Equal(t, commercev1.ShopStatus_SHOP_STATUS_DISABLED, updated.GetStatus())

		// Update name
		updated, err = biz.shopBiz.UpdateShop(ctx, &commercev1.UpdateShopRequest{
			Id:   shop.GetId(),
			Name: "Updated Shop Name",
		})
		require.NoError(t, err)
		require.Equal(t, "Updated Shop Name", updated.GetName())
	})
}

// --- Catalog Business Tests ---

func (bts *BusinessTestSuite) TestCreateProduct() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)

		product, err := biz.catalogBiz.CreateProduct(ctx, &commercev1.CreateProductRequest{
			ShopId:      shop.GetId(),
			Name:        "Laptop",
			Description: "A powerful laptop",
		})
		require.NoError(t, err)
		require.NotEmpty(t, product.GetId())
		require.Equal(t, "Laptop", product.GetName())
		require.Equal(t, commercev1.FulfilmentType_FULFILMENT_TYPE_PHYSICAL, product.GetFulfilmentType(),
			"an unspecified fulfilment type is physical")

		// Also test GetProduct
		retrieved, err := biz.catalogBiz.GetProduct(ctx, product.GetId())
		require.NoError(t, err)
		require.Equal(t, product.GetId(), retrieved.GetId())
		require.Equal(t, "Laptop", retrieved.GetName())

		// Test GetProduct not found
		_, err = biz.catalogBiz.GetProduct(ctx, "nonexistent-product")
		require.Error(t, err)
	})
}

func (bts *BusinessTestSuite) TestCreateProduct_InvalidShop() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		_, err := biz.catalogBiz.CreateProduct(ctx, &commercev1.CreateProductRequest{
			ShopId: "nonexistent-shop",
			Name:   "Widget",
		})
		require.Error(t, err)
	})
}

func (bts *BusinessTestSuite) TestListProducts() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)

		for range 3 {
			_, err := biz.catalogBiz.CreateProduct(ctx, &commercev1.CreateProductRequest{
				ShopId: shop.GetId(),
				Name:   "Product " + util.RandomAlphaNumericString(6),
			})
			require.NoError(t, err)
		}

		page, err := biz.catalogBiz.ListProducts(ctx, &commercev1.ListProductsRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, err)
		require.Len(t, page.Products, 3)
		require.Empty(t, page.NextPage)
	})
}

func (bts *BusinessTestSuite) TestCreateProductVariant() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		require.NotEmpty(t, variant.GetId())
		require.Equal(t, "Test Variant", variant.GetName())
		require.Equal(t, int64(10), variant.GetPrice().GetUnits())
		require.Equal(t, int32(500000000), variant.GetPrice().GetNanos())
		require.Equal(t, int64(100), variant.GetStockQuantity())
	})
}

func (bts *BusinessTestSuite) TestUpdateProductVariant() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		updated, err := biz.catalogBiz.UpdateProductVariant(ctx, &commercev1.UpdateProductVariantRequest{
			VariantId: variant.GetId(),
			Name:      "Updated Variant",
			Price: &commonv1.Money{
				CurrencyCode: "USD",
				Units:        20,
			},
		})
		require.NoError(t, err)
		require.Equal(t, "Updated Variant", updated.GetName())
		require.Equal(t, "USD", updated.GetPrice().GetCurrencyCode())
		require.Equal(t, int64(20), updated.GetPrice().GetUnits())
	})
}

func (bts *BusinessTestSuite) TestListProductVariants() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)

		product, err := biz.catalogBiz.CreateProduct(ctx, &commercev1.CreateProductRequest{
			ShopId: shop.GetId(),
			Name:   "Product With Variants",
		})
		require.NoError(t, err)

		for i := range 3 {
			_, varErr := biz.catalogBiz.CreateProductVariant(ctx, &commercev1.CreateProductVariantRequest{
				ProductId: product.GetId(),
				Sku:       fmt.Sprintf("SKU-VAR-%d-%s", i, util.RandomAlphaNumericString(6)),
				Name:      fmt.Sprintf("Variant %d", i),
				Price: &commonv1.Money{
					CurrencyCode: "USD",
					Units:        int64(10 + i),
				},
				StockQuantity: 50,
			})
			require.NoError(t, varErr)
		}

		variants, err := biz.catalogBiz.ListProductVariants(ctx, product.GetId())
		require.NoError(t, err)
		require.Len(t, variants, 3)
	})
}

// --- Cart Business Tests ---

func (bts *BusinessTestSuite) TestCreateCart() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)

		cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{
			ShopId:    shop.GetId(),
			ProfileId: "profile-123",
		})
		require.NoError(t, err)
		require.NotEmpty(t, cart.GetId())
		require.Equal(t, commercev1.CartStatus_CART_STATUS_ACTIVE, cart.GetStatus())

		// Also test GetCart success
		retrieved, err := biz.cartBiz.GetCart(ctx, cart.GetId())
		require.NoError(t, err)
		require.Equal(t, cart.GetId(), retrieved.GetId())

		// Test GetCart not found
		_, err = biz.cartBiz.GetCart(ctx, "nonexistent-cart")
		require.Error(t, err)
	})
}

func (bts *BusinessTestSuite) TestAddCartLine() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, err)

		// Test zero quantity error
		_, err = biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         0,
		})
		require.Error(t, err)

		// Test invalid variant error
		_, err = biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: "nonexistent-variant",
			Quantity:         1,
		})
		require.Error(t, err)

		// Test successful add
		updatedCart, err := biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         2,
		})
		require.NoError(t, err)
		require.Len(t, updatedCart.GetLines(), 1)
		require.Equal(t, int64(2), updatedCart.GetLines()[0].GetQuantity())
	})
}

func (bts *BusinessTestSuite) TestAddCartLine_MergesSameVariant() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, err)

		_, err = biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         2,
		})
		require.NoError(t, err)

		updatedCart, err := biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         3,
		})
		require.NoError(t, err)
		require.Len(t, updatedCart.GetLines(), 1)
		require.Equal(t, int64(5), updatedCart.GetLines()[0].GetQuantity())
	})
}

func (bts *BusinessTestSuite) TestRemoveCartLine() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, err)

		cartWithLine, err := biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         2,
		})
		require.NoError(t, err)
		require.Len(t, cartWithLine.GetLines(), 1)

		lineID := cartWithLine.GetLines()[0].GetId()
		updatedCart, err := biz.cartBiz.RemoveCartLine(ctx, &commercev1.RemoveCartLineRequest{
			CartId:     cart.GetId(),
			CartLineId: lineID,
		})
		require.NoError(t, err)
		require.Empty(t, updatedCart.GetLines())
	})
}

// --- Order Business Tests ---

func (bts *BusinessTestSuite) TestCreateOrder() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		// Test invalid shop
		_, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: "nonexistent-shop",
			Lines: []*commercev1.CreateOrderLine{
				{VariantId: "some-variant", Quantity: 1},
			},
		})
		require.Error(t, err)

		// Test GetOrder not found
		_, err = biz.orderBiz.GetOrder(ctx, "nonexistent-order")
		require.Error(t, err)

		order, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId:    shop.GetId(),
			ProfileId: "profile-123",
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  2,
				},
			},
		})
		require.NoError(t, err)
		require.NotEmpty(t, order.GetId())
		require.NotEmpty(t, order.GetOrderNumber())
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CONFIRMED, order.GetStatus())
		require.Len(t, order.GetLines(), 1)
		require.Equal(t, int64(2), order.GetLines()[0].GetQuantity())
		// Price should be 2 * $10.50 = $21.00
		require.Equal(t, int64(21), order.GetTotal().GetUnits())
		require.Equal(t, int32(0), order.GetTotal().GetNanos())
	})
}

func (bts *BusinessTestSuite) TestCreateOrder_Idempotency() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		idemKey := "order-idem-" + util.RandomAlphaNumericString(10)
		req := &commercev1.CreateOrderRequest{
			ShopId:         shop.GetId(),
			ProfileId:      "profile-123",
			IdempotencyKey: idemKey,
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  1,
				},
			},
		}

		order1, err := biz.orderBiz.CreateOrder(ctx, req)
		require.NoError(t, err)

		order2, err := biz.orderBiz.CreateOrder(ctx, req)
		require.NoError(t, err)
		require.Equal(t, order1.GetId(), order2.GetId())
	})
}

func (bts *BusinessTestSuite) TestCreateOrder_InsufficientStock() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		_, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  999, // Stock is 100
				},
			},
		})
		require.Error(t, err)

		// No successful order should exist for this shop.
		orders, listErr := biz.orderBiz.ListOrders(ctx, &commercev1.ListOrdersRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, listErr)
		require.Empty(t, orders.Orders)

		// Stock unchanged.
		variants, varErr := biz.catalogBiz.ListProductVariants(ctx, variant.GetProductId())
		require.NoError(t, varErr)
		require.NotEmpty(t, variants)
		for _, v := range variants {
			if v.GetId() == variant.GetId() {
				require.Equal(t, int64(100), v.GetStockQuantity())
			}
		}
	})
}

func (bts *BusinessTestSuite) TestCreateOrder_RejectsCrossShopVariant() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shopA := bts.createTestShop(ctx, biz)
		shopB := bts.createTestShop(ctx, biz)
		_, variantB := bts.createTestProductWithVariant(ctx, biz, shopB.GetId())

		_, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shopA.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{VariantId: variantB.GetId(), Quantity: 1},
			},
		})
		require.Error(t, err)

		orders, listErr := biz.orderBiz.ListOrders(ctx, &commercev1.ListOrdersRequest{
			ShopId: shopA.GetId(),
		})
		require.NoError(t, listErr)
		require.Empty(t, orders.Orders)
	})
}

func (bts *BusinessTestSuite) TestCreateOrder_DecrementsStockAndSnapshots() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		order, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{VariantId: variant.GetId(), Quantity: 7},
			},
		})
		require.NoError(t, err)
		require.Len(t, order.GetLines(), 1)
		require.Equal(t, variant.GetName(), order.GetLines()[0].GetNameSnapshot())
		require.Equal(t, variant.GetSku(), order.GetLines()[0].GetSkuSnapshot())
		require.Equal(t, int64(10), order.GetLines()[0].GetUnitPrice().GetUnits())
		require.Equal(t, int32(500000000), order.GetLines()[0].GetUnitPrice().GetNanos())

		variants, varErr := biz.catalogBiz.ListProductVariants(ctx, variant.GetProductId())
		require.NoError(t, varErr)
		for _, v := range variants {
			if v.GetId() == variant.GetId() {
				require.Equal(t, int64(93), v.GetStockQuantity())
			}
		}
	})
}

func (bts *BusinessTestSuite) TestFullSellPath_ShopToFulfilment() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		// shop → product+variant → cart → order from cart → fulfilment
		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{
			ShopId:    shop.GetId(),
			ProfileId: "profile-sell-path",
		})
		require.NoError(t, err)

		_, err = biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         4,
		})
		require.NoError(t, err)

		order, err := biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
			CartId:    cart.GetId(),
			ProfileId: "profile-sell-path",
		})
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_PENDING_PAYMENT, order.GetStatus())
		require.Len(t, order.GetLines(), 1)
		require.Equal(t, int64(4), order.GetLines()[0].GetQuantity())
		// 4 * $10.50 = $42.00
		require.Equal(t, int64(42), order.GetTotal().GetUnits())

		// Unpaid orders cannot be fulfilled.
		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines:   []*commercev1.FulfilmentLine{{OrderLineId: order.GetLines()[0].GetId(), Quantity: 1}},
		})
		require.Error(t, err)

		paid := bts.payOrder(ctx, biz, order.GetId())
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CONFIRMED, paid.GetStatus())
		require.NotEmpty(t, paid.GetPaymentId())
		require.NotNil(t, paid.GetPaidAt())

		convertedCart, err := biz.cartBiz.GetCart(ctx, cart.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.CartStatus_CART_STATUS_CONVERTED, convertedCart.GetStatus())

		// Stock reserved
		variants, err := biz.catalogBiz.ListProductVariants(ctx, variant.GetProductId())
		require.NoError(t, err)
		for _, v := range variants {
			if v.GetId() == variant.GetId() {
				require.Equal(t, int64(96), v.GetStockQuantity())
			}
		}

		// Partial fulfilment then complete
		orderLineID := order.GetLines()[0].GetId()
		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{OrderLineId: orderLineID, Quantity: 2},
			},
		})
		require.NoError(t, err)

		// Over-fulfil remaining must fail
		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{OrderLineId: orderLineID, Quantity: 3},
			},
		})
		require.Error(t, err)

		second, err := biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{OrderLineId: orderLineID, Quantity: 2},
			},
		})
		require.NoError(t, err)

		// Every line is covered, but nothing has shipped yet.
		pending, err := biz.orderBiz.GetOrder(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CONFIRMED, pending.GetStatus())
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_PENDING, pending.GetFulfilmentStatus())

		// Deliver both fulfilments; only then is the order fulfilled.
		fulfilments, err := biz.fulfilmentBiz.GetFulfilment(ctx, second.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_PENDING, fulfilments.GetStatus())
		for _, f := range listFulfilmentsForOrder(ctx, t, svc, order.GetId()) {
			_, err = biz.fulfilmentBiz.UpdateFulfilment(ctx, &commercev1.UpdateFulfilmentRequest{
				Id:     f,
				Status: commercev1.FulfilmentStatus_FULFILMENT_STATUS_DELIVERED,
			})
			require.NoError(t, err)
		}

		fulfilled, err := biz.orderBiz.GetOrder(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_FULFILLED, fulfilled.GetStatus())
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_DELIVERED, fulfilled.GetFulfilmentStatus())
	})
}

func (bts *BusinessTestSuite) TestCreateOrder_EmptyLines() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)

		_, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines:  nil,
		})
		require.Error(t, err)
	})
}

func (bts *BusinessTestSuite) TestCreateOrderFromCart() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		cart, err := biz.cartBiz.CreateCart(ctx, &commercev1.CreateCartRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, err)

		_, err = biz.cartBiz.AddCartLine(ctx, &commercev1.AddCartLineRequest{
			CartId:           cart.GetId(),
			ProductVariantId: variant.GetId(),
			Quantity:         3,
		})
		require.NoError(t, err)

		order, err := biz.orderBiz.CreateOrderFromCart(ctx, &commercev1.CreateOrderFromCartRequest{
			CartId:    cart.GetId(),
			ProfileId: "profile-123",
		})
		require.NoError(t, err)
		require.NotEmpty(t, order.GetId())
		require.Len(t, order.GetLines(), 1)
		require.Equal(t, int64(3), order.GetLines()[0].GetQuantity())

		// Cart should be converted
		updatedCart, err := biz.cartBiz.GetCart(ctx, cart.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.CartStatus_CART_STATUS_CONVERTED, updatedCart.GetStatus())
	})
}

func (bts *BusinessTestSuite) TestListOrders() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		for range 2 {
			_, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
				ShopId: shop.GetId(),
				Lines: []*commercev1.CreateOrderLine{
					{
						VariantId: variant.GetId(),
						Quantity:  1,
					},
				},
			})
			require.NoError(t, err)
		}

		orders, err := biz.orderBiz.ListOrders(ctx, &commercev1.ListOrdersRequest{
			ShopId: shop.GetId(),
		})
		require.NoError(t, err)
		require.Len(t, orders.Orders, 2)
		// Per-shop numbering: newest first, so the second order is ORD-000002.
		require.Equal(t, "ORD-000002", orders.Orders[0].GetOrderNumber())
		require.Equal(t, "ORD-000001", orders.Orders[1].GetOrderNumber())
	})
}

// --- Fulfilment Business Tests ---

func (bts *BusinessTestSuite) TestCreateFulfilment() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		// Test GetFulfilment not found
		_, err := biz.fulfilmentBiz.GetFulfilment(ctx, "nonexistent-fulfilment")
		require.Error(t, err)

		order, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  5,
				},
			},
		})
		require.NoError(t, err)

		// Test empty lines error
		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines:   nil,
		})
		require.Error(t, err)

		orderLineID := order.GetLines()[0].GetId()

		fulfilment, err := biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{
					OrderLineId: orderLineID,
					Quantity:    3,
				},
			},
		})
		require.NoError(t, err)
		require.NotEmpty(t, fulfilment.GetId())
		require.Len(t, fulfilment.GetLines(), 1)
		require.Equal(t, int64(3), fulfilment.GetLines()[0].GetQuantity())
	})
}

func (bts *BusinessTestSuite) TestCreateFulfilment_FullyFulfilled() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		order, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  5,
				},
			},
		})
		require.NoError(t, err)

		orderLineID := order.GetLines()[0].GetId()

		// Fulfil all 5 items
		fulfilment, err := biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{
					OrderLineId: orderLineID,
					Quantity:    5,
				},
			},
		})
		require.NoError(t, err)

		// Covered but not delivered: order stays confirmed.
		pendingOrder, err := biz.orderBiz.GetOrder(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_CONFIRMED, pendingOrder.GetStatus())
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_PENDING, pendingOrder.GetFulfilmentStatus())

		// Shipping sets shipped_at and is reflected on the order.
		shipped, err := biz.fulfilmentBiz.UpdateFulfilment(ctx, &commercev1.UpdateFulfilmentRequest{
			Id:     fulfilment.GetId(),
			Status: commercev1.FulfilmentStatus_FULFILMENT_STATUS_SHIPPED,
		})
		require.NoError(t, err)
		require.NotNil(t, shipped.GetShippedAt())
		shippedOrder, err := biz.orderBiz.GetOrder(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_SHIPPED, shippedOrder.GetFulfilmentStatus())

		// Moving backwards is rejected.
		_, err = biz.fulfilmentBiz.UpdateFulfilment(ctx, &commercev1.UpdateFulfilmentRequest{
			Id:     fulfilment.GetId(),
			Status: commercev1.FulfilmentStatus_FULFILMENT_STATUS_PACKED,
		})
		require.Error(t, err)

		_, err = biz.fulfilmentBiz.UpdateFulfilment(ctx, &commercev1.UpdateFulfilmentRequest{
			Id:     fulfilment.GetId(),
			Status: commercev1.FulfilmentStatus_FULFILMENT_STATUS_DELIVERED,
		})
		require.NoError(t, err)

		updatedOrder, err := biz.orderBiz.GetOrder(ctx, order.GetId())
		require.NoError(t, err)
		require.Equal(t, commercev1.OrderStatus_ORDER_STATUS_FULFILLED, updatedOrder.GetStatus())
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_DELIVERED, updatedOrder.GetFulfilmentStatus())
	})
}

func (bts *BusinessTestSuite) TestCreateFulfilment_ExceedsQuantity() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		order, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  5,
				},
			},
		})
		require.NoError(t, err)

		orderLineID := order.GetLines()[0].GetId()

		// Try to fulfil more than ordered
		_, err = biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{
					OrderLineId: orderLineID,
					Quantity:    10,
				},
			},
		})
		require.Error(t, err)
	})
}

func (bts *BusinessTestSuite) TestUpdateFulfilment() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)

		shop := bts.createTestShop(ctx, biz)
		_, variant := bts.createTestProductWithVariant(ctx, biz, shop.GetId())

		order, err := biz.orderBiz.CreateOrder(ctx, &commercev1.CreateOrderRequest{
			ShopId: shop.GetId(),
			Lines: []*commercev1.CreateOrderLine{
				{
					VariantId: variant.GetId(),
					Quantity:  5,
				},
			},
		})
		require.NoError(t, err)

		orderLineID := order.GetLines()[0].GetId()

		fulfilment, err := biz.fulfilmentBiz.CreateFulfilment(ctx, &commercev1.CreateFulfilmentRequest{
			OrderId: order.GetId(),
			Lines: []*commercev1.FulfilmentLine{
				{
					OrderLineId: orderLineID,
					Quantity:    5,
				},
			},
		})
		require.NoError(t, err)

		updated, err := biz.fulfilmentBiz.UpdateFulfilment(ctx, &commercev1.UpdateFulfilmentRequest{
			Id:             fulfilment.GetId(),
			Status:         commercev1.FulfilmentStatus_FULFILMENT_STATUS_SHIPPED,
			Carrier:        "FedEx",
			TrackingNumber: "TRACK-12345",
		})
		require.NoError(t, err)
		require.Equal(t, commercev1.FulfilmentStatus_FULFILMENT_STATUS_SHIPPED, updated.GetStatus())
		require.Equal(t, "FedEx", updated.GetCarrier())
		require.Equal(t, "TRACK-12345", updated.GetTrackingNumber())
	})
}

// FailClosedBusinessSuite runs every BusinessTestSuite test against a
// service that refuses queries naming no tenant, as production runs, so a
// path that drops its tenancy fails in a test before it fails in production.
type FailClosedBusinessSuite struct {
	BusinessTestSuite
}

func TestFailClosedBusinessSuite(t *testing.T) {
	s := new(FailClosedBusinessSuite)
	s.FailClosed = true
	suite.Run(t, s)
}

// The suite is only worth running if the service really refuses a query
// that names no tenant, while the tenant's own query and the explicit
// cross-tenant principal still read the shop.
func (bts *FailClosedBusinessSuite) TestFailClosed_RefusesQueriesWithoutTenancy() {
	t := bts.T()

	bts.WithTestDependancies(t, func(t *testing.T, dep *definition.DependencyOption) {
		ctx, svc := bts.CreateService(t, dep)
		biz := bts.getBusiness(ctx, svc)
		shop := bts.createTestShop(ctx, biz)
		shopRepo := repository.NewShopRepository(
			ctx, svc.DatastoreManager().GetPool(ctx, datastore.DefaultPoolName), svc.WorkManager())

		_, err := shopRepo.GetByID(context.Background(), shop.GetId())
		require.Error(t, err, "a query without tenancy is refused")

		own, err := shopRepo.GetByID(ctx, shop.GetId())
		require.NoError(t, err)
		require.Equal(t, tests.FailClosedTenantID, own.TenantID)

		across, err := shopRepo.GetByID(dbrole.AcrossTenants(context.Background(), "test"), shop.GetId())
		require.NoError(t, err)
		require.Equal(t, shop.GetId(), across.GetID())
	})
}
