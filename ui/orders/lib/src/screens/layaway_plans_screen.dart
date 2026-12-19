import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_core/widgets/error_helpers.dart';
import 'package:antinvestor_ui_profile/antinvestor_ui_profile.dart'
    show ProfileBadgeById;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../providers/layaway_providers.dart';
import '../utils/instalments.dart';
import '../utils/layaway.dart';
import '../widgets/layaway_chip.dart';

/// Staff view of a shop's layaway plans: an orders filter, by tab, with
/// the totals over every plan the tab matches.
class LayawayPlansScreen extends ConsumerWidget {
  const LayawayPlansScreen({super.key, required this.shopId});

  final String shopId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final provider = layawayPlansControllerProvider(shopId);
    final async = ref.watch(provider);
    final controller = ref.read(provider.notifier);
    final tab = async.value?.tab ?? LayawayTab.active;

    return Scaffold(
      body: RefreshIndicator(
        onRefresh: () => controller.select(tab),
        child: ListView(
          padding: const EdgeInsets.all(24),
          children: [
            Row(
              children: [
                IconButton(
                  tooltip: 'All orders',
                  icon: const Icon(Icons.arrow_back),
                  onPressed: () => context.go('/orders'),
                ),
                const SizedBox(width: 4),
                Icon(
                  Icons.event_repeat,
                  size: 28,
                  color: theme.colorScheme.primary,
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        'Layaway plans',
                        style: theme.textTheme.headlineSmall?.copyWith(
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                      Text(
                        'Orders reserved with a deposit and paid in '
                        'instalments. The items are released once a plan is '
                        'paid in full.',
                        style: theme.textTheme.bodySmall?.copyWith(
                          color: theme.colorScheme.onSurfaceVariant,
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
            const SizedBox(height: 16),
            _Totals(totals: async.value?.totals),
            const SizedBox(height: 16),
            SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  for (final t in LayawayTab.values)
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: ChoiceChip(
                        key: ValueKey('layaway-tab-${t.name}'),
                        label: Text(t.label),
                        selected: t == tab,
                        onSelected: (_) => controller.select(t),
                      ),
                    ),
                ],
              ),
            ),
            if (async.value?.switching ?? false)
              const Padding(
                padding: EdgeInsets.only(top: 8),
                child: LinearProgressIndicator(),
              ),
            const SizedBox(height: 12),
            ...async.when(
              loading: () => const [
                Padding(
                  padding: EdgeInsets.all(48),
                  child: Center(child: CircularProgressIndicator()),
                ),
              ],
              error: (error, _) => [
                _Problem(
                  message: friendlyError(error),
                  onRetry: () => ref.invalidate(provider),
                ),
              ],
              data: (state) => [
                if (state.orders.isEmpty && !state.switching)
                  _Empty(tab: state.tab)
                else
                  for (final order in state.orders)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 8),
                      child: LayawayPlanRow(
                        order: order,
                        onTap: () => context.go('/orders/${order.id}'),
                      ),
                    ),
                if (state.loadMoreError != null)
                  Text(
                    friendlyError(state.loadMoreError!),
                    style: TextStyle(color: theme.colorScheme.error),
                  ),
                if (state.hasMore)
                  Center(
                    child: OutlinedButton(
                      key: const ValueKey('layaway-load-more'),
                      onPressed: state.loadingMore ? null : controller.loadMore,
                      child: Text(state.loadingMore ? 'Loading…' : 'Load more'),
                    ),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _Totals extends StatelessWidget {
  const _Totals({required this.totals});

  final LayawayTotals? totals;

  @override
  Widget build(BuildContext context) {
    final t = totals;
    final tiles = <(String, String, String, IconData)>[
      (
        'deposits',
        'Deposits held',
        t == null ? '—' : layawayMoney(t.depositsHeld),
        Icons.savings_outlined,
      ),
      (
        'outstanding',
        'Balance outstanding',
        t == null ? '—' : layawayMoney(t.balanceOutstanding),
        Icons.hourglass_bottom,
      ),
      (
        'refund',
        'Refund pending',
        t == null ? '—' : layawayMoney(t.refundPending),
        Icons.undo,
      ),
      ('plans', 'Plans', t == null ? '—' : '${t.plans}', Icons.event_repeat),
      (
        'overdue',
        'Overdue',
        t == null ? '—' : '${t.overdue}',
        Icons.warning_amber_rounded,
      ),
    ];
    return LayoutBuilder(
      builder: (context, constraints) {
        final columns = constraints.maxWidth >= 900
            ? 5
            : constraints.maxWidth >= 520
            ? 3
            : 2;
        final width = (constraints.maxWidth - (columns - 1) * 12) / columns;
        return Wrap(
          spacing: 12,
          runSpacing: 12,
          children: [
            for (final (key, label, value, icon) in tiles)
              SizedBox(
                width: width,
                child: _StatTile(
                  key: ValueKey('layaway-total-$key'),
                  label: label,
                  value: value,
                  icon: icon,
                  alert: key == 'overdue' && (t?.overdue ?? 0) > 0,
                ),
              ),
          ],
        );
      },
    );
  }
}

class _StatTile extends StatelessWidget {
  const _StatTile({
    super.key,
    required this.label,
    required this.value,
    required this.icon,
    this.alert = false,
  });

  final String label;
  final String value;
  final IconData icon;
  final bool alert;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final color = alert ? scheme.error : scheme.primary;
    return Semantics(
      label: '$label: $value',
      excludeSemantics: true,
      child: Container(
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          color: scheme.surfaceContainerLow,
          borderRadius: BorderRadius.circular(12),
          border: Border.all(
            color: alert ? scheme.error : scheme.outlineVariant,
          ),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(icon, size: 16, color: color),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    label,
                    style: theme.textTheme.labelMedium?.copyWith(
                      color: scheme.onSurfaceVariant,
                    ),
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 6),
            Text(
              value,
              style: theme.textTheme.titleLarge?.copyWith(
                fontWeight: FontWeight.w700,
                color: alert ? scheme.error : null,
                fontFeatures: const [FontFeature.tabularFigures()],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// One plan in the staff list: customer, progress, next due date, balance.
class LayawayPlanRow extends StatelessWidget {
  const LayawayPlanRow({super.key, required this.order, this.onTap});

  final Order order;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final scheme = theme.colorScheme;
    final plan = order.layaway;
    final overdue = plan.status == LayawayStatus.LAYAWAY_STATUS_OVERDUE;
    final next = layawayNextLine(plan);
    final outcome = layawayOutcome(plan);
    final nextText = next.isNotEmpty
        ? next
        : outcome.isNotEmpty
        ? outcome.last
        : '';
    final title = order.orderNumber.isNotEmpty
        ? '#${order.orderNumber}'
        : order.id;

    final customer = order.profileId.isEmpty
        ? Text('Guest', style: theme.textTheme.bodyMedium)
        : ProfileBadgeById(profileId: order.profileId, avatarSize: 24);
    final progress = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        ClipRRect(
          borderRadius: BorderRadius.circular(999),
          child: LinearProgressIndicator(
            value: plan.paidPercent.clamp(0, 100) / 100,
            minHeight: 8,
            color: overdue ? scheme.error : const Color(0xFF067647),
            backgroundColor: scheme.surfaceContainerHighest,
          ),
        ),
        const SizedBox(height: 4),
        Text(
          '${layawayMoney(plan.paid)} of '
          '${layawayMoney(plan.hasTotal() ? plan.total : order.total)} paid',
          style: theme.textTheme.bodySmall,
        ),
      ],
    );
    final nextWidget = Text(
      nextText,
      style: theme.textTheme.bodySmall?.copyWith(
        color: overdue ? scheme.error : scheme.onSurfaceVariant,
        fontWeight: overdue ? FontWeight.w600 : null,
      ),
    );
    final balance = Column(
      crossAxisAlignment: CrossAxisAlignment.end,
      children: [
        Text(
          'Balance',
          style: theme.textTheme.labelSmall?.copyWith(
            color: scheme.onSurfaceVariant,
          ),
        ),
        Text(
          plan.hasBalance()
              ? layawayMoney(plan.balance)
              : formatMinor(0, order.total.currencyCode),
          style: theme.textTheme.titleSmall?.copyWith(
            fontWeight: FontWeight.w700,
            fontFeatures: const [FontFeature.tabularFigures()],
          ),
        ),
      ],
    );

    return Card(
      key: ValueKey('layaway-row-${order.id}'),
      elevation: 0,
      margin: EdgeInsets.zero,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: overdue ? scheme.error : scheme.outlineVariant),
      ),
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(12),
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final header = Wrap(
                spacing: 8,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    title,
                    style: theme.textTheme.titleSmall?.copyWith(
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                  LayawayChip(plan: plan),
                ],
              );
              if (constraints.maxWidth < 640) {
                return Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(child: header),
                        balance,
                      ],
                    ),
                    const SizedBox(height: 8),
                    customer,
                    const SizedBox(height: 8),
                    progress,
                    if (nextText.isNotEmpty) ...[
                      const SizedBox(height: 4),
                      nextWidget,
                    ],
                  ],
                );
              }
              return Row(
                children: [
                  Expanded(
                    flex: 4,
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [header, const SizedBox(height: 6), customer],
                    ),
                  ),
                  const SizedBox(width: 16),
                  Expanded(flex: 3, child: progress),
                  const SizedBox(width: 16),
                  Expanded(flex: 3, child: nextWidget),
                  const SizedBox(width: 16),
                  balance,
                ],
              );
            },
          ),
        ),
      ),
    );
  }
}

