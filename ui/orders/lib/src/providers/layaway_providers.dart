import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:fixnum/fixnum.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'order_transport_provider.dart';

/// The staff "Layaway plans" view's tabs: each is an orders filter.
enum LayawayTab {
  active('Active'),
  dueThisWeek('Due this week'),
  overdue('Overdue'),
  completed('Completed'),
  ended('Cancelled / forfeited'),
  refundPending('Refund pending');

  const LayawayTab(this.label);

  final String label;

  /// The ListOrders request for this tab, as of [now].
  ListOrdersRequest request(String shopId, DateTime now) {
    final req = ListOrdersRequest(shopId: shopId, layawayOnly: true);
    const running = [
      LayawayStatus.LAYAWAY_STATUS_AWAITING_DEPOSIT,
      LayawayStatus.LAYAWAY_STATUS_ACTIVE,
      LayawayStatus.LAYAWAY_STATUS_OVERDUE,
    ];
    switch (this) {
      case LayawayTab.active:
        req.layawayStatuses.addAll(running);
      case LayawayTab.dueThisWeek:
        req.layawayStatuses.addAll(running);
        final due = now.toUtc().add(const Duration(days: 7));
        req.layawayDueBefore = Timestamp(
          seconds: Int64(due.millisecondsSinceEpoch ~/ 1000),
        );
      case LayawayTab.overdue:
        req.layawayStatuses.add(LayawayStatus.LAYAWAY_STATUS_OVERDUE);
      case LayawayTab.completed:
        req.layawayStatuses.add(LayawayStatus.LAYAWAY_STATUS_COMPLETED);
      case LayawayTab.ended:
        req.layawayStatuses.addAll(const [
          LayawayStatus.LAYAWAY_STATUS_CANCELLED,
          LayawayStatus.LAYAWAY_STATUS_FORFEITED,
          LayawayStatus.LAYAWAY_STATUS_LAPSED,
        ]);
      case LayawayTab.refundPending:
        req.layawayRefundPending = true;
    }
    return req;
  }
}

/// The time the "Due this week" tab counts from; overridden in tests.
final layawayClockProvider = Provider<DateTime Function()>(
  (ref) => DateTime.now,
);

/// One loaded window of a layaway tab: its plans so far, the totals over
/// every matching plan and the cursor for the next page.
class LayawayPlansState {
  const LayawayPlansState({
    required this.tab,
    this.orders = const [],
    this.totals,
    this.nextPage = '',
    this.loadingMore = false,
    this.switching = false,
    this.loadMoreError,
  });

  final LayawayTab tab;
  final List<Order> orders;

  /// Totals over every order the tab matches, not just this page.
  final LayawayTotals? totals;
  final String nextPage;
  final bool loadingMore;

  /// Another tab is loading; [orders] still holds the previous one.
  final bool switching;
  final Object? loadMoreError;

  bool get hasMore => nextPage.isNotEmpty;
}

/// A shop's layaway plans, one tab at a time, cursor-paged.
class LayawayPlansController extends AsyncNotifier<LayawayPlansState> {
  LayawayPlansController(this.shopId);

  final String shopId;

  static const pageSize = 50;

  int _generation = 0;

  Future<ListOrdersResponse> _fetch(LayawayTab tab, String page) {
    final req = tab.request(shopId, ref.read(layawayClockProvider)());
    final cursor = PageCursor(limit: pageSize);
    if (page.isNotEmpty) cursor.page = page;
    req.search = SearchRequest(cursor: cursor);
    return ref.read(orderServiceClientProvider).listOrders(req);
  }

  @override
  Future<LayawayPlansState> build() async {
    _generation++;
    return _load(LayawayTab.active);
  }

  Future<LayawayPlansState> _load(LayawayTab tab) async {
    final page = await _fetch(tab, '');
    return LayawayPlansState(
      tab: tab,
      orders: page.orders,
      totals: page.hasLayawayTotals() ? page.layawayTotals : null,
      nextPage: page.nextPage,
    );
  }

  /// Shows [tab] from its first page.
  Future<void> select(LayawayTab tab) async {
    final generation = ++_generation;
    final previous = state.value;
    state = previous == null
        ? const AsyncLoading<LayawayPlansState>()
        : AsyncData(
            LayawayPlansState(
              tab: tab,
              orders: previous.orders,
              totals: previous.totals,
              switching: true,
            ),
          );
    final next = await AsyncValue.guard(() => _load(tab));
    if (generation == _generation) state = next;
  }

  /// Appends the next page, if any; a failure stays on the state.
  Future<void> loadMore() async {
    final current = state.value;
    if (current == null || !current.hasMore || current.loadingMore) return;
    // A tab chosen meanwhile wins over this page.
    final generation = _generation;
    state = AsyncData(
      LayawayPlansState(
        tab: current.tab,
        orders: current.orders,
        totals: current.totals,
        nextPage: current.nextPage,
        loadingMore: true,
      ),
    );
    try {
      final page = await _fetch(current.tab, current.nextPage);
      if (generation != _generation) return;
      state = AsyncData(
        LayawayPlansState(
          tab: current.tab,
          orders: [...current.orders, ...page.orders],
          totals: current.totals,
          nextPage: page.nextPage,
        ),
      );
    } catch (e) {
      if (generation != _generation) return;
      state = AsyncData(
        LayawayPlansState(
          tab: current.tab,
          orders: current.orders,
          totals: current.totals,
          nextPage: current.nextPage,
          loadMoreError: e,
        ),
      );
    }
  }
}

final layawayPlansControllerProvider =
    AsyncNotifierProvider.family<
      LayawayPlansController,
      LayawayPlansState,
      String
    >(LayawayPlansController.new);
