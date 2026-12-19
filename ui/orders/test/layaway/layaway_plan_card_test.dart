import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_orders/src/widgets/layaway_chip.dart';
import 'package:antinvestor_ui_orders/src/widgets/layaway_plan_card.dart';
import 'package:antinvestor_ui_orders/src/widgets/order_card.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fixtures.dart';

Future<void> _pump(WidgetTester tester, Widget child, {Size? size}) async {
  if (size != null) {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
  }
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(body: SingleChildScrollView(child: child)),
    ),
  );
}

String _text(WidgetTester tester, String key) {
  final widget = tester.widget(find.byKey(ValueKey(key)));
  if (widget is Text) return widget.data ?? widget.textSpan!.toPlainText();
  throw StateError('$key is not text');
}

void main() {
  group('LayawayPlanCard', () {
    testWidgets('an active plan shows the six facts', (tester) async {
      await _pump(tester, LayawayPlanCard(order: workedOrder()));

      // 1. Layaway and the items.
      expect(find.text('Layaway'), findsOneWidget);
      expect(find.text('Three-seat sofa, 2 × Cushion'), findsOneWidget);
      // 2. Progress.
      final bar = tester.widget<LinearProgressIndicator>(
        find.byKey(const ValueKey('layaway-progress')),
      );
      expect(bar.value, 0.5);
      // 3. Paid X of Y and the balance.
      expect(
        _text(tester, 'layaway-paid'),
        'KES 6,000 of KES 12,000 paid  (50%)',
      );
      expect(_text(tester, 'layaway-balance'), 'Balance KES 6,000');
      // 4. Next payment.
      expect(
        _text(tester, 'layaway-next'),
        'Next payment KES 3,000 due 18 Dec 2026',
      );
      // 5. Schedule with statuses.
      expect(find.text('Schedule · 4 payments, weekly'), findsOneWidget);
      expect(find.text('Deposit · 4 Dec 2026'), findsOneWidget);
      expect(find.text('Instalment 3 · 18 Dec 2026'), findsOneWidget);
      expect(find.text('Paid'), findsNWidgets(2));
      expect(find.byIcon(Icons.check), findsNWidgets(2), reason: 'paid ✓');
      expect(find.text('Upcoming'), findsNWidgets(2));
      // 6. Reserved until.
      expect(_text(tester, 'layaway-reserved'), 'Reserved until 25 Dec 2026');
      expect(find.text('Active'), findsOneWidget);
    });

    testWidgets('an overdue plan says how to keep it', (tester) async {
      await _pump(tester, LayawayPlanCard(order: overdueOrder()));
      expect(
        _text(tester, 'layaway-next'),
        'Overdue since 18 Dec 2026, pay by 25 Dec 2026 to keep the plan',
      );
      expect(find.text('Overdue'), findsOneWidget);
      expect(find.text('Due'), findsOneWidget);
      final next = tester.widget<Text>(
        find.byKey(const ValueKey('layaway-next')),
      );
      final context = tester.element(
        find.byKey(const ValueKey('layaway-next')),
      );
      expect(next.style?.color, Theme.of(context).colorScheme.error);
    });

    testWidgets('awaiting deposit is named and still reserved', (tester) async {
      await _pump(
        tester,
        LayawayPlanCard(
          order: workedOrder(
            status: LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT,
          ),
        ),
      );
      expect(find.text('Awaiting deposit'), findsOneWidget);
      expect(find.byKey(const ValueKey('layaway-reserved')), findsOneWidget);
    });

    testWidgets('a cancelled plan shows the fee kept and the refund due', (
      tester,
    ) async {
      await _pump(tester, LayawayPlanCard(order: cancelledOrder()));
      expect(find.text('Cancelled'), findsOneWidget);
      expect(find.text('The plan was cancelled.'), findsOneWidget);
      expect(find.text('Fee kept: KES 600'), findsOneWidget);
      expect(find.text('Refund due: KES 5,400'), findsOneWidget);
      expect(find.byKey(const ValueKey('layaway-next')), findsNothing);
      expect(
        find.byKey(const ValueKey('layaway-reserved')),
        findsNothing,
        reason: 'nothing is held once the plan has ended',
      );
    });

    testWidgets('then what was refunded', (tester) async {
      await _pump(
        tester,
        LayawayPlanCard(order: cancelledOrder(refunded: true)),
      );
      expect(find.text('Refunded: KES 5,400'), findsOneWidget);
      expect(find.text('Refund due: KES 5,400'), findsNothing);
    });

    testWidgets('completed, forfeited and lapsed plans', (tester) async {
      await _pump(
        tester,
        LayawayPlanCard(
          order: workedOrder(status: LayawayStatus.LAYAWAY_STATUS_COMPLETED),
        ),
      );
      expect(find.text('Paid in full'), findsOneWidget);
      expect(
        find.text('Paid in full. The items can be released.'),
        findsOneWidget,
      );

      await _pump(
        tester,
        LayawayPlanCard(
          order: workedOrder(status: LayawayStatus.LAYAWAY_STATUS_FORFEITED),
        ),
      );
      expect(find.text('Forfeited'), findsOneWidget);
      expect(
        find.text('The plan ended because an instalment was not paid in time.'),
        findsOneWidget,
      );

      await _pump(
        tester,
        LayawayPlanCard(
          order: workedOrder(status: LayawayStatus.LAYAWAY_STATUS_LAPSED),
        ),
      );
      expect(find.text('Lapsed'), findsOneWidget);
    });

    testWidgets('a flexible plan shows paid-to-date targets', (tester) async {
      final order = workedOrder()..layaway.flexible = true;
      await _pump(tester, LayawayPlanCard(order: order));
      expect(find.text('Schedule (paid-to-date targets)'), findsOneWidget);
      expect(find.text('KES 9,000 by then'), findsOneWidget);
    });

    testWidgets('fits a phone without overflow', (tester) async {
      await _pump(
        tester,
        LayawayPlanCard(order: overdueOrder()),
        size: const Size(390, 1200),
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('order list chip', () {
    testWidgets('a running plan shows its paid share', (tester) async {
      await _pump(tester, OrderCard(order: workedOrder()));
      expect(find.text('Layaway · 50% paid'), findsOneWidget);
    });

    testWidgets('an overdue plan stands out', (tester) async {
      await _pump(tester, LayawayChip(plan: overdueOrder().layaway));
      expect(find.text('Layaway · overdue'), findsOneWidget);
      expect(find.byIcon(Icons.warning_amber_rounded), findsOneWidget);
    });

    testWidgets('an order not on layaway has no chip', (tester) async {
      await _pump(
        tester,
        OrderCard(
          order: Order(id: 'o', orderNumber: '1'),
        ),
      );
      expect(find.byType(LayawayChip), findsNothing);
    });
  });
}
