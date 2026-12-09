import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_orders/src/utils/instalments.dart' show Money;
import 'package:antinvestor_ui_orders/src/utils/layaway.dart';
import 'package:fixnum/fixnum.dart';
import 'package:flutter_test/flutter_test.dart';

import 'fixtures.dart';

void main() {
  group('money and dates', () {
    test('amounts read as the spec writes them', () {
      expect(humanNanos(12000 * 1000000000, 'KES'), 'KES 12,000');
      expect(humanNanos(2666670000000, 'KES'), 'KES 2,666.67');
      expect(humanNanos(50000000, 'KES'), 'KES 0.05');
      expect(humanNanos(1000000 * 1000000000, ''), '1,000,000');
      expect(humanNanos(-600 * 1000000000, 'KES'), 'KES -600');
      expect(layawayMoney(kes(6000)), 'KES 6,000');
      expect(layawayMoney(null), '');
    });

    test('each currency keeps its own minor units', () {
      Money m(String c, int units, int nanos) =>
          Money(currencyCode: c, units: Int64(units), nanos: nanos);
      expect(layawayMoney(m('BHD', 26, 667000000)), 'BHD 26.667');
      expect(layawayMoney(m('UGX', 26667, 0)), 'UGX 26,667');
      expect(layawayMoney(m('KES', 2666, 670000000)), 'KES 2,666.67');
      expect(currencyExponent('ugx'), 0);
    });

    test('dates are day month year, and unset is empty', () {
      expect(layawayDate(utc(2026, 12, 18)), '18 Dec 2026');
      expect(layawayDate(Timestamp()), '');
      expect(layawayDate(null), '');
    });
  });

  group('chip', () {
    test('a running plan shows its paid share', () {
      expect(layawayChipLabel(workedOrder().layaway), 'Layaway · 50% paid');
    });

    test('each other state is named', () {
      final cases = {
        LayawayStatus.LAYAWAY_STATUS_OVERDUE: 'Layaway · overdue',
        LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT:
            'Layaway · awaiting deposit',
        LayawayStatus.LAYAWAY_STATUS_COMPLETED: 'Layaway · paid in full',
        LayawayStatus.LAYAWAY_STATUS_CANCELLED: 'Layaway · cancelled',
        LayawayStatus.LAYAWAY_STATUS_FORFEITED: 'Layaway · forfeited',
        LayawayStatus.LAYAWAY_STATUS_LAPSED: 'Layaway · lapsed',
      };
      cases.forEach((status, label) {
        expect(
          layawayChipLabel(workedOrder(status: status).layaway),
          label,
          reason: '$status',
        );
      });
    });
  });

  group('next payment', () {
    test('names the amount and date', () {
      expect(
        layawayNextLine(workedOrder().layaway),
        'Next payment KES 3,000 due 18 Dec 2026',
      );
    });

    test('an overdue plan says how to keep it', () {
      expect(
        layawayNextLine(overdueOrder().layaway),
        'Overdue since 18 Dec 2026, pay by 25 Dec 2026 to keep the plan',
      );
      expect(
        layawayNextLine(overdueOrder().layaway, buyer: true),
        'Overdue since 18 Dec 2026, pay by 25 Dec 2026 to keep your plan',
      );
      final noGrace = overdueOrder().layaway..clearGraceEndsAt();
      expect(
        layawayNextLine(noGrace),
        'Overdue since 18 Dec 2026, pay now to keep the plan',
      );
    });

    test('an ended plan has none', () {
      expect(layawayNextLine(cancelledOrder().layaway), '');
    });
  });

  group('outcome', () {
    test('running plans have none', () {
      expect(layawayOutcome(workedOrder().layaway), isEmpty);
    });

    test('a cancelled plan shows the fee kept and the refund due', () {
      expect(layawayOutcome(cancelledOrder().layaway), [
        'The plan was cancelled.',
        'Fee kept: KES 600',
        'Refund due: KES 5,400',
      ]);
    });

    test('then what was refunded', () {
      expect(layawayOutcome(cancelledOrder(refunded: true).layaway), [
        'The plan was cancelled.',
        'Fee kept: KES 600',
        'Refunded: KES 5,400',
      ]);
      final part = cancelledOrder().layaway..refunded = kes(2000);
      expect(layawayOutcome(part).last, 'Refunded so far: KES 2,000');
    });

    test('forfeit, completion and lapse each say what happened', () {
      expect(
        layawayOutcome(
          workedOrder(status: LayawayStatus.LAYAWAY_STATUS_FORFEITED).layaway,
        ).first,
        contains('not paid in time'),
      );
      expect(
        layawayOutcome(
          workedOrder(status: LayawayStatus.LAYAWAY_STATUS_COMPLETED).layaway,
        ),
        ['Paid in full. The items can be released.'],
      );
      expect(
        layawayOutcome(
          workedOrder(status: LayawayStatus.LAYAWAY_STATUS_LAPSED).layaway,
        ).single,
        contains('Nothing was charged'),
      );
    });
  });

  group('cancel note', () {
    test('everything paid goes back without a fee', () {
      expect(
        layawayCancelNote(workedOrder().layaway),
        'The buyer has paid KES 6,000; all of it is refunded to them '
        'automatically. The unpaid KES 6,000 is written off. The reserved '
        'items go back into stock.',
      );
    });

    test('a fee is kept from what was paid, rounded down', () {
      final plan = workedOrder().layaway
        ..cancellationFeePercent = 15
        ..paid = kes(3333);
      expect(
        layawayCancelNote(plan),
        startsWith(
          'The buyer has paid KES 3,333. The 15% cancellation fee '
          '(KES 499.95) is kept and KES 2,833.05 is refunded',
        ),
      );
    });

    test('nothing paid refunds nothing', () {
      final plan = workedOrder().layaway
        ..paid = kes(0)
        ..balance = kes(12000);
      expect(
        layawayCancelNote(plan),
        startsWith('Nothing has been paid, so nothing is refunded.'),
      );
    });
  });

  test('the fee is rounded down to the currency minor unit', () {
    final plan = workedOrder().layaway
      ..cancellationFeePercent = 5
      ..paid = Money(currencyCode: 'UGX', units: Int64(3333))
      ..balance = Money(currencyCode: 'UGX', units: Int64(0));
    expect(
      layawayCancelNote(plan),
      startsWith(
        'The buyer has paid UGX 3,333. The 5% cancellation fee (UGX 166) is '
        'kept and UGX 3,167 is refunded',
      ),
    );
  });

  test('goods are reserved until the last due date', () {
    expect(layawayReservedUntil(workedOrder().layaway), '25 Dec 2026');
    final none = workedOrder().layaway..schedule.clear();
    expect(layawayReservedUntil(none), '1 Jan 2027');
  });

  test('items read as one line', () {
    expect(layawayItems(workedOrder()), 'Three-seat sofa, 2 × Cushion');
  });
}
