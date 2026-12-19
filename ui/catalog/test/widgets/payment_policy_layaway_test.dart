import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_catalog/antinvestor_ui_catalog.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

Future<List<PaymentPolicy?>> _pump(
  WidgetTester tester, {
  PaymentPolicy? initial,
  bool allowInherit = false,
  Size size = const Size(800, 2400),
}) async {
  final emitted = <PaymentPolicy?>[];
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: SingleChildScrollView(
          child: PaymentPolicyEditor(
            initial: initial,
            allowInherit: allowInherit,
            onChanged: emitted.add,
          ),
        ),
      ),
    ),
  );
  return emitted;
}

const _weekly = LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY;
const _fortnightly = LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY;
const _monthly = LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY;

Finder _chip(LayawayFrequency f) =>
    find.byKey(ValueKey('layaway-frequency-${f.value}'));

Future<void> _addCount(WidgetTester tester, String n) async {
  await tester.enterText(
    find.byKey(const ValueKey('layaway-instalments-input')),
    n,
  );
  await tester.testTextInput.receiveAction(TextInputAction.done);
  await tester.pumpAndSettle();
}

void main() {
  group('shop', () {
    testWidgets('layaway is off until turned on, then fully offered', (
      tester,
    ) async {
      final emitted = await _pump(tester);
      expect(find.text('Offer layaway'), findsOneWidget);
      expect(find.text('How often buyers pay'), findsNothing);

      await tester.tap(find.text('Offer layaway'));
      await tester.pumpAndSettle();
      final offer = emitted.last!.layaway;
      expect(offer.enabled, isTrue);
      expect(offer.frequencies, isEmpty, reason: 'every frequency');
      expect(offer.instalmentOptions, isEmpty, reason: 'any length');
      expect(
        emitted.last!.allowInstalments,
        isFalse,
        reason: 'layaway does not need instalment orders',
      );
      for (final f in [_weekly, _fortnightly, _monthly]) {
        expect(tester.widget<FilterChip>(_chip(f)).selected, isTrue);
      }

      await tester.tap(find.text('Offer layaway'));
      await tester.pumpAndSettle();
      expect(emitted.last!.hasLayaway(), isFalse, reason: 'a shop drops it');
    });

    testWidgets('frequencies, lengths and flexible plans are reported', (
      tester,
    ) async {
      final emitted = await _pump(
        tester,
        initial: PaymentPolicy(layaway: LayawayOffer(enabled: true)),
      );
      await tester.tap(_chip(_fortnightly));
      await tester.pumpAndSettle();
      await _addCount(tester, '6');
      await _addCount(tester, '4');
      await tester.tap(find.text('Allow flexible plans'));
      await tester.pumpAndSettle();

      final offer = emitted.last!.layaway;
      expect(offer.frequencies, [_weekly, _monthly]);
      expect(offer.instalmentOptions, [4, 6]);
      expect(offer.allowFlexible, isTrue);
      expect(validatePaymentPolicy(emitted.last), isNull);
      expect(find.text('4 payments'), findsOneWidget);

      await tester.tap(find.byTooltip('Remove 4'));
      await tester.pumpAndSettle();
      expect(emitted.last!.layaway.instalmentOptions, [6]);
    });

    testWidgets('the last frequency cannot be removed', (tester) async {
      final emitted = await _pump(
        tester,
        initial: PaymentPolicy(
          layaway: LayawayOffer(enabled: true, frequencies: [_monthly]),
        ),
      );
      expect(tester.widget<FilterChip>(_chip(_weekly)).selected, isFalse);
      await tester.tap(_chip(_monthly));
      await tester.pumpAndSettle();
      expect(tester.widget<FilterChip>(_chip(_monthly)).selected, isTrue);
      expect(emitted, isEmpty, reason: 'nothing changed');
    });

    testWidgets('lengths outside 2 to 24, or a ninth, are refused', (
      tester,
    ) async {
      final emitted = await _pump(
        tester,
        initial: PaymentPolicy(layaway: LayawayOffer(enabled: true)),
      );
      await _addCount(tester, '1');
      expect(find.text('Enter 2 to 24'), findsOneWidget);
      await _addCount(tester, '25');
      expect(find.text('Enter 2 to 24'), findsOneWidget);
      expect(emitted, isEmpty);

      for (final n in ['2', '3', '4', '5', '6', '8', '10', '12']) {
        await _addCount(tester, n);
      }
      expect(emitted.last!.layaway.instalmentOptions, hasLength(8));
      await _addCount(tester, '18');
      expect(find.text('At most 8 options'), findsOneWidget);
      expect(emitted.last!.layaway.instalmentOptions, isNot(contains(18)));
    });

    testWidgets('layaway stays when instalments are switched off', (
      tester,
    ) async {
      final emitted = await _pump(
        tester,
        initial: PaymentPolicy(
          allowInstalments: true,
          layaway: LayawayOffer(enabled: true),
        ),
      );
      await tester.tap(find.text('Allow instalments'));
      await tester.pumpAndSettle();
      expect(emitted.last!.allowInstalments, isFalse);
      expect(emitted.last!.layaway.enabled, isTrue);
    });

    testWidgets('fits a phone', (tester) async {
      await _pump(
        tester,
        initial: PaymentPolicy(
          layaway: LayawayOffer(enabled: true, instalmentOptions: [3, 4, 6]),
        ),
        size: const Size(390, 2400),
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('product', () {
    testWidgets('inherit, on and off', (tester) async {
      final emitted = await _pump(
        tester,
        initial: PaymentPolicy(),
        allowInherit: true,
      );
      expect(
        find.text("This product follows the shop's layaway offer."),
        findsOneWidget,
      );

      await tester.tap(find.text('Off'));
      await tester.pumpAndSettle();
      expect(emitted.last!.hasLayaway(), isTrue);
      expect(emitted.last!.layaway.enabled, isFalse, reason: 'its own off');
      expect(
        find.text('This product is never sold on layaway.'),
        findsOneWidget,
      );

      await tester.tap(find.text('On'));
      await tester.pumpAndSettle();
      expect(emitted.last!.layaway.enabled, isTrue);
      expect(find.text('How often buyers pay'), findsOneWidget);

      await tester.tap(find.text('Inherit shop'));
      await tester.pumpAndSettle();
      expect(emitted.last!.hasLayaway(), isFalse, reason: 'absent inherits');
    });

    testWidgets('an override reads back in its state', (tester) async {
      await _pump(
        tester,
        initial: PaymentPolicy(layaway: LayawayOffer(enabled: false)),
        allowInherit: true,
      );
      final mode = tester.widget<SegmentedButton<LayawayOverride>>(
        find.byKey(const ValueKey('payment-policy-layaway-mode')),
      );
      expect(mode.selected, {LayawayOverride.off});
    });

    testWidgets('a product following the shop says layaway follows too', (
      tester,
    ) async {
      await _pump(tester, allowInherit: true);
      expect(
        find.textContaining('Layaway also follows the shop'),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('payment-policy-layaway-mode')),
        findsNothing,
      );
    });
  });

  group('validation and summary', () {
    test('offers outside the service limits are refused', () {
      expect(validateLayawayOffer(LayawayOffer(enabled: true)), isNull);
      expect(
        validateLayawayOffer(LayawayOffer(frequencies: [_weekly, _weekly])),
        contains('each once'),
      );
      expect(
        validateLayawayOffer(
          LayawayOffer(
            frequencies: [LayawayFrequency.LAYAWAY_FREQUENCY_UNSPECIFIED],
          ),
        ),
        isNotNull,
      );
      expect(
        validateLayawayOffer(LayawayOffer(instalmentOptions: [1])),
        contains('between 2 and 24'),
      );
      expect(
        validateLayawayOffer(
          LayawayOffer(instalmentOptions: [2, 3, 4, 5, 6, 7, 8, 9, 10]),
        ),
        contains('at most 8'),
      );
      expect(
        validatePaymentPolicy(
          PaymentPolicy(layaway: LayawayOffer(instalmentOptions: [30])),
        ),
        isNotNull,
        reason: 'checked even without instalments',
      );
    });

    test('the summary names the layaway offer', () {
      expect(
        describePaymentPolicy(
          PaymentPolicy(
            layaway: LayawayOffer(
              enabled: true,
              frequencies: [_weekly, _monthly],
              instalmentOptions: [3, 4],
              allowFlexible: true,
            ),
          ),
        ),
        'Pay in full · Layaway weekly or monthly, 3, 4 payments, flexible plans',
      );
      expect(
        describePaymentPolicy(
          PaymentPolicy(layaway: LayawayOffer(enabled: false)),
        ),
        'Pay in full',
      );
    });
  });
}
