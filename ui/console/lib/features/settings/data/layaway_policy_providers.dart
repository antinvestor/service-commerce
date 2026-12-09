import 'package:antinvestor_api_billing/antinvestor_api_billing.dart'
    as billing;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/auth/tenant_context_provider.dart';
import '../../../core/services/billing_client_provider.dart';

/// The seller partition's billing layaway policy, with billing's defaults
/// for what the partition has not set. Read again when the partition the
/// console works in changes.
final layawayPolicyProvider = FutureProvider<billing.LayawayPolicy>((
  ref,
) async {
  ref.watch(tenantScopeProvider.select((scope) => scope.partitionId));
  final response = await ref
      .watch(billingServiceClientProvider)
      .getLayawayPolicy(billing.GetLayawayPolicyRequest());
  return response.data;
});

/// Saves the partition's layaway policy through billing, which checks
/// `layaway_policy_manage` (owner, admin) and writes the partition's
/// properties.
class LayawayPolicyNotifier extends Notifier<AsyncValue<void>> {
  @override
  AsyncValue<void> build() => const AsyncValue.data(null);

  Future<billing.LayawayPolicy> save(billing.LayawayPolicy policy) async {
    state = const AsyncValue.loading();
    try {
      final response = await ref
          .read(billingServiceClientProvider)
          .updateLayawayPolicy(
            billing.UpdateLayawayPolicyRequest(data: policy),
          );
      state = const AsyncValue.data(null);
      ref.invalidate(layawayPolicyProvider);
      return response.data;
    } catch (e, st) {
      state = AsyncValue.error(e, st);
      rethrow;
    }
  }
}

final layawayPolicyNotifierProvider =
    NotifierProvider<LayawayPolicyNotifier, AsyncValue<void>>(
      LayawayPolicyNotifier.new,
    );

/// Bounds billing accepts for each setting (docs/layaway.md §2).
abstract final class LayawayBounds {
  static const minDeposit = (0, 90);
  static const maxTermDays = (7, 365);
  static const maxInstalments = (2, 24);
  static const depositWindowHours = (1, 168);
  static const minPayment = (1, 100);
  static const graceDays = (0, 30);
  static const reminderDay = (-14, 14);
  static const maxReminders = 5;
  static const cancellationFee = (0, 50);
}

/// A layaway policy being edited: the typed values before they are a
/// [billing.LayawayPolicy].
class LayawayPolicyDraft {
  LayawayPolicyDraft({
    required this.enabled,
    required this.minDepositPercent,
    required this.maxTermDays,
    required this.frequencies,
    required this.maxInstalments,
    required this.depositWindowHours,
    required this.flexible,
    required this.minPaymentPercent,
    required this.graceDays,
    required this.reminderDays,
    required this.cancellationFeePercent,
    required this.customerCancel,
  });

  factory LayawayPolicyDraft.of(billing.LayawayPolicy p) => LayawayPolicyDraft(
    enabled: p.enabled,
    minDepositPercent: '${p.minDepositPercent}',
    maxTermDays: '${p.maxTermDays}',
    frequencies: p.frequencies.toSet(),
    maxInstalments: '${p.maxInstalments}',
    depositWindowHours: '${p.depositWindowHours}',
    flexible: p.flexible,
    minPaymentPercent: '${p.minPaymentPercent}',
    graceDays: '${p.graceDays}',
    reminderDays: p.reminderDays.join(', '),
    cancellationFeePercent: '${p.cancellationFeePercent}',
    customerCancel: p.customerCancel,
  );

  bool enabled;
  String minDepositPercent;
  String maxTermDays;
  Set<billing.LayawayFrequency> frequencies;
  String maxInstalments;
  String depositWindowHours;
  bool flexible;
  String minPaymentPercent;
  String graceDays;

  /// Days from each due date, comma separated: `-3, 0, 1`.
  String reminderDays;
  String cancellationFeePercent;
  bool customerCancel;

  /// The reminder days typed, or null when any is not a whole number.
  List<int>? get reminders {
    final parts = reminderDays
        .split(',')
        .map((s) => s.trim())
        .where((s) => s.isNotEmpty)
        .toList();
    final values = parts.map(int.tryParse).toList();
    if (values.any((v) => v == null)) return null;
    return values.cast<int>();
  }

  /// A message per field that is out of bounds; empty when the draft is
  /// valid. Keys are the field names used by the editor.
  Map<String, String> validate() {
    final errors = <String, String>{};
    void range(String key, String raw, (int, int) bounds, String unit) {
      final value = int.tryParse(raw.trim());
      final (lo, hi) = bounds;
      if (value == null || value < lo || value > hi) {
        errors[key] = 'Enter $lo to $hi$unit';
      }
    }

    range('minDeposit', minDepositPercent, LayawayBounds.minDeposit, '%');
    range('maxTerm', maxTermDays, LayawayBounds.maxTermDays, ' days');
    range(
      'maxInstalments',
      maxInstalments,
      LayawayBounds.maxInstalments,
      ' payments',
    );
    range(
      'depositWindow',
      depositWindowHours,
      LayawayBounds.depositWindowHours,
      ' hours',
    );
    if (flexible) {
      range('minPayment', minPaymentPercent, LayawayBounds.minPayment, '%');
    }
    range('grace', graceDays, LayawayBounds.graceDays, ' days');
    range(
      'cancellationFee',
      cancellationFeePercent,
      LayawayBounds.cancellationFee,
      '%',
    );
    if (frequencies.isEmpty) {
      errors['frequencies'] = 'Offer at least one frequency';
    }
    final days = reminders;
    final (lo, hi) = LayawayBounds.reminderDay;
    if (days == null) {
      errors['reminders'] = 'Use whole numbers separated by commas';
    } else if (days.isEmpty) {
      // Billing keeps the current days when none are sent.
      errors['reminders'] = 'Enter at least one day';
    } else if (days.length > LayawayBounds.maxReminders) {
      errors['reminders'] = 'At most ${LayawayBounds.maxReminders} reminders';
    } else if (days.any((d) => d < lo || d > hi)) {
      errors['reminders'] = 'Each day must be from $lo to $hi';
    } else if (days.toSet().length != days.length) {
      errors['reminders'] = 'Each day only once';
    }
    return errors;
  }

  /// The policy to save, every field present. Call [validate] first.
  billing.LayawayPolicy toPolicy() {
    int read(String raw) => int.parse(raw.trim());
    final policy = billing.LayawayPolicy(
      enabled: enabled,
      minDepositPercent: read(minDepositPercent),
      maxTermDays: read(maxTermDays),
      frequencies: billing.LayawayFrequency.values.where(frequencies.contains),
      maxInstalments: read(maxInstalments),
      depositWindowHours: read(depositWindowHours),
      flexible: flexible,
      graceDays: read(graceDays),
      reminderDays: (reminders ?? const <int>[]).toSet().toList()..sort(),
      cancellationFeePercent: read(cancellationFeePercent),
      customerCancel: customerCancel,
    );
    if (flexible) policy.minPaymentPercent = read(minPaymentPercent);
    return policy;
  }
}
