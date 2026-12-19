import 'dart:async';

import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_orders/src/providers/layaway_providers.dart';
import 'package:antinvestor_ui_orders/src/providers/order_transport_provider.dart';
import 'package:antinvestor_ui_orders/src/screens/layaway_plans_screen.dart';
import 'package:connectrpc/connect.dart';
import 'package:connectrpc/test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'fixtures.dart';

/// ListOrders as the server answers a layaway filter: the plans and the
/// totals over every match.
class _Backend {
  final requests = <ListOrdersRequest>[];
  List<Order> Function(ListOrdersRequest req) orders = (_) => [
    workedOrder(),
    overdueOrder(),
  ];
  String nextPage = '';
  Object? error;
  Completer<void>? gate;

  /// Holds only requests for a later page.
  Completer<void>? pageGate;

  CommerceServiceClient client() => CommerceServiceClient(
    FakeTransportBuilder().unary(CommerceService.listOrders, (req, _) async {
      requests.add(req);
      final g = gate;
      if (g != null) await g.future;
      final e = error;
      if (e != null) throw e;
      return ListOrdersResponse(
        orders: orders(req),
        nextPage: req.search.cursor.page.isEmpty ? nextPage : '',
        layawayTotals: LayawayTotals(
          depositsHeld: kes(12000),
          balanceOutstanding: kes(12000),
          refundPending: kes(5400),
          plans: 2,
          overdue: 1,
        ),
      );
    }).build(),
  );
}

final _now = DateTime.utc(2026, 12, 14, 9);

Future<void> _pump(WidgetTester tester, _Backend backend, {Size? size}) async {
  if (size != null) {
    tester.view.physicalSize = size;
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
  }
  final router = GoRouter(
    initialLocation: '/orders/layaway',
    routes: [
      GoRoute(
        path: '/orders/layaway',
        builder: (_, _) => const LayawayPlansScreen(shopId: 'shop-1'),
      ),
      GoRoute(
        path: '/orders/:id',
        builder: (_, state) => Text('order ${state.pathParameters['id']}'),
      ),
      GoRoute(path: '/orders', builder: (_, _) => const Text('all orders')),
    ],
  );
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        orderServiceClientProvider.overrideWithValue(backend.client()),
        layawayClockProvider.overrideWithValue(() => _now),
      ],
      child: MaterialApp.router(routerConfig: router),
    ),
  );
}

