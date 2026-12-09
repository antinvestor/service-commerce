//
//  Generated code. Do not modify.
//  source: v1/commerce.proto
//

import "package:connectrpc/connect.dart" as connect;
import "commerce.pb.dart" as v1commerce;
import "commerce.connect.spec.dart" as specs;

extension type CommerceServiceClient (connect.Transport _transport) {
  /// Creates a new shop. The authenticated user becomes the admin.
  Future<v1commerce.CreateShopResponse> createShop(
    v1commerce.CreateShopRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createShop,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Retrieves shop details by ID.
  Future<v1commerce.GetShopResponse> getShop(
    v1commerce.GetShopRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.getShop,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Updates shop details.
  Future<v1commerce.UpdateShopResponse> updateShop(
    v1commerce.UpdateShopRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.updateShop,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Lists the shops in the caller's partition.
  Future<v1commerce.ListShopsResponse> listShops(
    v1commerce.ListShopsRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.listShops,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Resolves the currency the caller most likely trades in: their currency
  /// setting, else the locale of the device they are signed in on, else the
  /// country of their first profile address. CreateShop applies the same
  /// default when no currency is given.
  Future<v1commerce.ResolveDefaultCurrencyResponse> resolveDefaultCurrency(
    v1commerce.ResolveDefaultCurrencyRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.resolveDefaultCurrency,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates a new product in the catalog.
  Future<v1commerce.CreateProductResponse> createProduct(
    v1commerce.CreateProductRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createProduct,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Retrieves a product by its ID.
  Future<v1commerce.GetProductResponse> getProduct(
    v1commerce.GetProductRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.getProduct,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Lists products belonging to a shop, with optional search and filtering.
  Future<v1commerce.ListProductsResponse> listProducts(
    v1commerce.ListProductsRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.listProducts,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates a new variant for a product.
  Future<v1commerce.CreateProductVariantResponse> createProductVariant(
    v1commerce.CreateProductVariantRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createProductVariant,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Updates an existing product variant.
  Future<v1commerce.UpdateProductVariantResponse> updateProductVariant(
    v1commerce.UpdateProductVariantRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.updateProductVariant,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Updates a product: details, fulfilment type, status, and its payment
  /// policy override.
  Future<v1commerce.UpdateProductResponse> updateProduct(
    v1commerce.UpdateProductRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.updateProduct,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Lists the variants of a product.
  Future<v1commerce.ListProductVariantsResponse> listProductVariants(
    v1commerce.ListProductVariantsRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.listProductVariants,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Adds goods received from a supplier to a variant's stock. Internal: the
  /// procurement service calls it once per goods receipt line, and a repeated
  /// reference adds nothing (it answers with the stock as it stands).
  Future<v1commerce.ReceiveStockResponse> receiveStock(
    v1commerce.ReceiveStockRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.receiveStock,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  Future<v1commerce.CreateCartResponse> createCart(
    v1commerce.CreateCartRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createCart,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  Future<v1commerce.GetCartResponse> getCart(
    v1commerce.GetCartRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.getCart,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  Future<v1commerce.AddCartLineResponse> addCartLine(
    v1commerce.AddCartLineRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.addCartLine,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  Future<v1commerce.RemoveCartLineResponse> removeCartLine(
    v1commerce.RemoveCartLineRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.removeCartLine,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  Future<v1commerce.CreateOrderFromCartResponse> createOrderFromCart(
    v1commerce.CreateOrderFromCartRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createOrderFromCart,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates an order and reserves stock atomically.
  /// The server MUST:
  /// - validate all variants belong to the shop
  /// - validate sufficient stock
  /// - decrement stock
  /// - snapshot price and name
  /// - compute totals
  /// The order is created in CONFIRMED state
  /// (since this API does not handle payments).
  Future<v1commerce.CreateOrderResponse> createOrder(
    v1commerce.CreateOrderRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createOrder,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Previews the layaway plan an order of these lines would get, under the
  /// shop's offer and the seller's billing layaway policy. Creates nothing.
  Future<v1commerce.QuoteOrderLayawayResponse> quoteOrderLayaway(
    v1commerce.QuoteOrderLayawayRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.quoteOrderLayaway,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Retrieves an order by ID.
  Future<v1commerce.GetOrderResponse> getOrder(
    v1commerce.GetOrderRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.getOrder,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Lists orders for a shop, with optional search and filtering.
  Future<v1commerce.ListOrdersResponse> listOrders(
    v1commerce.ListOrdersRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.listOrders,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Starts payment for an order: creates a hosted checkout session and
  /// returns the page the buyer should be sent to. Idempotent per order.
  Future<v1commerce.CheckoutOrderResponse> checkoutOrder(
    v1commerce.CheckoutOrderRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.checkoutOrder,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Marks an order paid after verifying the checkout session with the
  /// payment service. Safe to call repeatedly; used by staff and by the
  /// scheduled reconciler.
  Future<v1commerce.ConfirmOrderPaymentResponse> confirmOrderPayment(
    v1commerce.ConfirmOrderPaymentRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.confirmOrderPayment,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Cancels an unfulfilled order and returns its stock. Buyers may cancel
  /// their own unpaid orders; staff may cancel any unfulfilled order.
  Future<v1commerce.CancelOrderResponse> cancelOrder(
    v1commerce.CancelOrderRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.cancelOrder,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Records a payment the shop took itself (cash, bank transfer, a till) as
  /// an instalment against the order. Staff only. A reference already
  /// recorded on the order is returned as-is, so retries are safe.
  Future<v1commerce.RecordOrderPaymentResponse> recordOrderPayment(
    v1commerce.RecordOrderPaymentRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.recordOrderPayment,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Settles a refund the payment service failed: send it again, or record
  /// that the shop paid the buyer back itself. Staff only.
  Future<v1commerce.ResolveOrderRefundResponse> resolveOrderRefund(
    v1commerce.ResolveOrderRefundRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.resolveOrderRefund,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Lists payment and lifecycle signals for an order, or for every order in
  /// a shop, oldest first. The same events are pushed to the shop's webhook.
  Future<v1commerce.ListOrderEventsResponse> listOrderEvents(
    v1commerce.ListOrderEventsRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.listOrderEvents,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Reconciles orders awaiting payment against the payment service and
  /// expires reservations whose payment window has lapsed. Scheduled.
  Future<v1commerce.ReconcilePaymentsResponse> reconcilePayments(
    v1commerce.ReconcilePaymentsRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.reconcilePayments,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Posts one balanced ledger transaction per shop for a trading day,
  /// merging that day's paid and refunded orders. Scheduled end of day.
  Future<v1commerce.RunEndOfDayLedgerResponse> runEndOfDayLedger(
    v1commerce.RunEndOfDayLedgerRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.runEndOfDayLedger,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates a fulfilment for an order.
  /// A fulfilment may contain a subset of order lines.
  /// Quantity per line MUST NOT exceed remaining unfulfilled quantity.
  Future<v1commerce.CreateFulfilmentResponse> createFulfilment(
    v1commerce.CreateFulfilmentRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.createFulfilment,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Updates a fulfilment (e.g. adding tracking number, marking as shipped).
  Future<v1commerce.UpdateFulfilmentResponse> updateFulfilment(
    v1commerce.UpdateFulfilmentRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.updateFulfilment,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Retrieves a fulfilment by ID.
  Future<v1commerce.GetFulfilmentResponse> getFulfilment(
    v1commerce.GetFulfilmentRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.getFulfilment,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Lists an order's fulfilments, oldest first.
  Future<v1commerce.ListFulfilmentsResponse> listFulfilments(
    v1commerce.ListFulfilmentsRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.listFulfilments,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates or updates a price list.
  Future<v1commerce.PriceListSaveResponse> priceListSave(
    v1commerce.PriceListSaveRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.priceListSave,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Retrieves a price list by ID.
  Future<v1commerce.PriceListGetResponse> priceListGet(
    v1commerce.PriceListGetRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.priceListGet,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Searches price lists for a shop.
  Future<v1commerce.PriceListSearchResponse> priceListSearch(
    v1commerce.PriceListSearchRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.priceListSearch,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Replaces all entries for the given variants in a price list.
  Future<v1commerce.PriceListEntryBatchSaveResponse> priceListEntryBatchSave(
    v1commerce.PriceListEntryBatchSaveRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.priceListEntryBatchSave,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates or updates a customer-to-price-list assignment.
  Future<v1commerce.CustomerPriceListAssignmentSaveResponse> customerPriceListAssignmentSave(
    v1commerce.CustomerPriceListAssignmentSaveRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.customerPriceListAssignmentSave,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Searches customer price list assignments.
  Future<v1commerce.CustomerPriceListAssignmentSearchResponse> customerPriceListAssignmentSearch(
    v1commerce.CustomerPriceListAssignmentSearchRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.customerPriceListAssignmentSearch,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates or updates a customer price override for a specific variant.
  Future<v1commerce.CustomerPriceOverrideSaveResponse> customerPriceOverrideSave(
    v1commerce.CustomerPriceOverrideSaveRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.customerPriceOverrideSave,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Searches customer price overrides.
  Future<v1commerce.CustomerPriceOverrideSearchResponse> customerPriceOverrideSearch(
    v1commerce.CustomerPriceOverrideSearchRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.customerPriceOverrideSearch,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Creates or updates a discount rule.
  Future<v1commerce.DiscountRuleSaveResponse> discountRuleSave(
    v1commerce.DiscountRuleSaveRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.discountRuleSave,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Searches discount rules for a shop.
  Future<v1commerce.DiscountRuleSearchResponse> discountRuleSearch(
    v1commerce.DiscountRuleSearchRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.discountRuleSearch,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Approves a discount rule that requires approval, so pricing may apply
  /// it automatically.
  Future<v1commerce.DiscountRuleApproveResponse> discountRuleApprove(
    v1commerce.DiscountRuleApproveRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.discountRuleApprove,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }

  /// Resolves the effective price for a variant given customer and quantity context.
  Future<v1commerce.ResolvePriceResponse> resolvePrice(
    v1commerce.ResolvePriceRequest input, {
    connect.Headers? headers,
    connect.AbortSignal? signal,
    Function(connect.Headers)? onHeader,
    Function(connect.Headers)? onTrailer,
  }) {
    return connect.Client(_transport).unary(
      specs.CommerceService.resolvePrice,
      input,
      signal: signal,
      headers: headers,
      onHeader: onHeader,
      onTrailer: onTrailer,
    );
  }
}
