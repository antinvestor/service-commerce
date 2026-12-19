import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:material_ui/material_ui.dart';

import '../utils/layaway.dart';

/// An order's layaway plan: the same six facts every place a plan is shown
/// carries, in the same words.
///
/// 1. "Layaway" and the items;
/// 2. a progress bar of the share paid;
/// 3. paid X of Y, and the balance;
/// 4. the next payment and its date, or
///    `Overdue — pay by <grace end> to keep the plan`;
/// 5. the schedule, each payment with its date, amount and status;
/// 6. `Reserved until <date>` while the plan runs.
///
/// An ended plan says how it ended: the fee kept, the refund due or what
/// has been refunded. [actions] (staff buttons) follow the facts.
class LayawayPlanCard extends StatelessWidget {
  const LayawayPlanCard({super.key, required this.order, this.actions});

  final Order order;

  /// Shown under the plan, e.g. record payment and cancel plan.
  final Widget? actions;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final plan = order.layaway;
    final (status, tone) = layawayStatusWords(plan.status);
    final toneColor = layawayToneColor(tone, scheme);
    final running = layawayRunning(plan.status);
    final overdue = plan.status == LayawayStatus.LAYAWAY_STATUS_OVERDUE;
    final items = layawayItems(order);
    final next = layawayNextLine(plan);
    final reserved = layawayReservedUntil(plan);
    final outcome = layawayOutcome(plan);
    final total = plan.hasTotal() ? plan.total : order.total;
    final fraction = (plan.paidPercent.clamp(0, 100)) / 100;
    final muted = theme.textTheme.bodySmall?.copyWith(
      color: scheme.onSurfaceVariant,
    );

