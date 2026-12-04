# Money documents and the chart of accounts

How commerce's orders get their invoice, receipts and credit notes, and
how commerce's end-of-day ledger posting fits the payment core's chart, so
every money movement is booked exactly once.

It builds on two service-payment documents:
`docs/invoicing-and-receipts.md` (§8 Commerce, §10 owner decisions) and
`docs/ledger-money-movement.md` (the ledger audit, §1 conventions, §3
commerce).

## 1. Money documents come from billing

Billing (service-payment `apps/billing`) issues every document in the
seller's partition. Commerce keeps none of its own and never calls a
message a receipt.

| Order event | Billing call | Key (idempotency) |
|-------------|--------------|-------------------|
| Order created (buyer, storefront or back-office) | `CreateInvoice`: `source_type = "commerce.order"`, `source_ref = "order:<order id>"`, one line per order line (SKU as `item_ref`, name, quantity, unit price), no tax, `payment_terms_days` = the order policy's `balance_due_days` when instalments are allowed, else 0, `allow_part_payment` = instalments allowed, `issue = true`, `deliver = false` | `(source_type, source_ref)` per partition |
| Checkout payment applied (each instalment) | `RecordPayment(kind = PAYMENT, checkout_session_ref)`; billing verifies the session is completed and its `order_ref` is the invoice's `source_ref` | the payment (prompt / session) |
| Staff-recorded payment (`RecordOrderPayment`) | `RecordPayment(kind = RECORDED, reference, amount, paid_at)` | `(invoice, reference)` |
| Sale refund confirmed (by the payment service, or paid back by staff) | `IssueCreditNote(reason = REFUND, amount, reference = the refund's reference, receipt_id and prompt_id of the latest receipted payment)` | `(invoice, reference)` |
| Order cancelled with an unpaid part | `IssueCreditNote(reason = CANCELLATION, amount = total - paid, reference = "commerce-cancel:<order id>")` | `(invoice, reference)` |
| Layaway order placed | `CreateInvoice` as above plus `layaway` (`LayawayTerms`: frequency, instalments, deposit, flexible, `deposit_window_hours` = the order's payment window plus the checkout session), **synchronously**, before the order is stored (§1.1) | `(source_type, source_ref)`; a retry with other terms is refused |
| Layaway plan read (before each instalment checkout, after each payment, after a cancel, and by `ReconcilePayments` for open plans) | `GetInvoice` | — |
| Layaway order cancelled (buyer or staff) | `CancelLayaway(initiator = CUSTOMER or MERCHANT, reason)`; never `IssueCreditNote(CANCELLATION)`: billing credits the plan's unpaid part itself | the invoice |
| Layaway deposits paid back after a cancel or forfeit | `IssueCreditNote(reason = REFUND)` for the refund of `paid - fee`, as for a sale refund | `(invoice, reference)` |
| Layaway preview | `GetLayawayPolicy` and `QuoteLayaway`, in the seller's partition | — |

`source_ref` is the order ref commerce's checkout sessions already carry
(`order:<id>`), because billing matches a session to an invoice by it.

Money an order did not owe at all (a payment landing on a cancelled order)
is refunded in full and is neither receipted nor credited. A payment that
goes past the total is receipted (billing flags the invoice overpaid); the
refund of the excess has no credit note.

**Never blocking the order.** Billing is called in the seller's tenancy
right after the change, but an order flow never waits on it or fails
because of it. Every change billing must hear about (creation, a payment,
a confirmed refund, a cancellation) sets `orders.billing_dirty` in the
same transaction. A successful sync clears it only if the order's version
did not move meanwhile. A failure that may pass (unavailable, timeout,
permission) keeps the order dirty with an exponential backoff (1 minute
doubling to 6 hours); `ReconcilePayments` sends what is due. A refusal
about the request itself (invalid, not found, wrong state) is recorded in
`orders.billing_error`, logged as an error and retried when the order
changes again. A failed precondition (for example, an issuer not set up
yet) is also retried once a day, up to 30 attempts on the order, so a seller
who sets billing up later is synced without anyone touching the order. Orders placed before billing was configured are never
synced (`orders.billing_sync`).

### 1.1 Layaway orders

A layaway order is sold on a billing plan (service-payment
`docs/layaway.md` §7):

- **Placing it waits on billing.** This is the one exception to the rule
  above. The order's id is fixed first, billing creates the invoice and
  plan, and only then is the order stored and its stock reserved. If
  billing is down, or refuses the plan, the order is refused ("Layaway is
  unavailable right now, try again or pay in full") and nothing is held.
  If storing the order then fails (a stock race), the plan's deposit is
  never paid and billing voids it when the deposit window ends.
- **Commerce keeps a copy of the plan** on the order (status, next due
  date and minimum, balance, paid, fee, refund due, refunded, grace end,
  and the schedule as `jsonb`), refreshed from `GetInvoice` after each
  payment, after a cancel, and by `ReconcilePayments` (an open plan at
  most once an hour). A plan commerce saw completed or ended never goes
  back to running.
- **Instalments** go through variable-amount checkout sessions bounded by
  the plan's next minimum and balance, with the plan card
  (`InstalmentProgress`). Settlement is `RecordPayment(checkout_session_ref)`
  as for any payment.
- **Billing owns the timing.** Commerce's own overdue sweep skips layaway
  orders; reminders, missed instalments and ended plans reach the buyer
  through commerce's messages (`layaway_reminder`, `layaway_missed`,
  `layaway_ended`), driven by the plan state `ReconcilePayments` reads,
  since commerce's invoices are created with `deliver = false`.
- **A plan billing ended** (cancelled or forfeited): commerce restocks,
  cancels the order, keeps the fee and pays `paid - fee` back with its
  payout; billing gets the REFUND credit note once the payout is
  confirmed. A deposit never paid lapses through the order's payment
  window like any unpaid order.

**Messages.** `placed_buyer` links the hosted invoice (`invoice_url`);
`paid_buyer` and `instalment_buyer` link the hosted receipt of the payment
(`receipt_url`). A link billing has not issued yet is left out of the
message. For a layaway order these three also carry the plan's progress
line ("KES 6,000 of 12,000 paid · next KES 3,000 due 18 Dec") and the
schedule link (the hosted invoice).

## 2. One chart of accounts

Before this change the cash a shop collected through checkout was counted
twice: the payment core booked it on receipt (DR `operator` / CR
`suspense` in the seller's partition), and commerce's end of day booked it
again as an asset of its own (DR `receivable` / CR `sales`). Suspense was
never relieved.

Now commerce's end-of-day posting matches checkout money to its sales by
relieving the core's suspense account. Accounts:

| Account | Owner | Id |
|---------|-------|----|
| Operator (asset: money a provider holds for the partition) | payment core | `<partition>-operator-<ccy>` in `<partition>-pay_assets` |
| Suspense (liability: money received, not yet matched) | payment core | `<partition>-suspense-<ccy>` in `<partition>-pay_liabilities` |
| Receivable (asset: money the shop took itself) | commerce | `commerce-receivable-acct-<shop>` |
| Sales (income) | commerce | `commerce-sales-acct-<shop>` |

`pkg/paymentchart` derives the core's ids exactly as service-payment's
`pkg/ledgerchart` does (pinned by tests). All of commerce's ledger calls
now run in the shop's own tenancy, so a seller's postings, books and the
core's accounts live in one partition and its trial balance balances.

### Who posts what

| Money movement | Poster | Entries | Transaction id |
|----------------|--------|---------|----------------|
| Buyer pays through checkout | payment core | DR operator / CR suspense | `ledgerchart.TransactionID(partition, "<prompt id>/deposit-step1")` |
| The day's checkout sales matched | commerce, end of day | DR suspense / CR sales | `commerce-eod-<shop>-<day>` |
| Shop records cash or a transfer it took | commerce, end of day | DR receivable / CR sales | same day transaction |
| Sale refund paid out through the payment service (`PaymentService.Send`) | commerce, end of day | DR sales / CR suspense | same day transaction |
| ... the payout itself | payment core | DR suspense / CR operator | **not posted yet** (follow-up 2) |
| Sale refund staff paid back themselves | commerce, end of day | DR sales / CR receivable | same day transaction |
| Provider refund or chargeback of a checkout payment | payment core | DR suspense / CR operator | `<payment id>/refund/<refund id>` |
| Excess payment and its refund | payment core only | receipt CR suspense, payout DR suspense | as above |
| Invoice, receipt, credit note | nobody | billing never posts; a receipt stores the core's deposit id | — |
| **Layaway:** buyer pays an instalment through checkout | payment core only | DR operator / CR suspense (a deposit held, not a sale) | as above; commerce posts nothing |
| **Layaway:** shop records an instalment it took (cash) | commerce, end of day | DR receivable / CR suspense | same day transaction |
| **Layaway:** plan paid in full that day | commerce, end of day | DR suspense / CR sales for **the whole order** | same day transaction |
| **Layaway:** plan cancelled or forfeited, the fee kept | commerce, end of day | DR suspense / CR sales for the fee only | same day transaction |
| **Layaway:** deposits paid back through the payment service | payment core only (#390 payout posting) | DR suspense / CR `clr_<provider>`; **not** the sale-refund leg, since nothing was a sale | `<payment id>/payout` |
| **Layaway:** deposits staff paid back themselves | commerce, end of day | DR suspense / CR receivable | same day transaction |

The day transaction holds one entry per account, its net for the day, so
a day can be, for example, DR suspense 31.50, DR receivable 10.50, CR
sales 42.00. A day whose accounts all net to zero is recorded as skipped.
`ledger_postings` keeps the day's `suspense_nanos` and `receivable_nanos`
beside sales and refunds, and `deposits_nanos`, the day's movement in
layaway deposits held (paid towards plans, less what became sales or went
back to buyers).

**Only layaway orders defer** (decision D3 of the layaway design): regular
instalment orders keep booking each instalment as a sale the day it is
paid. A layaway payment is flagged `held_deposit`; the day a plan
completes, or ends with a fee, the order is claimed once
(`orders.layaway_ledger_txn`) for its recognised amount
(`layaway_recognise_nanos`). A layaway refund is flagged `held_deposit`,
not `reverses_sale`. A forfeited plan with a fee, paid back by payout,
leaves sales at the fee and suspense at zero once the core's deposit and
payout postings are counted (pinned by a test).

Once shops have tax settings, the day's credit splits into CR sales (net
of tax) and CR `<partition>-vat_pay-<ccy>`; nothing is taxed today.

### Owner decision 10.1

Decision 10.1 says the payment core / ledger side moves a paid invoice's
money from suspense to revenue and VAT payable. For commerce orders that
move is the end-of-day DR suspense / CR sales above. Decided
(2026-12-04): commerce keeps this posting, and the core's 10.1 posting
skips invoices with `source_type = "commerce.order"` (follow-up 1), so
there is one posting per movement. The alternative, the core
posting every invoice and commerce dropping its suspense leg, would lose
commerce's per-shop sales and its daily netting of instalments, recorded
payments and refunds, so this design keeps the match in commerce.

## 3. Follow-ups in service-payment

1. **10.1 posting skips commerce orders.** When the core implements the
   suspense to revenue / VAT payable move on `invoice.paid`, it must not
   post for `source_type = "commerce.order"`, or suspense is relieved
   twice.
2. **Post payouts (audit flow g).** Commerce pays refunds out with
   `PaymentService.Send`. The core must post DR suspense / CR operator on
   the payout's success (keyed `<payment id>/payout`); until then each
   such refund leaves a credit in suspense.
3. **Billing delivery honours `deliver = false`.** service-payment #383
   delivers every receipt and credit note. Commerce sets `deliver = false`
   and links the documents in its own messages, so the buyer would hear
   twice. Receipts and credit notes of an invoice created with
   `deliver = false` should not be delivered.
4. **Walk-in customers.** `CreateInvoice` needs a profile or contact. A
   back-office cash sale with neither is refused and recorded on the order.
5. **Refunds of overpayments.** A credit note cannot exceed the invoice,
   so the refund of an excess payment has no document.
6. **Credit notes for payouts.** Commerce sends no `refund_id`: billing
   would derive the provider-refund ledger id, which a payout never has.
   Once payouts are posted, billing needs their ledger id convention.
7. **Rounding.** Billing rounds to each currency's ISO exponent (UGX has
   none); commerce prices in cents. A price with cents in a zero-decimal
   currency would make billing's total differ from the order's.

Still open from the ledger audit §3 (not changed here): a day mixing
currencies fails, and `AlreadyExists` on the day transaction is taken as
posted.

**Deployment note.** Shop books created before this change by a run whose
tenancy was not the shop's partition are invisible from the shop's
partition; such a shop's day then fails with an account-not-found error
until an operator moves the book to the seller's partition.
