# TODO

## Next live run on macOS

- Run a guarded eight-minute session with timing stats. Extend only the test harness deadline so the normal five-minute Auto Clicker check can run. Stop input on focus loss. Allow hero purchases with gold, free quests and earned rewards. Block resets, ruby and soul spending, mercenary recovery and relic changes.
- Start with a fresh export. Handle pending mercenary updates, return to Heroes and check that leveling resumes without another full sweep. If the bot loses a boss fight, check what changed in damage or active skills before the next attempt.
- After the periodic check, verify the Auto Clickers on the monster and Buy Available Upgrades. Confirm that leveling continues without duplicate placements. Compare the final zone, hero level and balances with the starting state. Keep logs and relevant frames locally.

## Performance

- Use the Windows `-stats` summary from a slow run to separate real capture, OCR execution and wait, fish and purchase response, and queue latency. Include resolution and any non-default fish interval or OCR timeout. Address the dominant measured delay.

## Hero roster completion

- Recognize Ace Scout Dorothy without a successor once a bottom-of-list x1 frame shows her name, level, enabled LVL UP, scrollbar and upgrade footer. The footer alone also appears for earlier heroes.

## Mercenaries

- When a recruit with extra lives dies, capture the chooser and verify the free confirmation and updated roster before enabling the action. Declining leads to paid revival.

## Budgeted Timelapse and Quick Ascension

- Verify Windows shop dialog layouts and prices before allowing paid input on that platform.
- Verify Windows ledger durability across filesystem or power loss before enabling positive ruby allowances. Process termination alone cannot establish this.
- After native payment verification, connect the shared ledger to one-shot shop submission through the existing navigation and input queue. Require an explicit finite allowance, reconcile a fresh post-purchase export and never replay an uncertain debit.
- Use the next Hybrid preparation step for an affordable Timelapse once native payment is verified. Apply hero levels and upgrades, missing summons, worthwhile gild transfers and the recalculated Ancient batch through the existing controllers. Reconcile each changed roster or debit from a fresh save before continuing.
- Use an intended Steam Timelapse with a `distinctPartial` forecast to check Nogardnit. Keep that free count unchanged and compare the receipt with the matching Player log and adjacent exports.
- Before any live Ancient batch after Quick Ascension, verify that a fresh export still matches the credited run and balance.

## Windowed platform support

- Check HUD, dialogs, clicks, drags and F8 on Windows per-monitor DPI. Verify secondary displays with native window and capture dimensions plus cursor readback.
- Verify Windows Graphics Capture at negative monitor origins and different DPI settings. Check the first frame after input and F8 cancellation during a live game.
