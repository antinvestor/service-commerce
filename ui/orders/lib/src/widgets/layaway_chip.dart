import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:material_ui/material_ui.dart';

import '../utils/layaway.dart';

/// "Layaway · 50% paid" on an order in a list, or the plan's state when it
/// is overdue or has ended.
class LayawayChip extends StatelessWidget {
  const LayawayChip({super.key, required this.plan});

  final OrderLayaway plan;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final (_, tone) = layawayStatusWords(plan.status);
    final overdue = plan.status == LayawayStatus.LAYAWAY_STATUS_OVERDUE;
    final color = layawayRunning(plan.status) && !overdue
        ? scheme.primary
        : layawayToneColor(tone, scheme);
    final label = layawayChipLabel(plan);
    return Semantics(
      label: label,
      excludeSemantics: true,
      child: Container(
        key: ValueKey('layaway-chip-${plan.status.value}'),
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
        decoration: BoxDecoration(
          color: color.withAlpha(25),
          borderRadius: BorderRadius.circular(8),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(
              overdue ? Icons.warning_amber_rounded : Icons.event_repeat,
              size: 12,
              color: color,
            ),
            const SizedBox(width: 4),
            Flexible(
              child: Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  color: color,
                  fontSize: 12,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
