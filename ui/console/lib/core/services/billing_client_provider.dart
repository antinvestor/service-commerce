import 'package:antinvestor_api_billing/antinvestor_api_billing.dart'
    show BillingServiceClient;
import 'package:antinvestor_ui_core/api/api_base.dart';
import 'package:connectrpc/connect.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'api_config.dart';

/// Connect transport pointed at the billing service, built like the
/// commerce and payment transports: the signed-in user's token, so billing
/// answers for the user's own partition (the shop's seller partition).
/// The runtime replaces it with an auth-runtime transport
/// (see `transport_overrides.dart`).
final billingTransportProvider = Provider<Transport>((ref) {
  final tokenProvider = ref.watch(authTokenProviderProvider);
  return createTransport(tokenProvider, baseUrl: ApiConfig.billingBaseUrl);
});

/// Billing client for console-owned features: the shop settings layaway
/// card reads and sets the partition's layaway policy with it.
final billingServiceClientProvider = Provider<BillingServiceClient>((ref) {
  return BillingServiceClient(ref.watch(billingTransportProvider));
});
