import 'dart:async';

import 'package:antinvestor_api_billing/antinvestor_api_billing.dart'
    as billing;
import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart'
    show LayawayOffer, PaymentPolicy, Shop;
import 'package:antinvestor_ui_core/permissions/permission_provider.dart';
import 'package:connectrpc/connect.dart' show Code, ConnectException;
import 'package:connectrpc/test.dart';
import 'package:console/core/services/billing_client_provider.dart';
import 'package:console/features/settings/data/layaway_policy_providers.dart';
import 'package:console/features/settings/data/shop_providers.dart';
import 'package:console/features/settings/layaway_policy_card.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

/// Billing's defaults, as GetLayawayPolicy answers for a new partition.
billing.LayawayPolicy _defaults({bool enabled = false}) =>
    billing.LayawayPolicy(
      enabled: enabled,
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
      cancellationFeePercent: 0,
      customerCancel: true,
    );

class _Billing {
  billing.LayawayPolicy policy = _defaults();
  Object? getError;
  Object? updateError;
  Completer<void>? gate;
  final updates = <billing.UpdateLayawayPolicyRequest>[];

  billing.BillingServiceClient client() => billing.BillingServiceClient(
    FakeTransportBuilder()
        .unary(billing.BillingService.getLayawayPolicy, (req, _) async {
          final g = gate;
          if (g != null) await g.future;
          final e = getError;
          if (e != null) throw e;
          return billing.GetLayawayPolicyResponse(data: policy);
        })
        .unary(billing.BillingService.updateLayawayPolicy, (req, _) {
          updates.add(req);
          final e = updateError;
          if (e != null) throw e;
          policy = req.data;
          return billing.UpdateLayawayPolicyResponse(data: policy);
        })
        .build(),
  );
}

Future<void> _pump(
  WidgetTester tester,
  _Billing backend, {
  Set<String> permissions = const {'shop_update'},
  Size size = const Size(900, 2400),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        billingServiceClientProvider.overrideWithValue(backend.client()),
        userPermissionsProvider.overrideWith((ref) async => permissions),
      ],
      child: const MaterialApp(
        home: Scaffold(body: SingleChildScrollView(child: LayawayPolicyCard())),
      ),
    ),
  );
}

Future<void> _openEditor(WidgetTester tester) async {
  await tester.tap(find.byKey(const Key('edit-layaway-policy')));
  await tester.pumpAndSettle();
}

Future<void> _type(WidgetTester tester, String key, String value) async {
  await tester.enterText(find.byKey(Key('layaway-policy-$key')), value);
  await tester.pump();
}

String? _error(WidgetTester tester, String key) => tester
    .widget<TextField>(
      find.descendant(
        of: find.byKey(Key('layaway-policy-$key')),
        matching: find.byType(TextField),
      ),
    )
    .decoration
    ?.errorText;

