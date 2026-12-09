// Renders the console's layaway screens to docs/screenshots/layaway at
// phone (390) and desktop (1280) widths, light and dark, from the spec's
// worked plan. Not part of `flutter test`; run from ui/console with:
//
//   flutter test screenshots/layaway_screenshots_test.dart --update-goldens
//
// Text is set in Roboto from the Flutter SDK (the console's Inter is
// fetched at run time, which tests cannot do); colours are the console's.
import 'dart:io';

import 'package:antinvestor_api_billing/antinvestor_api_billing.dart'
    as billing;
import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
// Money is not re-exported by the commerce barrel.
// ignore: implementation_imports
import 'package:antinvestor_api_commerce/src/common/v1/money.pb.dart'
    show Money;
import 'package:antinvestor_api_profile/antinvestor_api_profile.dart'
    show ProfileObject;
import 'package:antinvestor_ui_catalog/antinvestor_ui_catalog.dart';
import 'package:antinvestor_ui_core/permissions/permission_provider.dart';
import 'package:antinvestor_ui_orders/antinvestor_ui_orders.dart';
import 'package:antinvestor_ui_profile/antinvestor_ui_profile.dart'
    show profileByIdProvider;
import 'package:connectrpc/test.dart';
import 'package:console/core/services/billing_client_provider.dart';
import 'package:console/core/services/commerce_client_provider.dart';
import 'package:console/core/theme/app_colors.dart';
import 'package:console/features/auth/data/auth_state_provider.dart';
import 'package:console/features/settings/shop_settings_section.dart';
import 'package:fixnum/fixnum.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

const _out = '../../../docs/screenshots/layaway';

Future<void> _loadFonts() async {
  final root =
      Platform.environment['FLUTTER_ROOT'] ??
      File(Platform.resolvedExecutable).parent.parent.parent.parent.parent.path;
  final fonts = '$root/bin/cache/artifacts/material_fonts';
  Future<void> load(String family, List<String> files) async {
    final loader = FontLoader(family);
    for (final f in files) {
      final bytes = File('$fonts/$f').readAsBytesSync();
      loader.addFont(Future.value(ByteData.view(bytes.buffer)));
    }
    await loader.load();
  }

  await load('Roboto', [
    'Roboto-Regular.ttf',
    'Roboto-Medium.ttf',
    'Roboto-Bold.ttf',
    'Roboto-Black.ttf',
  ]);
  await load('MaterialIcons', ['MaterialIcons-Regular.otf']);
}

ThemeData _theme(Brightness brightness) {
  final light = brightness == Brightness.light;
  final dark = AppColors.primarySwatch[900]!;
  final scheme = ColorScheme(
    brightness: brightness,
    primary: light ? AppColors.primary : AppColors.primarySwatch[200]!,
    onPrimary: light ? AppColors.onPrimary : dark,
    primaryContainer: AppColors.primarySwatch[100]!,
    onPrimaryContainer: AppColors.primarySwatch[900]!,
    secondary: AppColors.secondary,
    onSecondary: Colors.white,
    tertiary: AppColors.tertiary,
    onTertiary: Colors.white,
    error: light ? AppColors.error : const Color(0xFFF97066),
    onError: Colors.white,
    surface: light ? AppColors.surface : dark,
    onSurface: light ? AppColors.onSurface : Colors.white,
    surfaceContainerLow: light
        ? const Color(0xFFF7F8FA)
        : Color.lerp(dark, Colors.white, 0.05)!,
    surfaceContainerHighest: light
        ? AppColors.surfaceVariant
        : Color.lerp(dark, Colors.white, 0.14)!,
    onSurfaceVariant: light
        ? AppColors.onSurfaceMuted
        : const Color(0xFFB4BCC8),
    outline: AppColors.border,
    outlineVariant: light
        ? AppColors.divider
        : Color.lerp(dark, Colors.white, 0.18)!,
  );
  return ThemeData(
    useMaterial3: true,
    brightness: brightness,
    colorScheme: scheme,
    fontFamily: 'Roboto',
    scaffoldBackgroundColor: light ? AppColors.background : dark,
  );
}

Money _kes(int units) => Money(currencyCode: 'KES', units: Int64(units));

Timestamp _utc(int y, int m, int d) =>
    Timestamp.fromDateTime(DateTime.utc(y, m, d, 10));

OrderLayawayEntry _entry(int n, int day, LayawayEntryStatus status) =>
    OrderLayawayEntry(
      number: n,
      dueAt: _utc(2026, 12, day),
      amount: _kes(3000),
      cumulative: _kes(3000 * n),
      status: status,
    );

