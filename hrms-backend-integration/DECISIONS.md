# Leave management decisions

## Sandwich policy

`ApplySandwichPolicy` counts calendar days inclusively between the requested start and end dates when the interval contains at least one working day. Weekends and holidays inside that interval count as leave days. A span containing only weekends or holidays is rejected because it has no working leave day. Half-day requests override the interval count to 0.5.

## Balance reservation

Applying a request increments `leave_balances.pending` inside the same transaction that creates the request and its `DEDUCTION` audit record. The request does not reduce `allocated` at application time. This reserves availability immediately and prevents concurrent requests from overspending; cancellation or rejection releases the reservation, and approval moves it from pending to used.

## Year-end schedule and reset

The server registers `55 23 31 12 *` with robfig/cron. The job uses the server's local timezone. For current-year balances, CL and SL allocated, carry-forward, used, and pending values are reset to zero. EL available balance is capped at 20 by reducing allocated as needed. Each affected balance gets a `YEAR_END_RESET` policy log entry. The operation runs in one transaction and is also available to HR/Admin through `POST /leave/admin/year-end`.

## EL over five days

Earned leave requests longer than five days require both reporting-manager and HR approval. The manager approval leaves the request pending for HR; final approval marks it approved. Other leave requests follow the normal approval path. The approval inbox and decision routes are `GET /approvals/leaves/:level` and `POST /approvals/leaves/:level/:id/:decision`.

# Expense workflow decisions

## Two-step claim approval

Claims and advances require the employee's assigned reporting manager to approve first. RM approval leaves the overall item pending and routes it to Finance. A Finance team member can approve only after RM approval; Finance approval advances the claim or advance to approved. Either reviewer can reject. Payment is available only after Finance approval and only once.

## Advance settlement

Settlement links an employee-owned expense claim to an advance and sums the linked claim's INR base amounts. The advance becomes `SETTLED` when the cumulative settled amount meets its approved INR amount, and `PARTIALLY_SETTLED` while a balance remains. The overdue job runs daily at 08:00, selects approved advances past their deadline with an outstanding balance, and notifies the employee and their reporting manager.

## Multiple currencies

Expenses store the original currency and amount alongside an exchange rate to INR. PostgreSQL's generated `amount_inr` column stores `ROUND(amount_original * exchange_rate, 2)` and is the INR amount used by reporting and settlement. The existing `amount_base` generated column remains for compatibility. INR expenses default to currency `INR` and rate `1.0`; supported request currencies are INR, USD, EUR, and GBP.

## Receipt upload timing

Receipt upload is authenticated but can happen before an expense item or claim exists. The client uploads the receipt first, receives the stored URL, then includes that URL as `receipt_url` when creating the draft expense. This keeps file transfer independent from expense submission while ensuring the upload is associated with the authenticated employee.
