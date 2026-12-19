import 'package:antinvestor_api_billing/antinvestor_api_billing.dart'
    as billing;
import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_core/permissions/permission_provider.dart';
import 'package:connectrpc/test.dart';
import 'package:console/core/services/billing_client_provider.dart';
import 'package:console/core/services/commerce_client_provider.dart';
import 'package:console/features/auth/data/auth_state_provider.dart';
import 'package:console/features/settings/shop_settings_section.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

class _SignedIn extends AuthStateNotifier {
  @override
  Future<AuthState> build() async => AuthState.authenticated;
}

void main() {
  testWidgets(
    'a shop can offer layaway alone, and the seller policy sits beside it',
    (tester) async {
      tester.view.physicalSize = const Size(1000, 3000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final updates = <UpdateShopRequest>[];
      final shop = Shop(
        id: 'shop-1',
        name: 'Mama Njeri Furniture',
        slug: 'njeri',
        currency: 'KES',
        status: ShopStatus.SHOP_STATUS_ACTIVE,
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            consoleAuthStateProvider.overrideWith(_SignedIn.new),
            userPermissionsProvider.overrideWith(
              (ref) async => {'shop_update'},
            ),
            commerceServiceClientProvider.overrideWithValue(
              CommerceServiceClient(
                FakeTransportBuilder()
                    .unary(
                      CommerceService.listShops,
                      (req, _) => ListShopsResponse(shops: [shop]),
                    )
                    .unary(CommerceService.updateShop, (req, _) {
                      updates.add(req);
                      return UpdateShopResponse(shop: shop);
                    })
                    .build(),
              ),
            ),
            billingServiceClientProvider.overrideWithValue(
              billing.BillingServiceClient(
                FakeTransportBuilder()
                    .unary(
                      billing.BillingService.getLayawayPolicy,
                      (req, _) => billing.GetLayawayPolicyResponse(
                        data: billing.LayawayPolicy(
                          enabled: true,
                          minDepositPercent: 20,
                        ),
                      ),
                    )
                    .build(),
              ),
            ),
          ],
          child: const MaterialApp(
            home: Scaffold(
              body: SingleChildScrollView(child: ShopSettingsSection()),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      expect(
        find.text('Not configured: buyers pay the full amount at checkout.'),
        findsOneWidget,
      );
      expect(find.text('Seller layaway policy'), findsOneWidget);
      expect(find.text('Layaway on'), findsOneWidget, reason: 'billing pill');

      await tester.tap(find.byKey(const Key('edit-payment-policy')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Offer layaway'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const Key('save-payment-policy')));
      await tester.pumpAndSettle();

      final saved = updates.single;
      expect(saved.updateMask.paths, ['payment_policy']);
      expect(
        saved.hasPaymentPolicy(),
        isTrue,
        reason: 'layaway alone is not "pay in full"',
      );
      expect(saved.paymentPolicy.allowInstalments, isFalse);
      expect(saved.paymentPolicy.layaway.enabled, isTrue);
    },
  );
}