void main() {
  testWidgets('loading, then the totals and every plan', (tester) async {
    final backend = _Backend()..gate = Completer<void>();
    await _pump(tester, backend);
    await tester.pump();
    expect(find.byType(CircularProgressIndicator), findsOneWidget);

    backend.gate!.complete();
    await tester.pumpAndSettle();

    String total(String key) => tester
        .widget<Semantics>(
          find
              .descendant(
                of: find.byKey(ValueKey('layaway-total-$key')),
                matching: find.byType(Semantics),
              )
              .first,
        )
        .properties
        .label!;
    expect(total('deposits'), 'Deposits held: KES 12,000');
    expect(total('outstanding'), 'Balance outstanding: KES 12,000');
    expect(total('refund'), 'Refund pending: KES 5,400');
    expect(total('plans'), 'Plans: 2');
    expect(total('overdue'), 'Overdue: 1');

    expect(find.byKey(const ValueKey('layaway-row-ord-7')), findsOneWidget);
    expect(find.text('Layaway · 50% paid'), findsOneWidget);
    expect(find.text('Next payment KES 3,000 due 18 Dec 2026'), findsOneWidget);
    expect(find.text('Layaway · overdue'), findsOneWidget);
    expect(
      find.text(
        'Overdue since 18 Dec 2026, pay by 25 Dec 2026 to keep the plan',
      ),
      findsOneWidget,
    );
    expect(find.text('KES 6,000'), findsNWidgets(2), reason: 'each balance');

    final first = backend.requests.single;
    expect(first.shopId, 'shop-1');
    expect(first.layawayOnly, isTrue);
    expect(first.layawayStatuses, [
      LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT,
      LayawayStatus.LAYAWAY_STATUS_ACTIVE,
      LayawayStatus.LAYAWAY_STATUS_OVERDUE,
    ]);
  });

  testWidgets('each tab asks for its filter', (tester) async {
    final backend = _Backend();
    await _pump(tester, backend);
    await tester.pumpAndSettle();

    Future<ListOrdersRequest> open(LayawayTab tab) async {
      final chip = find.byKey(ValueKey('layaway-tab-${tab.name}'));
      await tester.ensureVisible(chip);
      await tester.pumpAndSettle();
      await tester.tap(chip);
      await tester.pumpAndSettle();
      return backend.requests.last;
    }

    final week = await open(LayawayTab.dueThisWeek);
    expect(
      week.layawayDueBefore.toDateTime().toUtc(),
      _now.add(const Duration(days: 7)),
    );
    expect(week.layawayStatuses, hasLength(3));

    expect((await open(LayawayTab.overdue)).layawayStatuses, [
      LayawayStatus.LAYAWAY_STATUS_OVERDUE,
    ]);
    expect((await open(LayawayTab.completed)).layawayStatuses, [
      LayawayStatus.LAYAWAY_STATUS_COMPLETED,
    ]);
    expect((await open(LayawayTab.ended)).layawayStatuses, [
      LayawayStatus.LAYAWAY_STATUS_CANCELLED,
      LayawayStatus.LAYAWAY_STATUS_FORFEITED,
      LayawayStatus.LAYAWAY_STATUS_LAPSED,
    ]);
    final refunds = await open(LayawayTab.refundPending);
    expect(refunds.layawayRefundPending, isTrue);
    expect(refunds.layawayStatuses, isEmpty);
    for (final req in backend.requests) {
      expect(req.layawayOnly, isTrue);
    }
    final selected = tester.widget<ChoiceChip>(
      find.byKey(const ValueKey('layaway-tab-refundPending')),
    );
    expect(selected.selected, isTrue);
  });

  testWidgets('an empty tab says so', (tester) async {
    final backend = _Backend()..orders = (_) => const [];
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    expect(find.text('No layaway plans are running.'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('layaway-tab-overdue')));
    await tester.pumpAndSettle();
    expect(find.text('No plans are overdue.'), findsOneWidget);
  });

  testWidgets('a failure offers a retry', (tester) async {
    final backend = _Backend()
      ..error = ConnectException(Code.unavailable, 'commerce is down');
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    expect(find.text('Could not load layaway plans'), findsOneWidget);

    backend.error = null;
    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('layaway-row-ord-7')), findsOneWidget);
  });

  testWidgets('more plans load on request', (tester) async {
    final backend = _Backend()
      ..nextPage = 'p2'
      ..orders = (req) => req.search.cursor.page.isEmpty
          ? [workedOrder()]
          : [overdueOrder(id: 'ord-9')];
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('layaway-load-more')));
    await tester.pumpAndSettle();
    expect(backend.requests.last.search.cursor.page, 'p2');
    expect(find.byKey(const ValueKey('layaway-row-ord-9')), findsOneWidget);
    expect(find.byKey(const ValueKey('layaway-load-more')), findsNothing);
  });

  testWidgets('a tab chosen while more loads is not overwritten', (
    tester,
  ) async {
    final backend = _Backend()
      ..nextPage = 'p2'
      ..pageGate = Completer<void>()
      ..orders = (req) => req.layawayStatuses.length == 1
          ? [overdueOrder(id: 'ord-over')]
          : [workedOrder(id: 'ord-${req.search.cursor.page}')];
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('layaway-load-more')));
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('layaway-tab-overdue')));
    await tester.pumpAndSettle();
    backend.pageGate!.complete();
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('layaway-row-ord-over')), findsOneWidget);
    expect(find.byKey(const ValueKey('layaway-row-ord-p2')), findsNothing);
    expect(
      tester
          .widget<ChoiceChip>(find.byKey(const ValueKey('layaway-tab-overdue')))
          .selected,
      isTrue,
    );
  });

  testWidgets('a row opens its order', (tester) async {
    await _pump(tester, _Backend());
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('layaway-row-ord-7')));
    await tester.pumpAndSettle();
    expect(find.text('order ord-7'), findsOneWidget);
  });

  for (final (name, size) in [
    ('phone', const Size(390, 1600)),
    ('desktop', const Size(1280, 1000)),
  ]) {
    testWidgets('lays out on a $name without overflow', (tester) async {
      await _pump(tester, _Backend(), size: size);
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.byKey(const ValueKey('layaway-row-ord-8')), findsOneWidget);
    });
  }
}
