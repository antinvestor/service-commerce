import 'package:antinvestor_api_billing/antinvestor_api_billing.dart'
    as billing;
import 'package:antinvestor_ui_core/permissions/permission_provider.dart';
import 'package:connectrpc/connect.dart' show Code, ConnectException;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'data/layaway_policy_providers.dart';

/// The seller partition's billing layaway policy, beside the shop's own
/// offer: whether layaway runs at all and the limits every plan is held
/// to. Owners and admins edit it here; billing writes it to the
/// partition, so it applies to every shop of the partition. Running plans
/// keep the terms they were issued with.
class LayawayPolicyCard extends ConsumerWidget {
  const LayawayPolicyCard({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final async = ref.watch(layawayPolicyProvider);
    // shop_update is held by the partition's owners and admins, the roles
    // billing grants layaway_policy_manage to.
    final canEdit = ref.watch(hasPermissionProvider('shop_update'));
    final saving = ref.watch(layawayPolicyNotifierProvider).isLoading;

    return Column(
      key: const Key('layaway-policy-card'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Expanded(
              child: Text(
                'Seller layaway policy',
                style: theme.textTheme.titleSmall?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            if (async.hasValue)
              _EnabledPill(enabled: async.requireValue.enabled),
          ],
        ),
        const SizedBox(height: 4),
        Text(
          'Billing holds every layaway plan to these limits. They apply to '
          'all shops in this account; plans already running keep their terms.',
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        const SizedBox(height: 12),
        async.when(
          loading: () => const Padding(
            key: Key('layaway-policy-loading'),
            padding: EdgeInsets.symmetric(vertical: 16),
            child: Center(child: CircularProgressIndicator()),
          ),
          error: (error, _) => _PolicyError(
            error: error,
            onRetry: () => ref.invalidate(layawayPolicyProvider),
          ),
          data: (policy) => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              for (final (label, value, help) in policyLines(policy))
                _PolicyRow(label: label, value: value, help: help),
              const SizedBox(height: 8),
              if (canEdit)
                OutlinedButton.icon(
                  key: const Key('edit-layaway-policy'),
                  onPressed: saving ? null : () => _edit(context, ref, policy),
                  icon: const Icon(Icons.tune),
                  label: const Text('Edit layaway policy'),
                )
              else
                Text(
                  'Only the account owner or an admin can change these.',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: theme.colorScheme.onSurfaceVariant,
                  ),
                ),
            ],
          ),
        ),
      ],
    );
  }

  Future<void> _edit(
    BuildContext context,
    WidgetRef ref,
    billing.LayawayPolicy policy,
  ) async {
    final edited = await showDialog<billing.LayawayPolicy>(
      context: context,
      builder: (_) => LayawayPolicyDialog(initial: policy),
    );
    if (edited == null || !context.mounted) return;
    final messenger = ScaffoldMessenger.of(context);
    final errorColor = Theme.of(context).colorScheme.error;
    try {
      await ref.read(layawayPolicyNotifierProvider.notifier).save(edited);
      messenger.showSnackBar(
        const SnackBar(content: Text('Layaway policy saved')),
      );
    } catch (e) {
      final denied = e is ConnectException && e.code == Code.permissionDenied;
      messenger.showSnackBar(
        SnackBar(
          content: Text(
            denied
                ? 'Only the account owner or an admin can change the layaway '
                      'policy.'
                : 'Could not save the layaway policy: '
                      '${e is ConnectException ? e.message : e}',
          ),
          backgroundColor: errorColor,
        ),
      );
    }
  }
}

/// The policy as label, value and a one-line explanation.
List<(String, String, String)> policyLines(billing.LayawayPolicy p) {
  String frequencies() {
    if (p.frequencies.isEmpty) return 'Weekly, fortnightly, monthly';
    final words = p.frequencies.map(
      (f) => switch (f) {
        billing.LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY => 'weekly',
        billing.LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY => 'fortnightly',
        billing.LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY => 'monthly',
        _ => 'other',
      },
    );
    final text = words.join(', ');
    return text[0].toUpperCase() + text.substring(1);
  }

  String days(List<int> values) => values
      .map(
        (d) => d == 0
            ? 'on the day'
            : d < 0
            ? '${-d} ${-d == 1 ? 'day' : 'days'} before'
            : '$d ${d == 1 ? 'day' : 'days'} after',
      )
      .join(', ');

  return [
    (
      'Minimum deposit',
      '${p.minDepositPercent}%',
      'The smallest first payment, as a share of the total.',
    ),
    (
      'Longest plan',
      '${p.maxTermDays} days',
      'From the deposit to the last payment.',
    ),
    ('Frequencies', frequencies(), 'How often payments may fall due.'),
    (
      'Most payments',
      '${p.maxInstalments}',
      'The most scheduled payments in a plan, the deposit included.',
    ),
    (
      'Deposit window',
      '${p.depositWindowHours} hours',
      'Time to pay the deposit before the plan lapses.',
    ),
    (
      'Flexible plans',
      p.flexible
          ? 'Allowed, at least ${p.minPaymentPercent}% a payment'
          : 'Not allowed',
      'Any amount at any time, reaching each target by its date.',
    ),
    (
      'Grace',
      '${p.graceDays} days',
      'Days after a missed payment before the plan is forfeited.',
    ),
    (
      'Reminders',
      p.reminderDays.isEmpty ? 'None' : days(p.reminderDays),
      'When buyers are reminded, around each due date.',
    ),
    (
      'Cancellation fee',
      '${p.cancellationFeePercent}% of the amount paid',
      'Kept when a plan is cancelled or forfeited; the rest is refunded.',
    ),
    (
      'Buyer can cancel',
      p.customerCancel ? 'Yes' : 'No, only the shop',
      'Whether buyers may cancel their own plan at any time.',
    ),
  ];
}

