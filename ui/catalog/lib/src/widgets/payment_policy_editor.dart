import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';

/// Largest `balance_due_days` the service accepts.
const maxBalanceDueDays = 3650;

/// Checks [policy] against the ranges the service enforces. Returns a
/// user-facing message for the first problem, or `null` when it is valid.
///
/// Callers that save a policy from [PaymentPolicyEditor] should run this
/// first and block the save on a non-null result.
String? validatePaymentPolicy(PaymentPolicy? policy) {
  if (policy == null) return null;
  if (policy.hasLayaway()) {
    final error = validateLayawayOffer(policy.layaway);
    if (error != null) return error;
  }
  if (!policy.allowInstalments) return null;
  if (_percentError(policy.minDepositPercent) != null) {
    return 'Minimum deposit must be between 0 and 100%.';
  }
  if (_percentError(policy.minInstalmentPercent) != null) {
    return 'Minimum instalment must be between 0 and 100%.';
  }
  if (_daysError(policy.balanceDueDays) != null) {
    return 'Balance due days must be between 0 and $maxBalanceDueDays.';
  }
  if (_percentError(policy.fulfilAtPercent) != null) {
    return 'Fulfil at must be between 0 and 100%.';
  }
  for (final t in policy.signalThresholds) {
    if (t < 1 || t > 100) {
      return 'Signal thresholds must be between 1 and 100%.';
    }
  }
  return null;
}

/// Fewest and most scheduled payments a layaway plan may have, the deposit
/// included.
const minLayawayInstalments = 2;
const maxLayawayInstalments = 24;

/// Most instalment options a layaway offer may list.
const maxLayawayInstalmentOptions = 8;

/// The frequencies a layaway plan's payments may fall due at, in order.
const layawayFrequencies = [
  LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY,
  LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY,
  LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY,
];

/// `Weekly`, `Fortnightly` or `Monthly`.
String layawayFrequencyLabel(LayawayFrequency f) => switch (f) {
  LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY => 'Weekly',
  LayawayFrequency.LAYAWAY_FREQUENCY_FORTNIGHTLY => 'Fortnightly',
  LayawayFrequency.LAYAWAY_FREQUENCY_MONTHLY => 'Monthly',
  _ => 'Unknown',
};

/// Checks a layaway offer against the limits the service enforces.
String? validateLayawayOffer(LayawayOffer offer) {
  if (offer.frequencies.length > layawayFrequencies.length ||
      offer.frequencies.toSet().length != offer.frequencies.length ||
      offer.frequencies.any((f) => !layawayFrequencies.contains(f))) {
    return 'Layaway frequencies must be weekly, fortnightly or monthly, each '
        'once.';
  }
  if (offer.instalmentOptions.length > maxLayawayInstalmentOptions) {
    return 'Offer at most $maxLayawayInstalmentOptions numbers of payments.';
  }
  if (offer.instalmentOptions.toSet().length !=
          offer.instalmentOptions.length ||
      offer.instalmentOptions.any(
        (n) => n < minLayawayInstalments || n > maxLayawayInstalments,
      )) {
    return 'Numbers of payments must be between $minLayawayInstalments and '
        '$maxLayawayInstalments, each once.';
  }
  return null;
}

/// One-line summary of a layaway offer: "Layaway weekly or monthly, 3, 4
/// or 6 payments, flexible plans".
String describeLayawayOffer(LayawayOffer offer) {
  if (!offer.enabled) return 'No layaway';
  final frequencies = offer.frequencies.isEmpty
      ? 'any frequency'
      : offer.frequencies
            .map((f) => layawayFrequencyLabel(f).toLowerCase())
            .join(' or ');
  final counts = offer.instalmentOptions.isEmpty
      ? 'up to the seller limit'
      : '${offer.instalmentOptions.join(', ')} payments';
  return 'Layaway $frequencies, $counts'
      '${offer.allowFlexible ? ', flexible plans' : ''}';
}