class _Empty extends StatelessWidget {
  const _Empty({required this.tab});

  final LayawayTab tab;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final text = switch (tab) {
      LayawayTab.active => 'No layaway plans are running.',
      LayawayTab.dueThisWeek => 'No payments are due in the next 7 days.',
      LayawayTab.overdue => 'No plans are overdue.',
      LayawayTab.completed => 'No plans have been paid in full yet.',
      LayawayTab.ended => 'No plans have been cancelled or forfeited.',
      LayawayTab.refundPending => 'Nothing is waiting to be paid back.',
    };
    return Padding(
      key: const ValueKey('layaway-empty'),
      padding: const EdgeInsets.symmetric(vertical: 40),
      child: Column(
        children: [
          Icon(
            Icons.event_available_outlined,
            size: 40,
            color: theme.colorScheme.onSurfaceVariant,
          ),
          const SizedBox(height: 8),
          Text(
            text,
            style: theme.textTheme.bodyMedium?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        ],
      ),
    );
  }
}

class _Problem extends StatelessWidget {
  const _Problem({required this.message, required this.onRetry});

  final String message;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      key: const ValueKey('layaway-error'),
      padding: const EdgeInsets.symmetric(vertical: 32),
      child: Column(
        children: [
          Icon(Icons.error_outline, size: 40, color: theme.colorScheme.error),
          const SizedBox(height: 8),
          Text(
            'Could not load layaway plans',
            style: theme.textTheme.titleMedium,
          ),
          const SizedBox(height: 4),
          Text(message, textAlign: TextAlign.center),
          const SizedBox(height: 12),
          OutlinedButton.icon(
            onPressed: onRetry,
            icon: const Icon(Icons.refresh, size: 18),
            label: const Text('Retry'),
          ),
        ],
      ),
    );
  }
}
