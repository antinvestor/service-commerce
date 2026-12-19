import 'package:antinvestor_api_procurement/antinvestor_api_procurement.dart';
import 'package:antinvestor_ui_core/permissions/permission_guard.dart';
import 'package:antinvestor_ui_core/widgets/amount_display.dart';
import 'package:antinvestor_ui_core/widgets/error_helpers.dart';
import 'package:antinvestor_ui_core/widgets/status_badge.dart';
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../providers/procurement_providers.dart';
import '../routing/procurement_paths.dart';
import '../util/supply.dart';
import '../widgets/load_more_footer.dart';
import '../widgets/supplier_rating_badge.dart';
import 'supplier_form.dart';
import 'supplier_item_form.dart';

/// Detail screen for a single supplier.
class SupplierDetailScreen extends ConsumerWidget {
  const SupplierDetailScreen({super.key, required this.supplierId});

  final String supplierId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final asyncSupplier = ref.watch(supplierByIdProvider(supplierId));

    return Scaffold(
      body: asyncSupplier.when(
        loading: () => const Center(child: CircularProgressIndicator()),
        error: (error, _) => Center(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                Icons.error_outline,
                size: 48,
                color: theme.colorScheme.error,
              ),
              const SizedBox(height: 16),
              Text(
                'Failed to load supplier',
                style: theme.textTheme.titleMedium,
              ),
              const SizedBox(height: 8),
              Text(
                friendlyError(error),
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ],
          ),
        ),
        data: (supplier) => SingleChildScrollView(
          padding: const EdgeInsets.all(24),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  IconButton(
                    icon: const Icon(Icons.arrow_back),
                    tooltip: 'Suppliers',
                    onPressed: () => context.go(ProcurementPaths.suppliers),
                  ),
                  const SizedBox(width: 8),
                  Icon(
                    Icons.business_outlined,
                    size: 28,
                    color: theme.colorScheme.primary,
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          supplier.name.isNotEmpty ? supplier.name : 'Supplier',
                          style: theme.textTheme.headlineSmall?.copyWith(
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                        Text(
                          supplier.id,
                          style: theme.textTheme.bodySmall?.copyWith(
                            color: theme.colorScheme.onSurfaceVariant,
                            fontFamily: 'monospace',
                          ),
                        ),
                      ],
                    ),
                  ),
                  PermissionGuard(
                    permissions: const {'supplier_manage'},
                    child: IconButton(
                      icon: const Icon(Icons.edit_outlined),
                      tooltip: 'Edit supplier',
                      onPressed: () => showSupplierForm(
                        context: context,
                        ref: ref,
                        existing: supplier,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 24),
              Wrap(
                spacing: 12,
                runSpacing: 8,
                children: [
                  StatusBadge.fromEnum(
                    value: supplier.status,
                    mapper: (s) => switch (s) {
                      SupplierStatus.SUPPLIER_STATUS_ACTIVE => (
                        'Active',
                        Colors.green,
                        null,
                      ),
                      SupplierStatus.SUPPLIER_STATUS_SUSPENDED => (
                        'Suspended',
                        Colors.orange,
                        null,
                      ),
                      SupplierStatus.SUPPLIER_STATUS_INACTIVE => (
                        'Inactive',
                        Colors.grey,
                        null,
                      ),
                      _ => ('Unknown', Colors.grey, null),
                    },
                  ),
                  SupplierRatingBadge(rating: supplier.rating),
                ],
              ),
              const SizedBox(height: 20),
              _DetailRow(label: 'Currency', value: supplier.currency),
              _DetailRow(
                label: 'Payment Terms',
                value: '${supplier.paymentTermsDays} days',
              ),
              _DetailRow(
                label: 'Lead Time',
                value: '${supplier.leadTimeDays} days',
              ),
              if (supplier.notes.isNotEmpty)
                _DetailRow(label: 'Notes', value: supplier.notes),
              const SizedBox(height: 24),
              _SupplierItemsSection(supplier: supplier),
            ],
          ),
        ),
      ),
    );
  }
}

/// Lists the items supplied by [supplier] with add/edit actions.
class _SupplierItemsSection extends ConsumerWidget {
  const _SupplierItemsSection({required this.supplier});

  final Supplier supplier;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final asyncItems = ref.watch(supplierItemPagesProvider(supplier.id));

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            Icon(
              Icons.inventory_2_outlined,
              size: 22,
              color: theme.colorScheme.primary,
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                'Supplied Items',
                style: theme.textTheme.titleMedium?.copyWith(
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            PermissionGuard(
              permissions: const {'supplier_manage'},
              child: TextButton.icon(
                key: const Key('supplier_add_item'),
                onPressed: () => showSupplierItemForm(
                  context: context,
                  ref: ref,
                  supplierId: supplier.id,
                  currency: supplier.currency,
                ),
                icon: const Icon(Icons.add, size: 18),
                label: const Text('Add Item'),
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        asyncItems.when(
          loading: () => const Padding(
            padding: EdgeInsets.symmetric(vertical: 16),
            child: Center(child: CircularProgressIndicator()),
          ),
          error: (error, _) => Text(
            friendlyError(error),
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.error,
            ),
          ),
          data: (list) {
            if (list.items.isEmpty) {
              return Text(
                'No items yet',
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              );
            }
            return Column(
              children: [
                for (final item in list.items)
                  _SupplierItemTile(item: item, supplier: supplier),
                LoadMoreFooter(
                  list: list,
                  onLoadMore: () => ref
                      .read(supplierItemPagesProvider(supplier.id).notifier)
                      .loadMore(),
                ),
              ],
            );
          },
        ),
      ],
    );
  }
}

class _SupplierItemTile extends ConsumerWidget {
  const _SupplierItemTile({required this.item, required this.supplier});

  final SupplierItem item;
  final Supplier supplier;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final theme = Theme.of(context);
    final id = suppliedId(
      item.supplyKind,
      inventoryItemId: item.inventoryItemId,
      productVariantId: item.productVariantId,
    );
    final discontinued =
        item.status == SupplierItemStatus.SUPPLIER_ITEM_STATUS_DISCONTINUED;
    return Card(
      elevation: 0,
      margin: const EdgeInsets.only(bottom: 8),
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(12),
        side: BorderSide(color: theme.colorScheme.outlineVariant),
      ),
      child: ListTile(
        title: Text(
          item.supplierSku.isNotEmpty ? item.supplierSku : id,
          style: theme.textTheme.titleSmall?.copyWith(
            fontWeight: FontWeight.w600,
          ),
        ),
        subtitle: Text(
          [
            supplyKindLabel(item.supplyKind),
            id,
            if (discontinued) 'Discontinued',
          ].join(' · '),
          style: theme.textTheme.bodySmall?.copyWith(
            color: theme.colorScheme.onSurfaceVariant,
          ),
        ),
        trailing: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            if (item.hasUnitPrice()) AmountDisplay(amount: item.unitPrice),
            PermissionGuard(
              permissions: const {'supplier_manage'},
              child: IconButton(
                icon: const Icon(Icons.edit_outlined, size: 20),
                tooltip: 'Edit item',
                onPressed: () => showSupplierItemForm(
                  context: context,
                  ref: ref,
                  supplierId: supplier.id,
                  currency: supplier.currency,
                  existing: item,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _DetailRow extends StatelessWidget {
  const _DetailRow({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 110,
            child: Text(
              label,
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          Expanded(
            child: Text(
              value,
              style: theme.textTheme.bodySmall?.copyWith(
                fontWeight: FontWeight.w500,
              ),
            ),
          ),
        ],
      ),
    );
  }
}