Order _order(
  String id,
  String number,
  String profile, {
  LayawayStatus status = LayawayStatus.LAYAWAY_STATUS_ACTIVE,
  int paid = 6000,
}) {
  final entries = [
    for (var n = 1; n <= 4; n++)
      _entry(
        n,
        4 + 7 * (n - 1),
        n * 3000 <= paid
            ? LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PAID
            : status == LayawayStatus.LAYAWAY_STATUS_OVERDUE &&
                  n * 3000 == paid + 3000
            ? LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_DUE
            : LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_UPCOMING,
      ),
  ];
  final next = paid ~/ 3000;
  return Order(
    id: id,
    orderNumber: number,
    profileId: profile,
    status: OrderStatus.ORDER_STATUS_CONFIRMED,
    paymentStatus: PaymentStatus.PAYMENT_STATUS_PARTIALLY_PAID,
    fulfilmentStatus: FulfilmentStatus.FULFILMENT_STATUS_PENDING,
    createdAt: _utc(2026, 12, 4),
    subtotal: _kes(12000),
    total: _kes(12000),
    amountPaid: _kes(paid),
    balance: _kes(12000 - paid),
    lines: [
      OrderLine(
        id: 'line-1',
        nameSnapshot: 'Three-seat sofa',
        skuSnapshot: 'SOFA-3',
        quantity: Int64(1),
        unitPrice: _kes(12000),
        totalPrice: _kes(12000),
      ),
    ],
    payments: [
      OrderPayment(
        amount: _kes(3000),
        source: OrderPaymentSource.ORDER_PAYMENT_SOURCE_CHECKOUT,
        reference: 'cs_7Hd2',
        paidAt: _utc(2026, 12, 4),
      ),
      if (paid >= 6000)
        OrderPayment(
          amount: _kes(3000),
          source: OrderPaymentSource.ORDER_PAYMENT_SOURCE_RECORDED,
          reference: 'Cash 0412',
          paidAt: _utc(2026, 12, 11),
          recordedBy: 'Wanjiru',
        ),
    ],
    layaway: OrderLayaway(
      status: status,
      frequency: LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY,
      instalments: 4,
      instalmentsPaid: next,
      paid: _kes(paid),
      balance: _kes(12000 - paid),
      total: _kes(12000),
      deposit: _kes(3000),
      nextMinimum: _kes(3000),
      nextDueAt: _utc(2026, 12, 4 + 7 * next),
      graceEndsAt: status == LayawayStatus.LAYAWAY_STATUS_OVERDUE
          ? _utc(2026, 12, 25)
          : null,
      reservedUntil: _utc(2027, 1, 1),
      paidPercent: paid * 100 ~/ 12000,
      graceDays: 7,
      cancellationFeePercent: 10,
      customerCanCancel: true,
      invoiceUrl: 'https://pay.example/d/inv_7',
      schedule: entries,
    ),
  );
}

final _orders = [
  _order('ord-7', 'ORD-000007', 'p-amina'),
  _order(
    'ord-8',
    'ORD-000008',
    'p-otieno',
    status: LayawayStatus.LAYAWAY_STATUS_OVERDUE,
    paid: 3000,
  ),
  _order('ord-9', 'ORD-000009', 'p-wanjiku', paid: 9000),
];

const _names = {
  'p-amina': 'Amina Hassan',
  'p-otieno': 'Otieno Ouma',
  'p-wanjiku': 'Wanjiku Kamau',
};

CommerceServiceClient _commerce() => CommerceServiceClient(
  FakeTransportBuilder()
      .unary(
        CommerceService.getOrder,
        (req, _) =>
            GetOrderResponse(order: _orders.firstWhere((o) => o.id == req.id)),
      )
      .unary(
        CommerceService.listFulfilments,
        (req, _) => ListFulfilmentsResponse(),
      )
      .unary(
        CommerceService.listOrderEvents,
        (req, _) => ListOrderEventsResponse(),
      )
      .unary(
        CommerceService.listOrders,
        (req, _) => ListOrdersResponse(
          orders: _orders,
          layawayTotals: LayawayTotals(
            depositsHeld: _kes(18000),
            balanceOutstanding: _kes(18000),
            refundPending: _kes(5400),
            plans: 3,
            overdue: 1,
          ),
        ),
      )
      .unary(
        CommerceService.listShops,
        (req, _) => ListShopsResponse(
          shops: [
            Shop(
              id: 'shop-1',
              name: 'Mama Njeri Furniture',
              slug: 'njeri',
              currency: 'KES',
              status: ShopStatus.SHOP_STATUS_ACTIVE,
              publicStorefront: true,
              paymentPolicy: PaymentPolicy(
                minDepositPercent: 25,
                layaway: LayawayOffer(
                  enabled: true,
                  frequencies: [
                    LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY,
                    LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY,
                  ],
                  instalmentOptions: [2, 3, 4, 6],
                  allowFlexible: true,
                ),
              ),
            ),
          ],
        ),
      )
      .build(),
);

