import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:material_ui/material_ui.dart';

import 'instalments.dart';

/// Layaway words and numbers, shared by every place a plan is shown so the
/// console says the same thing as the storefront and billing's documents:
/// "Layaway", "deposit", "instalment", money as `KES 6,000`, dates as
/// `18 Dec 2026`.

const _months = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

/// ISO 4217 minor-unit exponents that are not 2, for the currencies
/// billing issues plans in (as billing's `roundToCurrency` has them).
const _exponents = {
  'BIF': 0, 'CLP': 0, 'DJF': 0, 'GNF': 0, 'ISK': 0, 'JPY': 0, 'KMF': 0,
  'KRW': 0, 'PYG': 0, 'RWF': 0, 'UGX': 0, 'VND': 0, 'VUV': 0, 'XAF': 0,
  'XOF': 0, 'XPF': 0, //
  'BHD': 3, 'IQD': 3, 'JOD': 3, 'KWD': 3, 'LYD': 3, 'OMR': 3, 'TND': 3,
};

const _nanosPerUnit = 1000000000;

/// Digits after the decimal point in [currencyCode].
int currencyExponent(String currencyCode) =>
    _exponents[currencyCode.toUpperCase()] ?? 2;

/// One minor unit of [currencyCode] in nanos.
int minorUnitNanos(String currencyCode) {
  var n = _nanosPerUnit;
  for (var i = 0; i < currencyExponent(currencyCode); i++) {
    n ~/= 10;
  }
  return n;
}

/// A money value in nanos, exactly.
int moneyNanos(Money? money) {
  if (money == null) return 0;
  return money.units.toInt() * _nanosPerUnit + money.nanos;
}

/// `KES 6,000`, with the fraction only when there is one, in the
/// currency's own minor units: `KES 2,666.67`, `BHD 26.667`, `UGX 26,667`.
String layawayMoney(Money? money) {
  if (money == null) return '';
  return humanNanos(moneyNanos(money), money.currencyCode);
}

/// Nanos of [currencyCode] as `KES 6,000`, rounded half up to its minor
/// unit.
String humanNanos(int nanos, String currencyCode) {
  final sign = nanos < 0 ? '-' : '';
  final unit = minorUnitNanos(currencyCode);
  final minor = (nanos.abs() + unit ~/ 2) ~/ unit;
  final exp = currencyExponent(currencyCode);
  var scale = 1;
  for (var i = 0; i < exp; i++) {
    scale *= 10;
  }
  final whole = (minor ~/ scale).toString();
  final grouped = StringBuffer();
  for (var i = 0; i < whole.length; i++) {
    if (i > 0 && (whole.length - i) % 3 == 0) grouped.write(',');
    grouped.write(whole[i]);
  }
  final frac = minor % scale;
  final amount =
      '$sign$grouped${frac == 0 ? '' : '.${frac.toString().padLeft(exp, '0')}'}';
  return currencyCode.isEmpty ? amount : '$currencyCode $amount';
}

/// `18 Dec 2026` (UTC, as billing sets due dates), or '' when unset.
String layawayDate(Timestamp? ts) {
  if (ts == null || (ts.seconds.toInt() == 0 && ts.nanos == 0)) return '';
  final d = ts.toDateTime().toUtc();
  return '${d.day} ${_months[d.month - 1]} ${d.year}';
}

/// How a status is shown.
enum LayawayTone { good, warn, bad, muted }

/// The colour a [tone] is shown in.
Color layawayToneColor(LayawayTone tone, ColorScheme scheme) => switch (tone) {
  LayawayTone.good => const Color(0xFF067647),
  LayawayTone.warn => const Color(0xFFB54708),
  LayawayTone.bad => scheme.error,
  LayawayTone.muted => scheme.onSurfaceVariant,
};

/// Whether a plan in [status] still takes payments.
bool layawayRunning(LayawayStatus status) =>
    status == LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT ||
    status == LayawayStatus.LAYAWAY_STATUS_ACTIVE ||
    status == LayawayStatus.LAYAWAY_STATUS_OVERDUE;

/// The plan status in words, and its tone.
(String, LayawayTone) layawayStatusWords(
  LayawayStatus status,
) => switch (status) {
  LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT => (
    'Awaiting deposit',
    LayawayTone.warn,
  ),
  LayawayStatus.LAYAWAY_STATUS_ACTIVE => ('Active', LayawayTone.good),
  LayawayStatus.LAYAWAY_STATUS_OVERDUE => ('Overdue', LayawayTone.bad),
  LayawayStatus.LAYAWAY_STATUS_COMPLETED => ('Paid in full', LayawayTone.good),
  LayawayStatus.LAYAWAY_STATUS_LAPSED => ('Lapsed', LayawayTone.muted),
  LayawayStatus.LAYAWAY_STATUS_CANCELLED => ('Cancelled', LayawayTone.muted),
  LayawayStatus.LAYAWAY_STATUS_FORFEITED => ('Forfeited', LayawayTone.bad),
  _ => ('Layaway', LayawayTone.muted),
};

/// A schedule entry's status in words, and its tone.
(String, LayawayTone) layawayEntryWords(
  LayawayEntryStatus status,
) => switch (status) {
  LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PAID => ('Paid', LayawayTone.good),
  LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PART_PAID => (
    'Part paid',
    LayawayTone.warn,
  ),
  LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_DUE => ('Due', LayawayTone.bad),
  LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_MISSED => ('Missed', LayawayTone.bad),
  _ => ('Upcoming', LayawayTone.muted),
};

