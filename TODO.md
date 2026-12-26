# TODO

## Progression and Outsiders

- Skip damage OCR when the current tab hides DPS. With progression off, switching from Heroes to Outsiders reads the Transcension header as `eeeee` and delays the next progression check by 30 seconds. Keep zone and mode detection available and resume damage reads on Heroes.
- Retry the Ancient Souls wallet crop at 2x when the native label is ambiguous. On a 3408x1917 viewport, `0 Ancient Souls` reads as `O Ancient Souls`, blocking the Outsiders report. Cover `outsiders-top.png` and `outsiders-bottom.png` at that width. Keep ambiguous values ineligible for FEED.

## Performance

- Use the Windows `-stats` summary from a slow run to separate real capture, OCR execution and wait, fish and purchase response, and queue latency. Include resolution and any non-default fish interval or OCR timeout. Address the dominant measured delay.

## Hero roster completion

- Recognize Ace Scout Dorothy without a successor once a bottom-of-list x1 frame shows her name, level, enabled LVL UP, scrollbar and upgrade footer. The footer alone also appears for earlier heroes.

## Ancient purchase pricing

- Verify installed-game Juggernaut and Solomon bulk costs and Chor'gorloth rounding with one isolated multi-level purchase per pair of local exports. Use whole levels, balances and investment totals below 1e15. Set `ANCIENT_BEFORE` and `ANCIENT_AFTER` and run `go test ./internal/ancientcalc -run '^TestLocalAncientBulkPrice$' -count=1 -v`. Correct budgets if the observed debit exceeds the guard.

## Mercenaries

- Retry an unrecognized roster button on its own row before rejecting the panel. At 3408x1917, batch OCR reads the last Collect button in `mercenary-dead.png` as `Coliect`. The isolated crop reads correctly. Preserve both Collect targets, the dead row and the running timer.
- Resolve ambiguous rank and bonus recognition on a native 640x360 dead card when a legible original is available. Keep unknown traits ineligible for revival or burial.
- Implement the extra-life chooser after obtaining the actual controls.
- Calibrate the recruitment icon on real running and completed rows. Check the vacancy footer at the top of the list and the new roster after Collect, including any intervening dialog. Current tests use the offer icon on modeled rows.

## Budgeted Timelapse and Quick Ascension

- For an intended purchase of each kind, establish whether a priced button charges immediately or opens a separate confirmation. Capture any confirmation, cancellation and result. Use `timelapse-plan -save ... -screenshot ... -after-save ...` with adjacent exports to verify the ruby debit and actual gains before enabling paid input. Pass `-timelapse-hours` for the duration chooser. Reserve the budget before the first possible debit.
- Verify Windows ledger locking and replacement after an interrupted write on Windows. Keep positive allowances disabled there until durability is demonstrated.
- After native payment verification, connect the shared ledger to one-shot shop submission through the existing navigation and input queue. Require an explicit finite allowance, reconcile a fresh post-purchase export and never replay an uncertain debit.
- Extend the gild comparison to unsupported hero stages and remaining equipped relic effects before acting on partial estimates. For an affordable Timelapse, apply the selected hero, upgrade and Hybrid preparation, including missing Ancient summons. Verify whether Timelapse applies the Nogardnit multiplier observed during online idle play, including partially assigned clicker pools. Hold the free Auto Clicker through a real purchase and release it only on verified cancellation or completion.
- Validate the Quick Ascension estimate on Steam build 1.0e12-5684 against additional shop offers before extending the 1.0e12-6144 model. Verify the offer, debit, soul gain and unchanged run before applying the refreshed Ancient plan. Resume ordinary play when an offer is unavailable or uneconomic.

## Windowed platform support

- Bound macOS capture waits in `shot`, `click` and `run`. A `click -windowed` process waited over 40 seconds in RobotGo's `copyMMBitmapFromDisplayInRect` during a focus change. Verify a stalled capture times out without dispatching a late click and that cancellation still stops the run.
- Check HUD, dialogs, clicks, drags and F8 on Windows per-monitor DPI. Verify secondary displays with native window and capture dimensions plus cursor readback.
