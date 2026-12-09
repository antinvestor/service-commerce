/// Order management UI library for Antinvestor.
///
/// Provides embeddable screens and widgets for cart, checkout,
/// orders, and fulfilment workflows.
library;

// Routing
export 'src/routing/order_route_module.dart';

// Screens
export 'src/screens/order_list_screen.dart';
export 'src/screens/order_detail_screen.dart';
export 'src/screens/checkout_flow_screen.dart';
export 'src/screens/fulfilment_screen.dart';
export 'src/screens/order_events_screen.dart';
export 'src/screens/layaway_plans_screen.dart';

// Widgets
export 'src/widgets/order_card.dart';
export 'src/widgets/order_status_badge.dart';
export 'src/widgets/payment_status_badge.dart';
export 'src/widgets/fulfilment_status_badge.dart';
export 'src/widgets/order_line_tile.dart';
export 'src/widgets/cart_summary_card.dart';
export 'src/widgets/checkout_button.dart';
export 'src/widgets/order_payment_panel.dart';
export 'src/widgets/order_payment_dialogs.dart';
export 'src/widgets/order_refunds.dart';
export 'src/widgets/order_event_timeline.dart';
export 'src/widgets/fulfilment_panel.dart';
export 'src/widgets/layaway_chip.dart';
export 'src/widgets/layaway_plan_card.dart';

// Utilities
export 'src/utils/instalments.dart' show InstalmentRules, paymentPolicySummary;
export 'src/utils/layaway.dart';

// Providers
export 'src/providers/order_transport_provider.dart';
export 'src/providers/order_providers.dart';
export 'src/providers/layaway_providers.dart';