/// One-line plain-language summary of [policy], e.g. for a detail page.
String describePaymentPolicy(PaymentPolicy policy) {
  final layaway = policy.hasLayaway() && policy.layaway.enabled
      ? ' · ${describeLayawayOffer(policy.layaway)}'
      : '';
  if (!policy.allowInstalments) return 'Pay in full$layaway';
  final parts = <String>['Instalments allowed'];
  if (policy.minDepositPercent > 0) {
    parts.add('${policy.minDepositPercent}% deposit');
  }
  if (policy.minInstalmentPercent > 0) {
    parts.add('min ${policy.minInstalmentPercent}% per instalment');
  }
  parts.add(
    policy.balanceDueDays > 0
        ? 'balance due in ${policy.balanceDueDays} days'
        : 'no deadline',
  );
  parts.add(
    policy.fulfilAtPercent > 0 && policy.fulfilAtPercent < 100
        ? 'fulfil at ${policy.fulfilAtPercent}%'
        : 'fulfil when paid in full',
  );
  if (policy.signalThresholds.isNotEmpty) {
    parts.add(
      'signals at ${policy.signalThresholds.map((t) => '$t%').join(', ')}',
    );
  }
  if (policy.cancelWhenOverdue) parts.add('cancel when overdue');
  return parts.join(' · ') + layaway;
}

/// A product's layaway: follow the shop's offer, or its own on or off.
enum LayawayOverride { inherit, on, off }

String? _percentError(int value) =>
    value < 0 || value > 100 ? 'Enter 0 to 100' : null;

String? _daysError(int value) => value < 0 || value > maxBalanceDueDays
    ? 'Enter 0 to $maxBalanceDueDays'
    : null;

/// Edits a [PaymentPolicy]: whether buyers may pay in instalments and the
/// rules that apply when they do, and whether they may buy on layaway.
///
/// Layaway is its own section: the shop turns it on or off; a product (with
/// [allowInherit]) follows the shop's offer, or turns it on or off for
/// itself. The seller's billing layaway policy must also be on, and its
/// limits apply to whatever is offered here.
///
/// Every edit reports the resulting policy through [onChanged]; run
/// [validatePaymentPolicy] on it before saving. With [allowInherit] a switch
/// lets the policy be left unset (reported as `null`), meaning the shop's
/// policy applies.
///
/// [initial] is read once, like `TextFormField.initialValue`; give the
/// widget a new key to reset it to a different policy.
class PaymentPolicyEditor extends StatefulWidget {
  const PaymentPolicyEditor({
    super.key,
    required this.initial,
    required this.onChanged,
    this.allowInherit = false,
    this.inheritLabel = 'Use the shop policy',
  });

  final PaymentPolicy? initial;
  final ValueChanged<PaymentPolicy?> onChanged;
  final bool allowInherit;
  final String inheritLabel;

  @override
  State<PaymentPolicyEditor> createState() => _PaymentPolicyEditorState();
}

class _PaymentPolicyEditorState extends State<PaymentPolicyEditor> {
  late bool _override;
  late bool _allowInstalments;
  late bool _cancelWhenOverdue;
  late List<int> _thresholds;
  late final TextEditingController _deposit;
  late final TextEditingController _instalment;
  late final TextEditingController _dueDays;
  late final TextEditingController _fulfilAt;
  final _thresholdInput = TextEditingController();
  String? _thresholdError;
  late LayawayOverride _layaway;
  late Set<LayawayFrequency> _frequencies;
  late List<int> _instalmentOptions;
  late bool _allowFlexible;
  final _instalmentInput = TextEditingController();
  String? _instalmentError;

  @override
  void initState() {
    super.initState();
    final p = widget.initial ?? PaymentPolicy();
    _override = !widget.allowInherit || widget.initial != null;
    _allowInstalments = p.allowInstalments;
    _cancelWhenOverdue = p.cancelWhenOverdue;
    _thresholds = _normalise(p.signalThresholds);
    _deposit = TextEditingController(text: '${p.minDepositPercent}');
    _instalment = TextEditingController(text: '${p.minInstalmentPercent}');
    _dueDays = TextEditingController(text: '${p.balanceDueDays}');
    _fulfilAt = TextEditingController(text: '${p.fulfilAtPercent}');
    final offer = p.layaway;
    _layaway = !p.hasLayaway()
        ? (widget.allowInherit ? LayawayOverride.inherit : LayawayOverride.off)
        : offer.enabled
        ? LayawayOverride.on
        : LayawayOverride.off;
    // No frequencies listed offers every one the billing policy allows.
    _frequencies = offer.frequencies.isEmpty
        ? layawayFrequencies.toSet()
        : offer.frequencies.where(layawayFrequencies.contains).toSet();
    _instalmentOptions =
        offer.instalmentOptions
            .where(
              (n) => n >= minLayawayInstalments && n <= maxLayawayInstalments,
            )
            .toSet()
            .toList()
          ..sort();
    _allowFlexible = offer.allowFlexible;
  }