class _EnabledPill extends StatelessWidget {
  const _EnabledPill({required this.enabled});

  final bool enabled;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final color = enabled ? const Color(0xFF067647) : scheme.onSurfaceVariant;
    return Container(
      key: const Key('layaway-policy-enabled'),
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 3),
      decoration: BoxDecoration(
        color: color.withAlpha(30),
        borderRadius: BorderRadius.circular(999),
      ),
      child: Text(
        enabled ? 'Layaway on' : 'Layaway off',
        style: Theme.of(context).textTheme.labelMedium?.copyWith(
          color: color,
          fontWeight: FontWeight.w700,
        ),
      ),
    );
  }
}

class _PolicyRow extends StatelessWidget {
  const _PolicyRow({
    required this.label,
    required this.value,
    required this.help,
  });

  final String label;
  final String value;
  final String help;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 5),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final labelText = Text(
            label,
            style: theme.textTheme.bodyMedium?.copyWith(
              fontWeight: FontWeight.w600,
            ),
          );
          final valueText = Text(value, style: theme.textTheme.bodyMedium);
          final helpText = Text(
            help,
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          );
          if (constraints.maxWidth < 480) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [labelText, valueText, helpText],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              SizedBox(width: 170, child: labelText),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [valueText, helpText],
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

class _PolicyError extends StatelessWidget {
  const _PolicyError({required this.error, required this.onRetry});

  final Object error;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final denied =
        error is ConnectException &&
        (error as ConnectException).code == Code.permissionDenied;
    return Container(
      key: const Key('layaway-policy-error'),
      width: double.infinity,
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: theme.colorScheme.errorContainer.withAlpha(90),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            denied
                ? 'You cannot see the billing layaway policy.'
                : 'The billing layaway policy could not be loaded.',
            style: theme.textTheme.bodyMedium,
          ),
          const SizedBox(height: 2),
          Text(
            'Layaway quotes still apply its limits; this only affects what '
            'is shown here.',
            style: theme.textTheme.bodySmall,
          ),
          if (!denied)
            TextButton.icon(
              onPressed: onRetry,
              icon: const Icon(Icons.refresh, size: 18),
              label: const Text('Retry'),
            ),
        ],
      ),
    );
  }
}

/// Edits the partition's layaway policy within billing's bounds. Pops with
/// the policy to save, or null when dismissed.
class LayawayPolicyDialog extends StatefulWidget {
  const LayawayPolicyDialog({super.key, required this.initial});

  final billing.LayawayPolicy initial;

  @override
  State<LayawayPolicyDialog> createState() => _LayawayPolicyDialogState();
}

class _LayawayPolicyDialogState extends State<LayawayPolicyDialog> {
  late final LayawayPolicyDraft _draft = LayawayPolicyDraft.of(widget.initial);
  Map<String, String> _errors = const {};
  bool _tried = false;

  void _change(VoidCallback edit) {
    setState(() {
      edit();
      if (_tried) _errors = _draft.validate();
    });
  }

  void _save() {
    final errors = _draft.validate();
    setState(() {
      _tried = true;
      _errors = errors;
    });
    if (errors.isNotEmpty) return;
    Navigator.of(context).pop(_draft.toPolicy());
  }