/// The order list chip: "Layaway · 50% paid", or the plan's state once it
/// needs attention or has ended.
String layawayChipLabel(OrderLayaway plan) => switch (plan.status) {
  LayawayStatus.LAYAWAY_STATUS_OVERDUE => 'Layaway · overdue',
  LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT => 'Layaway · awaiting deposit',
  LayawayStatus.LAYAWAY_STATUS_COMPLETED => 'Layaway · paid in full',
  LayawayStatus.LAYAWAY_STATUS_CANCELLED => 'Layaway · cancelled',
  LayawayStatus.LAYAWAY_STATUS_FORFEITED => 'Layaway · forfeited',
  LayawayStatus.LAYAWAY_STATUS_LAPSED => 'Layaway · lapsed',
  _ => 'Layaway · ${plan.paidPercent}% paid',
};

/// The next payment and its date, or how to keep an overdue plan; '' once
/// the plan has ended or has nothing scheduled.
String layawayNextLine(OrderLayaway plan, {bool buyer = false}) {
  if (plan.status == LayawayStatus.LAYAWAY_STATUS_OVERDUE) {
    final graceEnd = layawayDate(plan.graceEndsAt);
    final whose = buyer ? 'your' : 'the';
    final missed = plan.schedule.where(
      (e) =>
          e.status == LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_DUE ||
          e.status == LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_MISSED,
    );
    final since = missed.isEmpty ? '' : layawayDate(missed.first.dueAt);
    final head = since.isEmpty ? 'Overdue' : 'Overdue since $since';
    return graceEnd.isEmpty
        ? '$head, pay now to keep $whose plan'
        : '$head, pay by $graceEnd to keep $whose plan';
  }
  if (!layawayRunning(plan.status) || !plan.hasNextDueAt()) return '';
  return 'Next payment ${layawayMoney(plan.nextMinimum)} '
      'due ${layawayDate(plan.nextDueAt)}';
}

/// The date the goods are reserved until: the plan's last due date.
String layawayReservedUntil(OrderLayaway plan) => plan.schedule.isNotEmpty
    ? layawayDate(plan.schedule.last.dueAt)
    : layawayDate(plan.reservedUntil);

/// How an ended plan ended and what happens to the money; empty while it
/// runs.
List<String> layawayOutcome(OrderLayaway plan) {
  switch (plan.status) {
    case LayawayStatus.LAYAWAY_STATUS_COMPLETED:
      return const ['Paid in full. The items can be released.'];
    case LayawayStatus.LAYAWAY_STATUS_LAPSED:
      return const [
        'The deposit was not paid in time, so the plan ended. Nothing was '
            'charged.',
      ];
    case LayawayStatus.LAYAWAY_STATUS_CANCELLED:
    case LayawayStatus.LAYAWAY_STATUS_FORFEITED:
      break;
    default:
      return const [];
  }
  final lines = <String>[
    plan.status == LayawayStatus.LAYAWAY_STATUS_FORFEITED
        ? 'The plan ended because an instalment was not paid in time.'
        : 'The plan was cancelled.',
  ];
  final fee = moneyNanos(plan.hasFee() ? plan.fee : null);
  if (fee > 0) lines.add('Fee kept: ${layawayMoney(plan.fee)}');
  final due = moneyNanos(plan.hasRefundDue() ? plan.refundDue : null);
  final refunded = moneyNanos(plan.hasRefunded() ? plan.refunded : null);
  if (due > 0 && refunded >= due) {
    lines.add('Refunded: ${layawayMoney(plan.refunded)}');
  } else if (due > 0) {
    lines.add('Refund due: ${layawayMoney(plan.refundDue)}');
    if (refunded > 0) {
      lines.add('Refunded so far: ${layawayMoney(plan.refunded)}');
    }
  }
  return lines;
}

/// What cancelling the plan now does with the money, for staff.
String layawayCancelNote(OrderLayaway plan) {
  final currency = plan.paid.currencyCode.isNotEmpty
      ? plan.paid.currencyCode
      : plan.total.currencyCode;
  final paid = moneyNanos(plan.hasPaid() ? plan.paid : null);
  final balance = moneyNanos(plan.hasBalance() ? plan.balance : null);
  String human(int nanos) => humanNanos(nanos, currency);
  final unpaid = balance > 0
      ? ' The unpaid ${human(balance)} is written off.'
      : '';
  if (paid <= 0) {
    return 'Nothing has been paid, so nothing is refunded.$unpaid '
        'The reserved items go back into stock.';
  }
  // The fee is a share of what was paid, rounded down to the currency's
  // minor unit, as billing does.
  final unit = minorUnitNanos(currency);
  final fee = (paid * plan.cancellationFeePercent ~/ 100) ~/ unit * unit;
  final back = paid - fee;
  final money = fee > 0
      ? 'The buyer has paid ${human(paid)}. The '
            '${plan.cancellationFeePercent}% cancellation fee '
            '(${human(fee)}) is kept and '
            '${human(back)} is refunded to them automatically.'
      : 'The buyer has paid ${human(paid)}; all of it is '
            'refunded to them automatically.';
  return '$money$unpaid The reserved items go back into stock.';
}

/// The items of an order in one line: "Sofa, 2 × Cushion".
String layawayItems(Order order) => order.lines
    .map(
      (l) =>
          l.quantity > 1 ? '${l.quantity} × ${l.nameSnapshot}' : l.nameSnapshot,
    )
    .where((s) => s.trim().isNotEmpty)
    .join(', ');