  @override
  void dispose() {
    _deposit.dispose();
    _instalment.dispose();
    _dueDays.dispose();
    _fulfilAt.dispose();
    _thresholdInput.dispose();
    _instalmentInput.dispose();
    super.dispose();
  }

  static List<int> _normalise(Iterable<int> values) =>
      (values.where((v) => v >= 1 && v <= 100).toSet().toList()..sort());

  static int _read(TextEditingController c) => int.tryParse(c.text.trim()) ?? 0;

  /// The layaway offer to save: absent to follow the shop (or, on a shop,
  /// when layaway is off), else the product's own on or off.
  LayawayOffer? _layawayOffer() {
    switch (_layaway) {
      case LayawayOverride.inherit:
        return null;
      case LayawayOverride.off:
        return widget.allowInherit ? LayawayOffer(enabled: false) : null;
      case LayawayOverride.on:
        return LayawayOffer(
          enabled: true,
          // Every frequency is sent as none, which also offers any the
          // billing policy adds later.
          frequencies: _frequencies.length == layawayFrequencies.length
              ? const []
              : layawayFrequencies.where(_frequencies.contains).toList(),
          instalmentOptions: _instalmentOptions,
          allowFlexible: _allowFlexible,
        );
    }
  }

  PaymentPolicy? _current() {
    if (!_override) return null;
    final layaway = _layawayOffer();
    if (!_allowInstalments) {
      return PaymentPolicy(allowInstalments: false, layaway: layaway);
    }
    return PaymentPolicy(
      layaway: layaway,
      allowInstalments: true,
      minDepositPercent: _read(_deposit),
      minInstalmentPercent: _read(_instalment),
      balanceDueDays: _read(_dueDays),
      fulfilAtPercent: _read(_fulfilAt),
      signalThresholds: _thresholds,
      cancelWhenOverdue: _cancelWhenOverdue,
    );
  }

  void _emit() => widget.onChanged(_current());

  void _update(VoidCallback change) {
    setState(change);
    _emit();
  }

  void _addThreshold() {
    final text = _thresholdInput.text.trim();
    if (text.isEmpty) return;
    final value = int.tryParse(text);
    if (value == null || value < 1 || value > 100) {
      setState(() => _thresholdError = 'Enter a whole number from 1 to 100');
      return;
    }
    _thresholdInput.clear();
    _update(() {
      _thresholdError = null;
      _thresholds = _normalise([..._thresholds, value]);
    });
  }

  void _addInstalmentOption() {
    final text = _instalmentInput.text.trim();
    if (text.isEmpty) return;
    final value = int.tryParse(text);
    if (value == null ||
        value < minLayawayInstalments ||
        value > maxLayawayInstalments) {
      setState(
        () => _instalmentError =
            'Enter $minLayawayInstalments to $maxLayawayInstalments',
      );
      return;
    }
    if (!_instalmentOptions.contains(value) &&
        _instalmentOptions.length >= maxLayawayInstalmentOptions) {
      setState(
        () => _instalmentError = 'At most $maxLayawayInstalmentOptions options',
      );
      return;
    }
    _instalmentInput.clear();
    _update(() {
      _instalmentError = null;
      _instalmentOptions = ({..._instalmentOptions, value}.toList()..sort());
    });
  }

  void _toggleFrequency(LayawayFrequency f, bool selected) {
    if (!selected && _frequencies.length == 1) {
      // At least one frequency stays offered.
      return;
    }
    _update(() {
      if (selected) {
        _frequencies.add(f);
      } else {
        _frequencies.remove(f);
      }
    });
  }

