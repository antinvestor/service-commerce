import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_core/permissions/permission_provider.dart';
import 'package:antinvestor_ui_orders/src/providers/order_providers.dart';
import 'package:antinvestor_ui_orders/src/providers/order_transport_provider.dart';
import 'package:antinvestor_ui_orders/src/widgets/order_payment_panel.dart';
import 'package:connectrpc/connect.dart';
import 'package:connectrpc/test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fixtures.dart';

/// The commerce order RPCs the panel uses for a layaway order.
class _Backend {
  _Backend(this.order);

  Order order;
  final checkouts = <CheckoutOrderRequest>[];
  final cancels = <CancelOrderRequest>[];
  Object? cancelError;

  CommerceServiceClient client() => CommerceServiceClient(
    FakeTransportBuilder()
        .unary(
          CommerceService.getOrder,
          (req, _) => GetOrderResponse(order: order),
        )
        .unary(CommerceService.checkoutOrder, (req, _) {
          checkouts.add(req);
          return CheckoutOrderResponse(
            checkoutUrl: 'https://pay.example/next',
            amount: req.hasAmount() ? req.amount : order.layaway.balance,
            order: order,
          );
        })
        .unary(CommerceService.cancelOrder, (req, _) {
          cancels.add(req);
          final error = cancelError;
          if (error != null) throw error;
          order = cancelledOrder();
          return CancelOrderResponse(order: order);
        })
        .build(),
  );
}

class _Harness extends ConsumerWidget {
  const _Harness();

  @override
  Widget build(BuildContext context, WidgetRef ref) => ref
      .watch(orderByIdProvider('ord-7'))
      .when(
        loading: () => const CircularProgressIndicator(),
        error: (e, _) => Text('error: $e'),
        data: (order) => OrderPaymentPanel(order: order),
      );
}

Future<void> _pump(
  WidgetTester tester,
  _Backend backend, {
  Set<String> permissions = const {'order_manage'},
}) async {
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        orderServiceClientProvider.overrideWithValue(backend.client()),
        userPermissionsProvider.overrideWith((ref) async => permissions),
      ],
      child: const MaterialApp(
        home: Scaffold(body: SingleChildScrollView(child: _Harness())),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('a layaway order shows its plan instead of the generic totals', (
    tester,
  ) async {
    await _pump(tester, _Backend(workedOrder()));
    expect(find.byKey(const ValueKey('layaway-plan-card')), findsOneWidget);
    expect(find.byKey(const ValueKey('payment-balance')), findsNothing);
    expect(find.text('Pay next instalment (KES 3,000)'), findsOneWidget);
    expect(find.text('Record payment'), findsOneWidget);
    expect(find.text('Plan invoice'), findsOneWidget);
    expect(find.text('Cancel plan'), findsOneWidget);
    expect(find.text('Cancel and refund'), findsNothing);
  });

  testWidgets('pay next instalment opens checkout for the next minimum', (
    tester,
  ) async {
    final backend = _Backend(workedOrder());
    await _pump(tester, backend);
    await tester.tap(find.byKey(const ValueKey('layaway-pay-next')));
    await tester.pumpAndSettle();
    expect(backend.checkouts, hasLength(1));
    expect(minor(backend.checkouts.single.amount), 300000);
  });

  testWidgets('when the next instalment is the balance, no amount is sent', (
    tester,
  ) async {
    final order = workedOrder()
      ..layaway.balance = kes(3000)
      ..layaway.nextMinimum = kes(3000);
    final backend = _Backend(order);
    await _pump(tester, backend);
    await tester.tap(find.byKey(const ValueKey('layaway-pay-next')));
    await tester.pumpAndSettle();
    expect(backend.checkouts.single.hasAmount(), isFalse);
  });

  testWidgets(
    'cancel says what is refunded, and keeping the plan does nothing',
    (tester) async {
      final order = workedOrder()..layaway.cancellationFeePercent = 10;
      final backend = _Backend(order);
      await _pump(tester, backend);

      await tester.tap(find.byKey(const ValueKey('layaway-cancel')));
      await tester.pumpAndSettle();
      expect(find.text('Cancel this layaway plan?'), findsOneWidget);
      expect(
        find.textContaining(
          'The 10% cancellation fee (KES 600) is kept and KES 5,400 is refunded',
        ),
        findsOneWidget,
      );
      expect(
        find.textContaining('unpaid KES 6,000 is written off'),
        findsOneWidget,
      );
      await tester.tap(find.text('Keep plan'));
      await tester.pumpAndSettle();
      expect(backend.cancels, isEmpty);

      await tester.tap(find.byKey(const ValueKey('layaway-cancel')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('cancel-layaway-reason')),
        'Buyer moved away',
      );
      await tester.tap(find.byKey(const ValueKey('cancel-layaway-confirm')));
      await tester.pumpAndSettle();
      expect(backend.cancels.single.reason, 'Buyer moved away');
      expect(
        find.text('Plan cancelled. Any refund is sent automatically.'),
        findsOneWidget,
      );
      // The reloaded order shows how the plan ended, with no more actions.
      expect(find.text('Refund due: KES 5,400'), findsOneWidget);
      expect(find.byKey(const ValueKey('layaway-cancel')), findsNothing);
      expect(find.byKey(const ValueKey('layaway-pay-next')), findsNothing);
    },
  );

  testWidgets('a refused cancel is reported', (tester) async {
    final backend = _Backend(workedOrder())
      ..cancelError = ConnectException(
        Code.unavailable,
        'the layaway plan could not be cancelled just now; please try again',
      );
    await _pump(tester, backend);
    await tester.tap(find.byKey(const ValueKey('layaway-cancel')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('cancel-layaway-confirm')));
    await tester.pumpAndSettle();
    expect(find.textContaining('could not be cancelled'), findsOneWidget);
  });

  testWidgets('without order_manage the plan is read-only', (tester) async {
    await _pump(tester, _Backend(workedOrder()), permissions: const {});
    expect(find.byKey(const ValueKey('layaway-plan-card')), findsOneWidget);
    expect(find.byKey(const ValueKey('layaway-pay-next')), findsNothing);
    expect(find.byKey(const ValueKey('layaway-cancel')), findsNothing);
  });

  testWidgets('an ended plan keeps only the invoice link', (tester) async {
    await _pump(tester, _Backend(cancelledOrder(refunded: true)));
    expect(find.text('Refunded: KES 5,400'), findsOneWidget);
    expect(find.byKey(const ValueKey('layaway-invoice')), findsOneWidget);
    expect(find.byKey(const ValueKey('layaway-record-payment')), findsNothing);
    expect(find.byKey(const ValueKey('layaway-cancel')), findsNothing);
  });
}
