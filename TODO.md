# TODO

## Performance

- Use the Windows `-stats` summary from a slow run to separate real capture, OCR execution and wait, fish and purchase response, and queue latency. Include resolution and any non-default fish interval or OCR timeout. Address the dominant measured delay.

## Hero roster completion

- Recognize Ace Scout Dorothy without a successor once a bottom-of-list x1 frame shows her name, level, enabled LVL UP, scrollbar and upgrade footer. The footer alone also appears for earlier heroes.

## Ancient purchase pricing

- Verify installed-game Juggernaut and Solomon bulk costs and Chor'gorloth rounding with one isolated multi-level purchase per pair of local exports. Use whole levels, balances and investment totals below 1e15. Set `ANCIENT_BEFORE` and `ANCIENT_AFTER` and run `go test ./internal/ancientcalc -run '^TestLocalAncientBulkPrice$' -count=1 -v`. Correct budgets if the observed debit exceeds the guard.

## Mercenaries

- Resolve ambiguous rank and bonus recognition on a native 640x360 dead card when a legible original is available. Keep unknown traits ineligible for revival or burial.
- Implement the extra-life chooser after obtaining the actual controls.
- Calibrate the recruitment icon on real running and completed rows. Check the vacancy footer at the top of the list and the new roster after Collect, including any intervening dialog. Current tests use the offer icon on modeled rows.

## Budgeted Timelapse and Quick Ascension

- Capture Ruby Shop entry, offer details, confirmation, cancellation and result for each action. Compare the projected Timelapse gain and Quick Ascension reward with actual outcomes and paired exports before enabling paid input.
- Verify Windows ledger locking and replacement after an interrupted write on Windows. Keep positive allowances disabled there until durability is demonstrated.
- Connect the shared ledger to fresh save identities and verified reset receipts. Use the existing navigation and input queue, one-shot submission and a post-purchase export. Never replay an uncertain debit. Require an explicit finite allowance for paid acceptance.
- For Timelapse, compare the gain with and without the gild transfer cost. Apply the forecast-selected hero, upgrade and Hybrid preparation, including missing Ancient summons. Verify Nogardnit and the free Auto Clicker reservation on a shared frame, then release the reservation on verified cancellation or completion.
- For Quick Ascension, verify the offer, debit, soul gain and unchanged run before applying the refreshed Ancient plan. Resume ordinary play when an offer is unavailable or uneconomic.

## Windowed platform support

- Calibrate HUD, dialogs, click and drag coordinates and F8 on Windows per-monitor DPI and macOS Retina, including a secondary display. Use native window and capture dimensions plus cursor readback.
