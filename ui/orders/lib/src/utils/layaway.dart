import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:flutter/material.dart';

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

/// `KES 6,000`, with cents only when there are any (`KES 2,666.67`).
String layawayMoney(Money? money) {
  if (money == null) return '';
  return humanMinor(moneyToMinor(money), money.currencyCode);
}

/// Minor units as `KES 6,000` or `KES 2,666.67`.
String humanMinor(int minor, String currencyCode) {
  final sign = minor < 0 ? '-' : '';
  final abs = minor.abs();
  final whole = (abs ~/ 100).toString();
  final grouped = StringBuffer();
  for (var i = 0; i < whole.length; i++) {
    if (i > 0 && (whole.length - i) % 3 == 0) grouped.write(',');
    grouped.write(whole[i]);
  }
  final cents = abs % 100;
  final amount =
      '$sign$grouped${cents == 0 ? '' : '.${cents.toString().padLeft(2, '0')}'}';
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
  LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PAID => ('Paid ✓', LayawayTone.good),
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
    return graceEnd.isEmpty
        ? 'Overdue — pay now to keep $whose plan'
        : 'Overdue — pay by $graceEnd to keep $whose plan';
  }
  if (!layawayRunning(plan.status) || !plan.hasNextDueAt()) return '';
  return 'Next payment ${layawayMoney(plan.nextMinimum)} '
      'due ${layawayDate(plan.nextDueAt)}';
}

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
  final fee = plan.hasFee() ? moneyToMinor(plan.fee) : 0;
  if (fee > 0) lines.add('Fee kept: ${layawayMoney(plan.fee)}');
  final due = plan.hasRefundDue() ? moneyToMinor(plan.refundDue) : 0;
  final refunded = plan.hasRefunded() ? moneyToMinor(plan.refunded) : 0;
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
  final paid = plan.hasPaid() ? moneyToMinor(plan.paid) : 0;
  final balance = plan.hasBalance() ? moneyToMinor(plan.balance) : 0;
  final unpaid = balance > 0
      ? ' The unpaid ${humanMinor(balance, currency)} is written off.'
      : '';
  if (paid <= 0) {
    return 'Nothing has been paid, so nothing is refunded.$unpaid '
        'The reserved items go back into stock.';
  }
  // The fee is a share of what was paid, rounded down, as billing does.
  final fee = paid * plan.cancellationFeePercent ~/ 100;
  final back = paid - fee;
  final money = fee > 0
      ? 'The buyer has paid ${humanMinor(paid, currency)}. The '
            '${plan.cancellationFeePercent}% cancellation fee '
            '(${humanMinor(fee, currency)}) is kept and '
            '${humanMinor(back, currency)} is refunded to them automatically.'
      : 'The buyer has paid ${humanMinor(paid, currency)}; all of it is '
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
