# TODO

## Performance

- Use the Windows `-stats` summary from a slow run to separate real capture, OCR execution and wait, fish and purchase response, and queue latency. Include resolution and any non-default fish interval or OCR timeout. Address the dominant measured delay.

## Hero roster completion

- Recognize Ace Scout Dorothy without a successor once a bottom-of-list x1 frame shows her name, level, enabled LVL UP, scrollbar and upgrade footer. The footer alone also appears for earlier heroes.

## Ancients

- Improve title recognition on small panels with a native 640x360 frame showing Hecatoncheir or Morgulis. Both names lose letters on reduced captures. Keep the saved-name match mandatory before a purchase.
- Verify installed-game Juggernaut and Solomon bulk costs and Chor'gorloth rounding with one isolated multi-level purchase per pair of local exports. Use whole levels, balances and investment totals below 1e15. Set `ANCIENT_BEFORE` and `ANCIENT_AFTER` and run `go test ./internal/ancientcalc -run '^TestLocalAncientBulkPrice$' -count=1 -v`. Correct budgets if the observed debit exceeds the guard.

## Mercenaries

- Resolve ambiguous rank and bonus recognition on a native 640x360 dead card when a legible original is available. Keep unknown traits ineligible for revival or burial.
- Implement the extra-life chooser after obtaining the actual controls.
- Calibrate the recruitment icon on real running and completed rows. Check the vacancy footer at the top of the list and the new roster after Collect, including any intervening dialog. Current tests use the offer icon on modeled rows.

## Budgeted Timelapse and Quick Ascension

- For an intended purchase of each kind, establish whether a priced button charges immediately or opens a separate confirmation. Capture any confirmation, cancellation and result. Use `timelapse-plan -save ... -screenshot ... -after-save ...` with adjacent exports to verify the ruby debit and actual gains before enabling paid input. Pass `-timelapse-hours` for the duration chooser. Reserve the budget before the first possible debit.
- Verify Windows ledger locking and replacement after an interrupted write on Windows. Keep positive allowances disabled there until durability is demonstrated.
- After native payment verification, connect the shared ledger to one-shot shop submission through the existing navigation and input queue. Require an explicit finite allowance, reconcile a fresh post-purchase export and never replay an uncertain debit.
- Use the next Hybrid preparation step for an affordable Timelapse once native payment is verified. Apply hero levels and upgrades, missing summons, worthwhile gild transfers and the recalculated Ancient batch through the existing controllers. Reconcile each changed roster or debit from a fresh save before continuing.
- On an intended Timelapse, capture adjacent exports, the duration chooser and the native result. Use `nogardnitPreview` to identify a gain that differs from the no-bonus case and, for partially free clickers, from the all-free case. Compare it with `outcome.nogardnit` and keep the free clickers reserved until cancellation or completion is verified.
- Validate the Quick Ascension estimate on Steam build 1.0e12-5684 against additional shop offers before extending the 1.0e12-6144 model. Verify the offer, debit, soul gain and unchanged run before applying the refreshed Ancient plan. Resume ordinary play when an offer is unavailable or uneconomic.

## Windowed platform support

- Check HUD, dialogs, clicks, drags and F8 on Windows per-monitor DPI. Verify secondary displays with native window and capture dimensions plus cursor readback.
- Verify Windows Graphics Capture at negative monitor origins and different DPI settings. Check the first frame after input and F8 cancellation during a live game.