void main() {
  testWidgets('loading, then each setting with its explanation', (
    tester,
  ) async {
    final backend = _Billing()..gate = Completer<void>();
    await _pump(tester, backend);
    await tester.pump();
    expect(find.byKey(const Key('layaway-policy-loading')), findsOneWidget);

    backend.gate!.complete();
    await tester.pumpAndSettle();
    expect(find.text('Layaway off'), findsOneWidget);
    expect(find.text('20%'), findsOneWidget);
    expect(
      find.text('The smallest first payment, as a share of the total.'),
      findsOneWidget,
    );
    expect(find.text('90 days'), findsOneWidget);
    expect(find.text('Weekly, fortnightly, monthly'), findsOneWidget);
    expect(find.text('3 days before, on the day, 1 day after'), findsOneWidget);
    expect(find.text('0% of the amount paid'), findsOneWidget);
    expect(find.text('Allowed, at least 10% a payment'), findsOneWidget);
    expect(find.byKey(const Key('edit-layaway-policy')), findsOneWidget);
  });

  testWidgets('a failure explains that quotes still hold, and retries', (
    tester,
  ) async {
    final backend = _Billing()
      ..getError = ConnectException(Code.unavailable, 'billing down');
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    expect(
      find.text('The billing layaway policy could not be loaded.'),
      findsOneWidget,
    );
    expect(find.textContaining('Layaway quotes still apply'), findsOneWidget);

    backend.getError = null;
    await tester.tap(find.text('Retry'));
    await tester.pumpAndSettle();
    expect(find.text('Layaway off'), findsOneWidget);
  });

  testWidgets('a caller billing refuses is told, with no retry', (
    tester,
  ) async {
    final backend = _Billing()
      ..getError = ConnectException(Code.permissionDenied, 'no');
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    expect(
      find.text('You cannot see the billing layaway policy.'),
      findsOneWidget,
    );
    expect(find.text('Retry'), findsNothing);
  });

  testWidgets('only owners and admins can edit', (tester) async {
    await _pump(tester, _Billing(), permissions: const {'shop_view'});
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('edit-layaway-policy')), findsNothing);
    expect(
      find.text('Only the account owner or an admin can change these.'),
      findsOneWidget,
    );
  });

  testWidgets('every setting is checked against billing bounds', (
    tester,
  ) async {
    final backend = _Billing();
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    await _openEditor(tester);

    await _type(tester, 'minDeposit', '95');
    await _type(tester, 'maxTerm', '5');
    await _type(tester, 'maxInstalments', '30');
    await _type(tester, 'depositWindow', '200');
    await _type(tester, 'minPayment', '0');
    await _type(tester, 'grace', '45');
    await _type(tester, 'cancellationFee', '60');
    await _type(tester, 'reminders', '-20, 0');
    await tester.ensureVisible(find.byKey(const Key('save-layaway-policy')));
    await tester.tap(find.byKey(const Key('save-layaway-policy')));
    await tester.pumpAndSettle();

    expect(_error(tester, 'minDeposit'), 'Enter 0 to 90%');
    expect(_error(tester, 'maxTerm'), 'Enter 7 to 365 days');
    expect(_error(tester, 'maxInstalments'), 'Enter 2 to 24 payments');
    expect(_error(tester, 'depositWindow'), 'Enter 1 to 168 hours');
    expect(_error(tester, 'minPayment'), 'Enter 1 to 100%');
    expect(_error(tester, 'grace'), 'Enter 0 to 30 days');
    expect(_error(tester, 'cancellationFee'), 'Enter 0 to 50%');
    expect(_error(tester, 'reminders'), 'Each day must be from -14 to 14');
    expect(find.byKey(const Key('layaway-policy-invalid')), findsOneWidget);
    expect(backend.updates, isEmpty, reason: 'nothing invalid is sent');

    // Fixing a field clears its message as it is typed.
    await _type(tester, 'minDeposit', '25');
    expect(_error(tester, 'minDeposit'), isNull);
  });

  testWidgets('reminders and frequencies have their own limits', (
    tester,
  ) async {
    final backend = _Billing();
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    await _openEditor(tester);

    for (final f in [1, 2, 3]) {
      await tester.tap(find.byKey(Key('layaway-policy-frequency-$f')));
      await tester.pump();
    }
    await _type(tester, 'reminders', '-5, -3, -1, 0, 1, 2');
    await tester.ensureVisible(find.byKey(const Key('save-layaway-policy')));
    await tester.tap(find.byKey(const Key('save-layaway-policy')));
    await tester.pumpAndSettle();
    expect(find.text('Offer at least one frequency'), findsOneWidget);
    expect(_error(tester, 'reminders'), 'At most 5 reminders');

    await _type(tester, 'reminders', '0, 0');
    expect(_error(tester, 'reminders'), 'Each day only once');
    await _type(tester, 'reminders', '');
    expect(_error(tester, 'reminders'), 'Enter at least one day');
    await _type(tester, 'reminders', 'soon');
    expect(_error(tester, 'reminders'), isNotNull);
    expect(backend.updates, isEmpty);
  });

  testWidgets('turning layaway on saves every setting', (tester) async {
    final backend = _Billing();
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    await _openEditor(tester);

    await tester.tap(find.byKey(const Key('layaway-policy-enabled-switch')));
    await tester.pump();
    await _type(tester, 'minDeposit', '25');
    await _type(tester, 'cancellationFee', '10');
    await _type(tester, 'reminders', '1, -3, 0');
    await tester.ensureVisible(
      find.byKey(const Key('layaway-policy-customer-cancel')),
    );
    await tester.tap(find.byKey(const Key('layaway-policy-customer-cancel')));
    await tester.pump();
    await tester.ensureVisible(find.byKey(const Key('save-layaway-policy')));
    await tester.tap(find.byKey(const Key('save-layaway-policy')));
    await tester.pumpAndSettle();

    final sent = backend.updates.single.data;
    expect(sent.enabled, isTrue);
    expect(sent.minDepositPercent, 25);
    expect(sent.cancellationFeePercent, 10);
    expect(sent.reminderDays, [-3, 0, 1]);
    expect(sent.customerCancel, isFalse);
    // Every field is present, so billing changes exactly what is shown.
    expect(sent.hasMaxTermDays(), isTrue);
    expect(sent.hasGraceDays(), isTrue);
    expect(sent.hasDepositWindowHours(), isTrue);
    expect(sent.hasMinPaymentPercent(), isTrue);
    expect(sent.frequencies, hasLength(3));

    expect(find.text('Layaway policy saved'), findsOneWidget);
    expect(find.text('Layaway on'), findsOneWidget, reason: 'reloaded');
    expect(find.text('25%'), findsOneWidget);
    expect(find.text('No, only the shop'), findsOneWidget);
  });

  testWidgets('a refused save says who may change it', (tester) async {
    final backend = _Billing()
      ..updateError = ConnectException(Code.permissionDenied, 'no');
    await _pump(tester, backend);
    await tester.pumpAndSettle();
    await _openEditor(tester);
    await tester.ensureVisible(find.byKey(const Key('save-layaway-policy')));
    await tester.tap(find.byKey(const Key('save-layaway-policy')));
    await tester.pumpAndSettle();
    expect(
      find.text(
        'Only the account owner or an admin can change the layaway policy.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('fits a phone', (tester) async {
    await _pump(tester, _Billing(), size: const Size(390, 2400));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    await _openEditor(tester);
    expect(tester.takeException(), isNull);
  });

  group('draft', () {
    test('round-trips the policy', () {
      final draft = LayawayPolicyDraft.of(_defaults(enabled: true));
      expect(draft.validate(), isEmpty);
      final back = draft.toPolicy();
      expect(back.enabled, isTrue);
      expect(back.reminderDays, [-3, 0, 1]);
      expect(back.maxInstalments, 12);
    });

    test('a rigid plan sends no minimum payment', () {
      final draft = LayawayPolicyDraft.of(_defaults())
        ..flexible = false
        ..minPaymentPercent = '0';
      expect(draft.validate(), isEmpty);
      expect(draft.toPolicy().hasMinPaymentPercent(), isFalse);
    });
  });

  test('the shop summary names its layaway offer', () {
    expect(
      paymentPolicySummary(
        Shop(
          paymentPolicy: PaymentPolicy(
            layaway: LayawayOffer(enabled: true, instalmentOptions: [3, 4]),
          ),
        ),
      ),
      contains('Layaway any frequency, 3, 4 payments'),
    );
    expect(
      paymentPolicySummary(Shop(paymentPolicy: PaymentPolicy())),
      contains('Layaway off'),
    );
  });
}