  Widget _number(
    String key,
    String label,
    String help,
    String value,
    ValueChanged<String> onChanged, {
    bool signed = false,
  }) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: TextFormField(
        key: Key('layaway-policy-$key'),
        initialValue: value,
        keyboardType: TextInputType.numberWithOptions(signed: signed),
        inputFormatters: signed
            ? [FilteringTextInputFormatter.allow(RegExp(r'[-0-9, ]'))]
            : [
                FilteringTextInputFormatter.digitsOnly,
                LengthLimitingTextInputFormatter(3),
              ],
        decoration: InputDecoration(
          labelText: label,
          helperText: help,
          helperMaxLines: 2,
          errorText: _errors[key],
        ),
        onChanged: (v) => _change(() => onChanged(v)),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    const frequencies = [
      (billing.LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY, 'Weekly'),
      (billing.LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY, 'Fortnightly'),
      (billing.LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY, 'Monthly'),
    ];
    return AlertDialog(
      title: const Text('Seller layaway policy'),
      content: SizedBox(
        width: 520,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              SwitchListTile(
                key: const Key('layaway-policy-enabled-switch'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Layaway enabled'),
                subtitle: const Text(
                  'Turns layaway on for every shop in this account. Each shop '
                  'still chooses to offer it in its payment policy.',
                ),
                value: _draft.enabled,
                onChanged: (v) => _change(() => _draft.enabled = v),
              ),
              const SizedBox(height: 8),
              _number(
                'minDeposit',
                'Minimum deposit (%)',
                'The smallest first payment, as a share of the total. 0 to 90.',
                _draft.minDepositPercent,
                (v) => _draft.minDepositPercent = v,
              ),
              _number(
                'maxTerm',
                'Longest plan (days)',
                'From the deposit to the last payment. 7 to 365.',
                _draft.maxTermDays,
                (v) => _draft.maxTermDays = v,
              ),
              Text('Frequencies', style: theme.textTheme.labelLarge),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                children: [
                  for (final (f, label) in frequencies)
                    FilterChip(
                      key: Key('layaway-policy-frequency-${f.value}'),
                      label: Text(label),
                      selected: _draft.frequencies.contains(f),
                      onSelected: (v) => _change(
                        () => v
                            ? _draft.frequencies.add(f)
                            : _draft.frequencies.remove(f),
                      ),
                    ),
                ],
              ),
              Padding(
                padding: const EdgeInsets.only(top: 4, bottom: 12),
                child: Text(
                  _errors['frequencies'] ?? 'How often payments may fall due.',
                  style: theme.textTheme.bodySmall?.copyWith(
                    color: _errors.containsKey('frequencies')
                        ? theme.colorScheme.error
                        : theme.colorScheme.onSurfaceVariant,
                  ),
                ),
              ),
              _number(
                'maxInstalments',
                'Most payments',
                'The most scheduled payments in a plan, the deposit '
                    'included. 2 to 24.',
                _draft.maxInstalments,
                (v) => _draft.maxInstalments = v,
              ),
              _number(
                'depositWindow',
                'Deposit window (hours)',
                'Time to pay the deposit before the plan lapses. 1 to 168.',
                _draft.depositWindowHours,
                (v) => _draft.depositWindowHours = v,
              ),
              SwitchListTile(
                key: const Key('layaway-policy-flexible'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Allow flexible plans'),
                subtitle: const Text(
                  'Buyers may pay any amount at any time, reaching each '
                  "payment date's total by that date.",
                ),
                value: _draft.flexible,
                onChanged: (v) => _change(() => _draft.flexible = v),
              ),
              if (_draft.flexible)
                _number(
                  'minPayment',
                  'Smallest flexible payment (%)',
                  'Of the total, for each flexible payment. 1 to 100.',
                  _draft.minPaymentPercent,
                  (v) => _draft.minPaymentPercent = v,
                ),
              _number(
                'grace',
                'Grace (days)',
                'Days after a missed payment before the plan is forfeited. '
                    '0 to 30.',
                _draft.graceDays,
                (v) => _draft.graceDays = v,
              ),
              _number(
                'reminders',
                'Reminder days',
                'Days from each due date, e.g. -3, 0, 1 (up to 5, -14 to 14). '
                    'A final notice before grace ends is always sent.',
                _draft.reminderDays,
                (v) => _draft.reminderDays = v,
                signed: true,
              ),
              _number(
                'cancellationFee',
                'Cancellation fee (% of the amount paid)',
                'Kept when a plan is cancelled or forfeited; the rest is '
                    'refunded. 0 to 50.',
                _draft.cancellationFeePercent,
                (v) => _draft.cancellationFeePercent = v,
              ),
              SwitchListTile(
                key: const Key('layaway-policy-customer-cancel'),
                contentPadding: EdgeInsets.zero,
                title: const Text('Buyers can cancel'),
                subtitle: const Text(
                  'Buyers may cancel their own plan at any time. Staff can '
                  'always cancel.',
                ),
                value: _draft.customerCancel,
                onChanged: (v) => _change(() => _draft.customerCancel = v),
              ),
              if (_errors.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(top: 8),
                  child: Text(
                    'Fix the highlighted settings to save.',
                    key: const Key('layaway-policy-invalid'),
                    style: TextStyle(color: theme.colorScheme.error),
                  ),
                ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: const Text('Cancel'),
        ),
        FilledButton(
          key: const Key('save-layaway-policy'),
          onPressed: _save,
          child: const Text('Save'),
        ),
      ],
    );
  }
}