    return Container(
      key: const ValueKey('layaway-plan-card'),
      width: double.infinity,
      padding: const EdgeInsets.all(16),
      margin: const EdgeInsets.only(bottom: 16),
      decoration: BoxDecoration(
        color: scheme.surfaceContainerLow,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(
          color: overdue ? scheme.error : scheme.outlineVariant,
          width: overdue ? 1.5 : 1,
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // 1. "Layaway" and the items.
          Row(
            children: [
              Icon(Icons.event_repeat, size: 20, color: scheme.primary),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  'Layaway',
                  style: theme.textTheme.titleMedium?.copyWith(
                    fontWeight: FontWeight.w700,
                  ),
                ),
              ),
              Container(
                key: const ValueKey('layaway-status'),
                padding: const EdgeInsets.symmetric(
                  horizontal: 10,
                  vertical: 3,
                ),
                decoration: BoxDecoration(
                  color: toneColor.withAlpha(30),
                  borderRadius: BorderRadius.circular(999),
                ),
                child: Text(
                  status,
                  style: theme.textTheme.labelMedium?.copyWith(
                    color: toneColor,
                    fontWeight: FontWeight.w700,
                  ),
                ),
              ),
            ],
          ),
          if (items.isNotEmpty) ...[
            const SizedBox(height: 4),
            Text(items, style: theme.textTheme.bodyMedium),
          ],
          const SizedBox(height: 12),
          // 2. Progress.
          Semantics(
            label: '${plan.paidPercent}% of the plan paid',
            child: ClipRRect(
              borderRadius: BorderRadius.circular(999),
              child: LinearProgressIndicator(
                key: const ValueKey('layaway-progress'),
                value: fraction,
                minHeight: 10,
                color: overdue ? scheme.error : const Color(0xFF067647),
                backgroundColor: scheme.surfaceContainerHighest,
              ),
            ),
          ),
          const SizedBox(height: 10),
          // 3. Paid X of Y, and the balance.
          Text.rich(
            key: const ValueKey('layaway-paid'),
            TextSpan(
              children: [
                TextSpan(
                  text:
                      '${layawayMoney(plan.paid)} of ${layawayMoney(total)} '
                      'paid',
                  style: const TextStyle(fontWeight: FontWeight.w700),
                ),
                TextSpan(text: '  (${plan.paidPercent}%)', style: muted),
              ],
            ),
            style: theme.textTheme.bodyLarge,
          ),
          Text(
            'Balance ${layawayMoney(plan.balance)}',
            key: const ValueKey('layaway-balance'),
            style: theme.textTheme.bodyMedium?.copyWith(
              color: scheme.onSurfaceVariant,
            ),
          ),
          // 4. Next payment, or how to keep an overdue plan.
          if (next.isNotEmpty) ...[
            const SizedBox(height: 8),
            Row(
              children: [
                Icon(
                  overdue ? Icons.warning_amber_rounded : Icons.schedule,
                  size: 18,
                  color: overdue ? scheme.error : scheme.onSurface,
                ),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    next,
                    key: const ValueKey('layaway-next'),
                    style: theme.textTheme.bodyMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                      color: overdue ? scheme.error : null,
                    ),
                  ),
                ),
              ],
            ),
          ],
          for (final line in outcome)
            Padding(
              padding: const EdgeInsets.only(top: 6),
              child: Text(
                line,
                key: ValueKey('layaway-outcome-$line'),
                style: theme.textTheme.bodyMedium?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
          // 5. The schedule.
          if (plan.schedule.isNotEmpty) ...[
            const SizedBox(height: 12),
            Text(
              plan.flexible
                  ? 'Schedule (paid-to-date targets)'
                  : 'Schedule · ${plan.instalments} payments, '
                        '${_frequencyWord(plan.frequency)}',
              style: theme.textTheme.labelLarge?.copyWith(
                fontWeight: FontWeight.w600,
              ),
            ),
            const SizedBox(height: 4),
            for (final entry in plan.schedule)
              _EntryRow(entry: entry, flexible: plan.flexible),
          ],
          // 6. Reserved until.
          if (running && reserved.isNotEmpty) ...[
            const SizedBox(height: 10),
            Row(
              children: [
                Icon(
                  Icons.inventory_2_outlined,
                  size: 18,
                  color: scheme.primary,
                ),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    'Reserved until $reserved',
                    key: const ValueKey('layaway-reserved'),
                    style: theme.textTheme.bodyMedium?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
              ],
            ),
          ],
          if (running &&
              (plan.cancellationFeePercent > 0 || plan.graceDays > 0)) ...[
            const SizedBox(height: 6),
            Text(_terms(plan), style: muted),
          ],
          if (actions != null) ...[const SizedBox(height: 12), actions!],
        ],
      ),
    );
  }

  static String _terms(OrderLayaway plan) {
    final parts = <String>[
      if (plan.graceDays > 0) '${plan.graceDays} days of grace after a miss',
      if (plan.cancellationFeePercent > 0)
        '${plan.cancellationFeePercent}% of what was paid kept on cancel',
      plan.customerCanCancel
          ? 'the buyer may cancel'
          : 'only the shop may cancel',
    ];
    final text = parts.join(' · ');
    return text[0].toUpperCase() + text.substring(1);
  }

  static String _frequencyWord(LayawayFrequency f) => switch (f) {
    LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY => 'weekly',
    LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY => 'fortnightly',
    LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY => 'monthly',
    _ => 'scheduled',
  };
}

class _EntryRow extends StatelessWidget {
  const _EntryRow({required this.entry, required this.flexible});

  final OrderLayawayEntry entry;
  final bool flexible;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final (words, tone) = layawayEntryWords(entry.status);
    final color = layawayToneColor(tone, scheme);
    final label = entry.number == 1 ? 'Deposit' : 'Instalment ${entry.number}';
    final amount = flexible && entry.hasCumulative()
        ? '${layawayMoney(entry.cumulative)} by then'
        : layawayMoney(entry.amount);
    return Container(
      key: ValueKey('layaway-entry-${entry.number}'),
      padding: const EdgeInsets.symmetric(vertical: 8),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: scheme.outlineVariant)),
      ),
      child: Row(
        children: [
          Expanded(
            child: Text(
              '$label · ${layawayDate(entry.dueAt)}',
              style: theme.textTheme.bodyMedium?.copyWith(
                color: scheme.onSurfaceVariant,
              ),
            ),
          ),
          Text(
            amount,
            style: theme.textTheme.bodyMedium?.copyWith(
              fontFeatures: const [FontFeature.tabularFigures()],
            ),
          ),
          const SizedBox(width: 12),
          SizedBox(
            width: 92,
            child: Align(
              alignment: Alignment.centerRight,
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Flexible(
                    child: Text(
                      words,
                      textAlign: TextAlign.end,
                      style: theme.textTheme.labelMedium?.copyWith(
                        color: color,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ),
                  if (entry.status ==
                      LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PAID) ...[
                    const SizedBox(width: 2),
                    Icon(Icons.check, size: 14, color: color),
                  ],
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }
}
