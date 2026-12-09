import 'package:antinvestor_api_commerce/antinvestor_api_commerce.dart';
import 'package:antinvestor_ui_orders/src/utils/instalments.dart';
import 'package:fixnum/fixnum.dart';

Money kes(int units) => Money(currencyCode: 'KES', units: Int64(units));

Timestamp utc(int year, int month, int day) =>
    Timestamp.fromDateTime(DateTime.utc(year, month, day, 10));

OrderLayawayEntry entry(int n, int day, LayawayEntryStatus status) =>
    OrderLayawayEntry(
      number: n,
      dueAt: utc(2026, 12, day),
      amount: kes(3000),
      cumulative: kes(3000 * n),
      status: status,
    );

/// The spec's worked plan after its second payment: KES 12,000 weekly in 4
/// payments, KES 6,000 paid, next KES 3,000 due 18 Dec.
Order workedOrder({
  String id = 'ord-7',
  LayawayStatus status = LayawayStatus.LAYAWAY_STATUS_ACTIVE,
}) => Order(
  id: id,
  orderNumber: 'ORD-000007',
  profileId: '',
  status: OrderStatus.ORDER_STATUS_CONFIRMED,
  paymentStatus: PaymentStatus.PAYMENT_STATUS_PARTIALLY_PAID,
  total: kes(12000),
  amountPaid: kes(6000),
  balance: kes(6000),
  lines: [
    OrderLine(nameSnapshot: 'Three-seat sofa', quantity: Int64(1)),
    OrderLine(nameSnapshot: 'Cushion', quantity: Int64(2)),
  ],
  layaway: OrderLayaway(
    status: status,
    frequency: LayawayFrequency.LAYAWAY_FREQUENCY_WEEKLY,
    instalments: 4,
    instalmentsPaid: 2,
    paid: kes(6000),
    balance: kes(6000),
    total: kes(12000),
    deposit: kes(3000),
    nextMinimum: kes(3000),
    nextDueAt: utc(2026, 12, 18),
    reservedUntil: utc(2027, 1, 1),
    paidPercent: 50,
    graceDays: 7,
    customerCanCancel: true,
    invoiceUrl: 'https://pay.example/d/inv_7',
    schedule: [
      entry(1, 4, LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PAID),
      entry(2, 11, LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_PAID),
      entry(3, 18, LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_UPCOMING),
      entry(4, 25, LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_UPCOMING),
    ],
  ),
);

/// The worked plan, overdue on its third payment with grace to 25 Dec.
Order overdueOrder({String id = 'ord-8'}) {
  final order = workedOrder(
    id: id,
    status: LayawayStatus.LAYAWAY_STATUS_OVERDUE,
  );
  order.layaway
    ..graceEndsAt = utc(2026, 12, 25)
    ..schedule[2].status = LayawayEntryStatus.LAYAWAY_ENTRY_STATUS_DUE;
  return order;
}

/// The worked plan cancelled with a 10% fee kept on the KES 6,000 paid.
Order cancelledOrder({bool refunded = false}) {
  final order = workedOrder(status: LayawayStatus.LAYAWAY_STATUS_CANCELLED);
  order.status = OrderStatus.ORDER_STATUS_CANCELLED;
  order.layaway
    ..fee = kes(600)
    ..refundDue = kes(5400)
    ..clearNextDueAt()
    ..clearNextMinimum();
  if (refunded) order.layaway.refunded = kes(5400);
  return order;
}

int minor(Money m) => moneyToMinor(m);