billing.BillingServiceClient _billing() => billing.BillingServiceClient(
  FakeTransportBuilder()
      .unary(
        billing.BillingService.getLayawayPolicy,
        (req, _) => billing.GetLayawayPolicyResponse(
          data: billing.LayawayPolicy(
            enabled: true,
            minDepositPercent: 20,
            maxTermDays: 90,
            frequencies: const [
              billing.LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY,
              billing.LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY,
              billing.LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY,
            ],
            maxInstalments: 12,
            depositWindowHours: 48,
            flexible: true,
            minPaymentPercent: 10,
            graceDays: 7,
            reminderDays: const [-3, 0, 1],
            cancellationFeePercent: 10,
            customerCancel: true,
          ),
        ),
      )
      .build(),
);

class _SignedIn extends AuthStateNotifier {
  @override
  Future<AuthState> build() async => AuthState.authenticated;
}

Future<void> _shoot(
  WidgetTester tester,
  String name,
  Widget page, {
  Future<void> Function(WidgetTester)? before,
}) async {
  for (final (size, width, height) in [
    ('phone', 390.0, 1900.0),
    ('desktop', 1280.0, 1100.0),
  ]) {
    for (final brightness in Brightness.values) {
      tester.view.physicalSize = Size(width, height);
      tester.view.devicePixelRatio = 1;
      await tester.pumpWidget(
        ProviderScope(
          key: UniqueKey(),
          overrides: [
            consoleAuthStateProvider.overrideWith(_SignedIn.new),
            orderServiceClientProvider.overrideWithValue(_commerce()),
            commerceServiceClientProvider.overrideWithValue(_commerce()),
            billingServiceClientProvider.overrideWithValue(_billing()),
            layawayClockProvider.overrideWithValue(
              () => DateTime.utc(2026, 12, 14),
            ),
            userPermissionsProvider.overrideWith(
              (ref) async => <String>{
                'order_view',
                'order_manage',
                'fulfilment_view',
                'shop_update',
              },
            ),
            profileByIdProvider.overrideWith(
              (ref, id) async => ProfileObject(
                id: id,
                properties: Struct(
                  fields: {
                    'name': Value(stringValue: _names[id] ?? id),
                  }.entries,
                ),
              ),
            ),
          ],
          child: MaterialApp(
            debugShowCheckedModeBanner: false,
            theme: _theme(brightness),
            home: page,
          ),
        ),
      );
      await tester.pumpAndSettle();
      if (before != null) await before(tester);
      await expectLater(
        find.byType(MaterialApp),
        matchesGoldenFile('$_out/console-$name-$size-${brightness.name}.png'),
      );
    }
  }
  tester.view.reset();
}

void main() {
  setUpAll(_loadFonts);

  testWidgets('order with the plan card', (tester) async {
    await _shoot(
      tester,
      'order-plan',
      const OrderDetailScreen(orderId: 'ord-7'),
    );
  });

  testWidgets('overdue order', (tester) async {
    await _shoot(
      tester,
      'order-overdue',
      const OrderDetailScreen(orderId: 'ord-8'),
    );
  });

  testWidgets('layaway plans view', (tester) async {
    await _shoot(
      tester,
      'layaway-plans',
      const LayawayPlansScreen(shopId: 'shop-1'),
    );
  });

  testWidgets('settings layaway card', (tester) async {
    await _shoot(
      tester,
      'settings-layaway',
      const Scaffold(
        body: SingleChildScrollView(
          padding: EdgeInsets.all(24),
          child: ShopSettingsSection(),
        ),
      ),
      before: (tester) async {
        // Bring the payment policy and seller policy into view.
        await tester.scrollUntilVisible(
          find.byKey(const Key('layaway-policy-card')),
          300,
          scrollable: find.byType(Scrollable).first,
        );
        await tester.pumpAndSettle();
      },
    );
  });

  testWidgets('product layaway override', (tester) async {
    await _shoot(
      tester,
      'product-layaway-override',
      Scaffold(
        body: SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 560),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const Text(
                    'Product payment policy',
                    style: TextStyle(fontSize: 18, fontWeight: FontWeight.w600),
                  ),
                  PaymentPolicyEditor(
                    initial: PaymentPolicy(
                      layaway: LayawayOffer(
                        enabled: true,
                        frequencies: [
                          LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY,
                        ],
                        instalmentOptions: [3, 4, 6],
                      ),
                    ),
                    allowInherit: true,
                    onChanged: (_) {},
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  });
}