  Widget _layawaySection(ThemeData theme, TextStyle? helper) {
    final on = _layaway == LayawayOverride.on;
    return Column(
      key: const ValueKey('payment-policy-layaway'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        const Divider(height: 32),
        Text('Layaway', style: theme.textTheme.titleSmall),
        const SizedBox(height: 2),
        Text(
          'Buyers reserve the items with a deposit and pay the rest in '
          'scheduled instalments. They get the items once it is paid in full.',
          style: helper,
        ),
        const SizedBox(height: 8),
        if (widget.allowInherit)
          SegmentedButton<LayawayOverride>(
            key: const ValueKey('payment-policy-layaway-mode'),
            segments: const [
              ButtonSegment(
                value: LayawayOverride.inherit,
                label: Text('Inherit shop'),
              ),
              ButtonSegment(value: LayawayOverride.on, label: Text('On')),
              ButtonSegment(value: LayawayOverride.off, label: Text('Off')),
            ],
            selected: {_layaway},
            showSelectedIcon: false,
            onSelectionChanged: (v) => _update(() => _layaway = v.single),
          )
        else
          SwitchListTile(
            key: const ValueKey('payment-policy-layaway-enabled'),
            contentPadding: EdgeInsets.zero,
            title: const Text('Offer layaway'),
            subtitle: const Text(
              'Also needs layaway turned on in the seller billing policy '
              'below.',
            ),
            value: on,
            onChanged: (v) => _update(
              () => _layaway = v ? LayawayOverride.on : LayawayOverride.off,
            ),
          ),
        if (widget.allowInherit) ...[
          const SizedBox(height: 6),
          Text(switch (_layaway) {
            LayawayOverride.inherit =>
              "This product follows the shop's layaway offer.",
            LayawayOverride.on => 'This product offers its own layaway plans.',
            LayawayOverride.off => 'This product is never sold on layaway.',
          }, style: helper),
        ],
        if (on) ...[
          const SizedBox(height: 12),
          Text('How often buyers pay', style: theme.textTheme.labelLarge),
          const SizedBox(height: 2),
          Text(
            'The frequencies buyers may choose. Keep at least one.',
            style: helper,
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              for (final f in layawayFrequencies)
                FilterChip(
                  key: ValueKey('layaway-frequency-${f.value}'),
                  label: Text(layawayFrequencyLabel(f)),
                  selected: _frequencies.contains(f),
                  onSelected: (v) => _toggleFrequency(f, v),
                ),
            ],
          ),
          const SizedBox(height: 16),
          Text('Numbers of payments', style: theme.textTheme.labelLarge),
          const SizedBox(height: 2),
          Text(
            'The plan lengths buyers may choose, deposit included '
            '($minLayawayInstalments to $maxLayawayInstalments, up to '
            '$maxLayawayInstalmentOptions options). None offers every length up '
            "to the seller's maximum.",
            style: helper,
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              for (final n in _instalmentOptions)
                InputChip(
                  label: Text('$n payments'),
                  onDeleted: () => _update(() => _instalmentOptions.remove(n)),
                  deleteButtonTooltipMessage: 'Remove $n',
                ),
              SizedBox(
                width: 170,
                child: TextField(
                  key: const ValueKey('layaway-instalments-input'),
                  controller: _instalmentInput,
                  keyboardType: TextInputType.number,
                  inputFormatters: [
                    FilteringTextInputFormatter.digitsOnly,
                    LengthLimitingTextInputFormatter(2),
                  ],
                  decoration: InputDecoration(
                    isDense: true,
                    hintText: 'e.g. 4',
                    errorText: _instalmentError,
                    errorMaxLines: 2,
                    suffixIcon: IconButton(
                      icon: const Icon(Icons.add, size: 18),
                      tooltip: 'Add number of payments',
                      onPressed: _addInstalmentOption,
                    ),
                  ),
                  onSubmitted: (_) => _addInstalmentOption(),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          SwitchListTile(
            key: const ValueKey('payment-policy-layaway-flexible'),
            contentPadding: EdgeInsets.zero,
            title: const Text('Allow flexible plans'),
            subtitle: const Text(
              'Buyers may pay any amount at any time, as long as they reach '
              'each payment date\'s total by that date.',
            ),
            value: _allowFlexible,
            onChanged: (v) => _update(() => _allowFlexible = v),
          ),
        ],
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final helper = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (widget.allowInherit)
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text("Override the shop's payment policy"),
            subtitle: Text(
              _override
                  ? 'This product uses its own payment rules.'
                  : widget.inheritLabel,
            ),
            value: _override,
            onChanged: (v) => _update(() => _override = v),
          ),
        if (_override) ...[
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Allow instalments'),
            subtitle: const Text(
              'Buyers may pay in more than one payment instead of all at once.',
            ),
            value: _allowInstalments,
            onChanged: (v) => _update(() => _allowInstalments = v),
          ),
          if (_allowInstalments) ...[
            const SizedBox(height: 8),
            _NumberField(
              label: 'Minimum deposit (%)',
              helper:
                  'The first payment must be at least this share of the '
                  'order total. 0 accepts any amount.',
              controller: _deposit,
              error: _percentError(_read(_deposit)),
              onChanged: () => _update(() {}),
            ),
            _NumberField(
              label: 'Minimum instalment (%)',
              helper:
                  'Every later payment, except the one that clears the '
                  'balance, must be at least this share of the total.',
              controller: _instalment,
              error: _percentError(_read(_instalment)),
              onChanged: () => _update(() {}),
            ),
            _NumberField(
              label: 'Balance due (days)',
              helper:
                  'Days the buyer has to pay the rest after the first '
                  'payment. 0 means no deadline.',
              controller: _dueDays,
              error: _daysError(_read(_dueDays)),
              onChanged: () => _update(() {}),
            ),
            _NumberField(
              label: 'Fulfil at (%)',
              helper:
                  'Share that must be paid before the order can be '
                  'shipped or delivered. 0 means only when paid in full.',
              controller: _fulfilAt,
              error: _percentError(_read(_fulfilAt)),
              onChanged: () => _update(() {}),
            ),
            const SizedBox(height: 4),
            Text('Signal thresholds (%)', style: theme.textTheme.labelLarge),
            const SizedBox(height: 2),
            Text(
              'You get a signal (webhook, notification and order event) '
              'when the paid share crosses each of these marks.',
              style: helper,
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                for (final t in _thresholds)
                  InputChip(
                    label: Text('$t%'),
                    onDeleted: () => _update(() => _thresholds.remove(t)),
                    deleteButtonTooltipMessage: 'Remove $t%',
                  ),
                SizedBox(
                  width: 170,
                  child: TextField(
                    key: const ValueKey('payment-policy-threshold-input'),
                    controller: _thresholdInput,
                    keyboardType: TextInputType.number,
                    inputFormatters: [
                      FilteringTextInputFormatter.digitsOnly,
                      LengthLimitingTextInputFormatter(3),
                    ],
                    decoration: InputDecoration(
                      isDense: true,
                      hintText: 'e.g. 50',
                      errorText: _thresholdError,
                      errorMaxLines: 2,
                      suffixIcon: IconButton(
                        icon: const Icon(Icons.add, size: 18),
                        tooltip: 'Add threshold',
                        onPressed: _addThreshold,
                      ),
                    ),
                    onSubmitted: (_) => _addThreshold(),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              title: const Text('Cancel when overdue'),
              subtitle: const Text(
                'When the balance deadline passes, cancel the order, put '
                'the stock back and record a refund of what was paid.',
              ),
              value: _cancelWhenOverdue,
              onChanged: (v) => _update(() => _cancelWhenOverdue = v),
            ),
          ] else
            Text('Buyers pay the full amount in one payment.', style: helper),
          _layawaySection(theme, helper),
        ] else if (widget.allowInherit)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Text(
              "Layaway also follows the shop. Override the payment policy to "
              'turn it on or off for this product.',
              style: helper,
            ),
          ),
      ],
    );
  }
}

class _NumberField extends StatelessWidget {
  const _NumberField({
    required this.label,
    required this.helper,
    required this.controller,
    required this.error,
    required this.onChanged,
  });

  final String label;
  final String helper;
  final TextEditingController controller;
  final String? error;
  final VoidCallback onChanged;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: TextField(
        controller: controller,
        keyboardType: TextInputType.number,
        inputFormatters: [
          FilteringTextInputFormatter.digitsOnly,
          LengthLimitingTextInputFormatter(4),
        ],
        decoration: InputDecoration(
          labelText: label,
          helperText: helper,
          helperMaxLines: 3,
          errorText: error,
        ),
        onChanged: (_) => onChanged(),
      ),
    );
  }
}
