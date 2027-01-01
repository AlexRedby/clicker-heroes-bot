# Clicker Heroes bot

Go bot for a running Clicker Heroes game. A single `run` handles fish and Clickmas bauble collection, hero levels, active skills, progression, earned gild gifts, mercenary quests, Ascension and fresh-save Ancient purchases. `-progression` enables the complete growth and Ascension cycle, including heroes, skills, owned Auto Clickers, earned gifts, useful gild redistribution and fresh-save Ancient purchases. Mercenaries are independently enabled with `-mercenaries`; fish collection is always active and progression assists monster clicks when purchase or navigation work is unavailable. The normal progression loop equips clear Active relic improvements. Progression redistributes gilds when useful and clears the native Ascension Junk Pile blocker. Automatic Transcension and Outsider purchases require the separate `-transcension` option.

## Requirements

- **macOS 14+:** Install Go (`brew install go`), Xcode Command Line Tools (`xcode-select --install`), and OpenCV 4.13 using the [GoCV macOS instructions](https://gocv.io/getting-started/macos/). Grant the app that runs the bot (for example, Terminal) **Accessibility** and **Screen & System Audio Recording** permissions in System Settings > Privacy & Security.
- **64-bit Windows 10 version 2004 or later:** Install Go (`winget install Golang.Go`) and GCC to build RobotGo (`winget install BrechtSanders.WinLibs.POSIX.UCRT`). Make sure the directory containing `gcc.exe` is in `PATH`. Use a desktop session that supports Windows Graphics Capture.

Fish detection uses GoCV 0.43.0 with native OpenCV 4.13. Install OpenCV before building on every platform; see the [GoCV installation guides](https://gocv.io/getting-started/). On macOS or Linux, verify it with `pkg-config --modversion opencv4` (expect 4.13.x). Also check `go version` and `gcc --version`. If screen capture permission is missing on macOS, enable Screen & System Audio Recording for Terminal (or the built app) and restart it. The `click` and `run` modes also require Accessibility permission.

Hero leveling, automatic progression, Ascension and Ancient purchases additionally require the `tesseract` executable with English OCR data in `PATH`. Enable **Always use scientific notation** in the game's settings so gold, prices and damage use the same readable format.

Ancient calculations run inside the Go application. The game data is embedded in the binary; no additional runtime or project-directory files are required for the calculator.

An informational Transcension preview is available in the same executable:

```sh
go run . -mode transcension-plan -save "path/to/fresh-save.txt" -out artifacts/transcension-plan.json
```

It reports estimated Ancient Souls/TP, closed Ascension history, affordable Outsider additions and a separate ideal allocation that may require respec. The active allocation supports fewer than 21000 total AS; higher budgets still get state and reward estimates. Gains, TP and respec behavior need comparison with the installed game's UI. Save history does not establish active-play time or a combat wall, so the preview cannot authorize a reset. It preserves the save and makes no game input; omit `-out` to print JSON. Fresh Ancient plans also include this preview, so `run -export-dir` reports it automatically without another process. Pure calculator tests in `internal/ancientcalc` need Go only; the main executable requires OpenCV.

While `run` is active, manually opening the Outsiders tab prints a read-only report of its AS wallet/reward, displayed TP, sacrificed souls, next-AS threshold and complete visible cards with levels and FEED costs. Costs retain the selected quantity (including MAX). Recognition is calibrated against the 1.0e12-6144 frame and checked at 1280, 1920, 2560 and 3408 pixels wide. Other skins and unreadable fields remain unknown. The report checks the shared frame every five seconds. It skips OCR when the last complete report still matches the panel pixels and the save. Changing tabs or pressing F8 discards the report. Automated Transcension always reads the current panel before acting. This does not click Transcend or FEED, scroll the list, or verify reset/respec behavior.

With `run -save`, `-ancients-save` or a successful `-export-dir` export, the report also shows concrete Outsider additions from the current wallet and a separate conditional plan after the displayed AS reward. It checks visible levels, wallet, TP at display precision and fixed-quantity FEED costs against the save/model; hidden levels still come from the save and MAX pricing remains unverified. State/cost mismatches suppress the plan. A changed reward is reported explicitly and the conditional plan uses the UI reward. These checks do not establish save freshness or authorize spending/reset. Missing prestige metadata remains advisory to ordinary Ancient/relic automation.

The optional `run -progression -transcension -export-dir "path/to/export"` enables the prestige controller through the shared capture, export and input queue. A live combat wall, useful Ancient Soul reward and fresh save are required; historical save timestamps alone cannot trigger a reset. Recognized reset controls and affordable fixed-quantity FEED controls allow input, followed by exact fresh-save receipts. A profile-bound journal preserves unfinished reset/purchase ownership across F8 and restart; uncertain input is reconciled before another purchase. Restoration reuses hero setup, progression and ordinary Ancient allocation. On verified client 6144, restoration uses the recognized Summon All button when the exact client cost fits the exported Hero Souls wallet (184161 souls for an empty roster). The paid input is journaled once, followed by a fresh save proving the debit and new level-1 roster before level allocation. If unaffordable, ordinary earning and Ascension continue. A leftover single-summon offer window is closed through its free X; individual offer selection remains unsupported. Other unsupported summon screens save `artifacts/transcension-summon-*.png` and pause for calibration. Automatic respec is excluded. Fixture checks do not establish installed-game acceptance. Ordinary `-progression` does not enable Transcension. The `Transcension preview: ... informational only` line belongs to the offline calculator; actual runtime decisions and stages use the separate `Transcension:` log prefix. A preview marked `insufficient_evidence` is not a runtime disable switch.

To inspect the same plan offline with an existing Outsiders image:

```sh
go run . -mode transcension-plan -save "save.txt" -screenshot "outsiders.png" -out artifacts/outsiders-plan.json
```

Omitting `-screenshot` preserves the original save-only preview. This image check requires Tesseract, makes no game input and preserves both input files, including their hardlink/symlink aliases.

## Integrated run and game checks

Update the checkout on the computer running the game, then launch:

```powershell
git switch main
git pull --ff-only
go run . -mode run -progression -mercenaries -export-dir "C:\path\to\save-folder" -stats
```

Replace the export folder with the existing folder opened by the game's Save action. The folder is required for `-progression`; there are no separate `-hero-levels`, `-skills`, `-auto-clickers`, `-gilds` or `-ascension` switches. `-mercenaries` remains independent. A plain `run` collects fish; `run -mercenaries` adds quests without hero or reset automation. Keep the game in English, enable **Always use scientific notation**, open Heroes and focus the game before pressing F8. The run has no time limit or startup delay. Progression reads the available/owned pool and uses `C` + click to assign free owned clickers. With multiple clickers it reserves one for Buy Available Upgrades and assigns the others to the monster; a sole clicker goes to the monster. Existing assignments are preserved and no clickers are purchased. Progression assists clicks in the recognized monster area when otherwise idle, including while hero OCR is unavailable. `-x/-y` optionally select a target for continuous bot clicks. Add `-windowed` only for the optional windowed mode.

1. The first F8 with `-progression` acquires a fresh Save export from `-export-dir` before preparing heroes. It skips the hero sweep when the required upgrades are already bought, or goes straight to Buy Available Upgrades when the required levels are sufficient. Missing levels/hires and unsupported hero data use the bounded visual sweep, which levels only HIRE and positively level-locked rows. During uninterrupted setup it enables progression and reuses the initial Ancient plan unless the save shows an open Quick Ascension run. After F8 or an unexpected loss of game focus, it requests a fresh export before starting a pending purchase batch. If this refresh fails, play continues without the batch. A static `-ancients-save` needs a fresh file and a restart in this case. Unavailable Ancient/prestige data does not block hero setup. Owned/free Auto Clicker counts are checked every five minutes after placement; freed clickers and resolved failed attempts are reconsidered, with C held for 200 ms before clicking. A recognized disabled upgrade footer can also receive an owned clicker. A confirmed footer Auto Clicker assignment completes the upgrade pass; a failed assignment falls back to a fresh footer read and ordinary click. A previously confirmed footer clicker skips this pass. An unreadable or covered footer is sought for 10 seconds; a final drag or freshly recognized footer can use a fixed additional two seconds. Normal play and periodic upgrade checks then continue. Empty plans continue on Heroes without opening Ancients. Confirm `save export: fresh initial save ready` on the first startup, `save export: fresh plan ready` after Ascension, and `submitted Ancient ...` for planned purchases. The batch returns to Heroes and continues ordinary automation.
2. Confirm the bot scrolls to the latest hero, logs `leveled hero ...`, collects visible fish, uses skill hotkeys and enables/retries progression. Mercenaries and earned gifts run when their notifications/checks are due. Test F8 pause/resume while the game has focus.
3. On the first run after Transcension, beating boss 130 makes Ascension the immediate priority when a fresh export confirms no Ascensions in the current Transcension and the reward is positive. Zone progress is observed during incomplete hero setup; Ascension interrupts that setup without waiting for all heroes, skills or a combat wall. If the native reset control is still unavailable, it targets Amenhotep level 150 using the shared hero/scroll queue while continuing to earn gold when the target is unaffordable. Later runs require a confirmed combat wall with meaningful soul gain. Ascension checks relic equipment through a fresh export, skips the Relics tab when that validated inventory is empty, otherwise drags clear Active improvements into the four slots and verifies the batch through a new export. On later runs, improved equipment gets another combat attempt before Ascension evaluates its reward dialog. After zone 1 it starts heroes/progression, clicks Buy Available Upgrades, exports and buys Ancients, then continues playing. Free owned Auto Clickers are assigned again after the confirmed reset. If the native Junk Pile blocker appears, the bot salvages its junk once and continues Ascension; equipped relics are untouched.
4. Stop with Ctrl+C and retain the final `pipeline:` counters, relevant action/error logs and `artifacts/*failure*.png`. Native Windows timing and game behavior still need these live checks; passing fixture tests is not native acceptance.

To validate startup, provide full-resolution frames before and after startup hire/skill inputs if an upgrade stays locked, plus logs for the skill sweep and bulk button. To validate Auto Clicker placement, retain the before/after available pool count and a frame showing the monster/footer assignments; keep before/after frames and logs if the Junk Pile salvage or Ascension transition fails. A fresh Save export from that state helps connect IDs, levels and unlocked upgrades to the UI. No extra reset is needed solely for screenshots.

Relic recommendations are also available without game input:

```sh
go run . -mode relics-plan -save "path/to/fresh-save.txt"
```

With `-progression -export-dir`, relic equipment is checked at startup, on the yellow Relics notification and before automatic Ascension. The startup export is reused. Each proposed replacement is evaluated against the complete current outfit and saved Ancient/Outsider levels. Its Active priority is: fewer monsters at the highest reached zone, Primal Boss chance, continuous Lucky Strikes/Golden Clicks, other skill uptime, cooldown reduction, then boss timer, chest chance, hero cost, gold/ruby chances, boss life reduction and damage/gold bonuses. Useful caps include two monsters, guaranteed Primals and skill duration reaching that skill's cooldown. Ties and negligible gains preserve current equipment. Minimum improvements include 0.01 boss-timer seconds, 0.01 percentage points for chance effects and 0.1% for damage/gold multipliers. Each individual move must pass its threshold; hypothetical gains from multiple insignificant swaps do not trigger a batch. This is an explicit priority policy, not an optimal run simulator.

Only candidate tooltips need OCR. The bot drags at most four cards per batch; a fresh export verifies changed equipment before cleanup. Ordinary Junk Pile cleanup runs only when every remaining item is no better than a retained equipped item in every supported Active bonus; exact decimal comparison preserves small real advantages. Tradeoffs are retained and hovered to acknowledge the notification. Unsupported effects, ambiguous identities, changed inventory and unfinished equipment prevent cleanup. The native reader supports six visible junk cards; larger or obscured inventories defer the visit while play continues. Forge Core upgrades and ruby spending are not performed. Advisory modes remain read-only. An owned automatic Ascension may discard the remaining junk through its recognized native warning after equipment preflight; orphan prompts after F8/restart are cancelled.

## Run

From the project directory:

```sh
go mod download
go run . -mode help
go run . -mode shot
go run . -mode click -x 700 -y 400
go run . -mode run
go run . -mode run -mercenaries
go run . -mode run -progression -export-dir "C:\path\to\save-folder"
go run . -mode run -progression -export-dir "C:\path\to\save-folder" -mercenaries -stats
go run . -mode run -progression -export-dir "C:\path\to\save-folder" -duration 10m
go run . -mode run -x 700 -y 400 -interval 100ms -fish-interval 1s -duration 10m
```

The example coordinates are placeholders. Use pixel coordinates from the saved screenshot of the primary display for `-x` and `-y`, including on Retina displays. The bot validates these coordinates and converts screenshot pixels to desktop points on macOS. By default, `shot` saves `artifacts/screenshot.png` and creates the directory if needed. Put other generated test files in `artifacts/` too; Git ignores this directory. You can choose another screenshot path with `-out`. After starting `shot` or `click`, you have 5 seconds (`-delay`) to switch to the game. `run` has no startup countdown; focus the game and press F8 when ready. For `click` or optional monster clicks in `run`, use coordinates inside the monster area.

Use `-windowed` for a visible game window on one display on Windows or macOS. Start with `go run . -mode shot -windowed`, then use `go run . -mode run -windowed -progression -export-dir "C:\path\to\save-folder"`. The screenshot contains only the verified viewport; `-x/-y` in windowed mode use pixels from that crop. After a resize, restart with coordinates from a new viewport screenshot if monster clicks are enabled. Without `-windowed`, coordinates and capture keep their primary-display behavior.

The bot streams the primary display or, with `-windowed`, the selected game window. It uses Windows Graphics Capture with Direct3D 11 on Windows and ScreenCaptureKit on macOS, both inside the bot process. Windows may show its system capture border. Window capture excludes the title bar on Windows. The bot still requires the game in the foreground and checks that the game owns each windowed click target.

The bot reads pixels on demand. After an action changes the interface, it waits for pixels produced after the settling period. If the screen stops changing, the bot requests a fresh sample of the same target. A failed window capture never switches to a desktop screenshot.

Capture requests time out after 3 seconds. F8 and Ctrl+C interrupt a pending wait. `run` discards pending coordinates after an error and waits for a new frame before acting. A late reply cannot reach a new request. If an OS call stays blocked, the bot can open one replacement session. If both calls stall, it waits for either to return before retrying. Capture failure stops `shot` and `click -windowed` without writing a screenshot or clicking.

Windowed detection verifies the HUD inside the client area or a centered/bottom-aligned 16:9 game area. Specific recognized game dialogs can also establish the viewport at startup. Unknown/ambiguous geometry and windows clipped or spanning displays suppress input while observation retries; lost focus can return to the previously recognized game window. Window movement or DPI changes discard queued decisions. macOS requires Screen Recording and Accessibility, plus Input Monitoring for the global F8 hook; Windows requires 64-bit Windows with per-monitor DPI awareness support. Cursor readback is checked before mouse-down. The hosted Windows test checks click and drag delivery to a test window, fresh pixels after input, and pause and resume with F8. Input in the installed game, permissions, physical HDR and mixed-display behavior still need live verification.

During `run -stats`, `context` includes viewport discovery and HUD or dialog recognition. The bot uses that result only for the same frame and checks focus again before acting. On Windows and macOS, `source-age` measures pixel age after those checks. Polls without fresh pixels appear under `stream-idle` and do not count as captures.

`run` starts paused: press **F8** to start, and press F8 again to pause or resume from any window. On some Mac keyboards, press Fn+F8. Pausing blocks new input and invalidates decisions from earlier screenshots. An OCR or detection call already in progress can finish, but its result cannot trigger input after pause/resume. Without `-duration`, it runs until Ctrl+C; a positive `-duration` sets a wall-time limit that also counts while paused. If F8 does not resume the bot, check Accessibility permission for the app running it. Pause before switching away from the game. When native foreground identity is available, input requires the same foreground game process/title observed in the screenshot; if unavailable, the bot reports its visual-context/F8 fallback. This guard does not distinguish windows with identical process/title.

Navigation is shared by all features. Recognized interrupted/manual Settings, quantity, Ascension, junk salvage, quest and Mercenary confirmation dialogs use their close/No controls; unowned tabs return to Heroes when progression needs it. Missed navigation clicks retry at most once per second from fresh frames. Save export retains an acknowledged file baseline across F8 and retries focus restoration if Explorer steals focus again. Unknown or temporarily unavailable frames keep observing without gameplay input. Only recognized game controls are clicked; unsupported dialogs need new recognition evidence. Navigation never confirms purchases, prestige resets or salvage.

`run` checks the same frame for the golden Clickmas bauble and the orange fish at `-fish-interval`. OpenCV matches the bauble's highlights on a scaled copy of the frame. The two targets have separate click cooldowns and wait behind dialogs. When both appear, the bot collects the fish first. After clicking the bauble, it clicks the tree while the event clock is visible, then resumes ordinary play. No monster coordinates are required. After the round and periodically during play, it checks for the green present on the right. It opens the entire earned batch in the Clickmas dialog and closes the reward screen. This uses no rubies.

Fish detection uses the [Clicker Heroes Orange Fish image from StickPNG](https://www.stickpng.com/img/games/clicker-heroes/clicker-heroes-orange-fish), listed there for personal use only. A detected fish stays suppressed through small position changes and isolated missed detections; three consecutive fish-free scans rearm collection. If the fish is still recognized after five seconds, the bot retries the click. Fish clicks use the same 100 ms press and release-settling wait as hero purchases. A known fish has input priority over hero and Ancient interaction; other recognition and actions do not wait for a completed SIFT scan. Fish scanning continues on every ordinary game tab during pending transactions and slow OCR/export reads. A collected obstruction invalidates panel observations so controls are read again. Popup windows, settings and Explorer suppress fish input while retaining its known position; collection resumes on the next ordinary game frame. Viewport changes discard old coordinates. Mouse/key gestures remain serialized; a native drag or held-key click finishes and releases its inputs before another click.

OpenCV matches the fish's SIFT features across the full frame. A click requires agreement on position, size, and rotation. After a full scan finds no fish, the bot can skip SIFT on up to two subsequent frames that lack the characteristic orange and yellow spots. This can delay detection of a fish with unusual colors. The shortcut expires after three seconds at most. The bot checks for the bauble every time and always runs SIFT when it finds one or is confirming a fish click.

With `-progression`, `run` verifies the full-screen Heroes layout, drags the scrollbar only when needed, and requires a confirmed bottom position. Thumb candidates must have a narrow rectangular shape with aligned sides, so the orange fish is not accepted as a thumb. RobotGo smoothly drags the thumb to the bottom edge of the display with the mouse button held, using 0.5-1.5 ms library step delays for faster smooth movement. F8 takes effect after an ongoing library drag finishes and releases the button. It considers the latest hero and its successor. A missing or obscured row skips the purchase; it never falls back to an earlier owned hero. Keep the Heroes tab open and the game filling the primary display. Lists without a recognizable scrollbar are currently skipped.

Initial startup first checks hero levels and purchased upgrade IDs in its freshly acquired export. A completed setup skips the sweep and bulk purchase; only an eligible free UI-observed Auto Clicker may need the footer pass. Missing upgrades with sufficient levels go directly to the bulk footer. When levels/hires are missing, hero data is unsupported, or a confirmed Ascension starts over with little gold, startup first reaches the bottom of the Heroes list, then prepares heroes from the latest to the earliest. OpenCV recognizes HIRE/LVL UP captions and the dark unavailable-upgrade placeholder in each row's bounded strip of the shared screenshot. The latest owned hero receives Q/MAX first for damage. Earlier owned heroes receive levels only when the unavailable-upgrade placeholder is present; purchased checks and hero names are not read. Unlocked icons, including gray artwork and unpurchased upgrades, do not cause extra leveling of earlier heroes. In one bottom-up traversal, the lowest affordable HIRE receives an x1 click followed immediately by Q/MAX once its caption changes to LVL UP, before buying earlier heroes. Missing hires and MAX inputs each have a two-attempt budget before the cursor advances upward. Incomplete rows are revisited after a minute of ordinary play, so slow gold accumulation does not permanently skip skill preparation. The sweep uses only a viewport cursor and attempt count, with no numeric-level OCR or named roster. It then buys newly available upgrades with the bulk footer; there is no preliminary bulk-upgrade purchase.

The bot keeps the persistent purchase quantity at `x1`, cycling with `T` only if another quantity is selected. It reads gold and the next price from cropped regions, hires an affordable new hero with one x1 click, and holds `Q` only during an owned hero level purchase to buy MAX levels. Hero purchase clicks hold the left button for 100 ms and wait 100 ms after release before moving the pointer or releasing `Q`. Both held inputs are released on errors or cancellation; no MAX selection screenshot is needed. When the next hero costs at most ten times current gold, it waits to buy that hero; otherwise it buys MAX levels of the current hero. It moves the cursor away from hero buttons to dismiss tooltips, then confirms a purchase by reading an increased `Lvl` value with a stable list position. Overlay or animation pixel changes alone do not count. OCR has a configurable three-second limit per execution (`-ocr-timeout`, for example `-ocr-timeout 5s`) and is cancelled when the run stops. Each Tesseract process is limited to one OpenMP thread to avoid competing thread pools alongside SIFT. Gold, price and baseline level share one screenshot and use at most two concurrent Tesseract processes. Confirmation reads only the selected row level and geometry.

After the skill sweep, the bot buys available upgrades again, then continues ordinary latest-hero leveling. The shared queue assists monster clicks whenever no purchase or navigation is ready, including while passive heroes earn gold; pending input and covering dialogs take priority. F8 preserves the bounded sweep cursor, while a confirmed Ascension resets it. Ordinary play checks the upgrade footer every 30 seconds unless a footer Auto Clicker assignment has been confirmed. A recognized disabled footer requires no click. Ordinary Q purchases still confirm an increased numerical level, save timestamped failure frames and stop after three consecutive failures; fish detection continues independently. The [hero progression plan](docs/hero-progression.md) describes recognition and its limits.

During progression, OpenCV recognizes ready skill icons; clock overlays and outer glow identify cooldowns, active buffs and energized buffs. Ready short-cooldown skills run independently. The bot refreshes ongoing energized buffs and prioritizes Lucky Strikes + Golden Clicks + Energize + Reload (`3,5,8,9`) when all four are available. Each activation is confirmed from a fresh frame before continuing the combination. Reload prepares a second wave after the current effects finish.

When the pair is unavailable, Energize can strengthen an available core buff, or Reload can follow a confirmed Golden Clicks cast. F8 or an unexpected observed skill activation interrupts a combination. On restart/resume, an ambiguous Energize charge is consumed by a recognized ordinary buff before new utility combinations. Dark Ritual runs separately without Energize/Reload; the game enforces its 20-use limit. A missed/no-op activation retries after 30 seconds without stopping other skills.

Each key is held for 100 ms and released on cancellation/errors. All native input uses one executor; skill analysis and confirmations continue independently of SIFT. Skills do not require timer OCR or Ancient cooldown formulas. Keep the full-screen game HUD visible.

With `-progression`, the bot recognizes the boot toggle and reads the zone from a cropped HUD region every two seconds. It reuses the skill states from the same frame; activation confirmation checks only the boot icon. A known farm state gets one initial attempt to enable progression with `A`; a missing or obscured toggle is skipped. Activation is visually confirmed. An unconfirmed toggle waits at least 30 seconds before another attempt from a fresh farm frame.

An observed progression-to-farm fallback before a boss records that wall. The bot waits for at least twice the displayed damage proxy (the larger of DPS and click damage), or a previously untried active Lucky Strikes/Super Clicks buff, including Energize. It retains the highest observed damage and combat buffs from the failed boss, so expiration and renewal of the same buff do not alone trigger another attempt. Ordinary retries after repeated failures wait 1, 2, 4, 8, then 15 minutes. A previously untried full combat window (active skills `1,2,3,7`) bypasses this delay; after a confirmed full-combat loss, doubled damage or a new stronger combat buff can also retry promptly. This is a retry heuristic: it does not measure click rate or predict a guaranteed kill from boss HP and the timer. Keep monster clicks or in-game Auto Clickers active for a clicking build. F8, restarting the bot or observing a drop of more than one zone starts a fresh boss assessment, so a new observed attempt can authorize a reset. Fish collection keeps priority; hero purchases and skills continue while farming.

During progression, an observed boss loss after skills `1,2,3,7` overlapped in two boss observations at least two seconds apart starts a World Ascension assessment immediately. Unknown/locked skills and a farm-frame retry baseline do not count as an observed full combat fight. If that proof is unavailable, `-ascension-stall` supplies a three-minute fallback without higher-zone progress. A running boss retry or a fresh stronger retry decision defers the reset. This is a wall heuristic, not a guaranteed optimal Ascension route. It follows the game's [progression guidance](https://blog.clickerheroes.com/how-to-progress-through-clicker-heroes-zones/) to ascend when a boss remains out of reach after skills and upgrades.

Ordinary Ascension decisions use the accepted save's pending reward and soul capital, with no Hero Souls OCR. Pending reward is saved `primalSouls` plus one soul per completed 2000 hero levels; the small difference caused by client rounding is accepted. Boss and collected Mercenary bonuses are already included in `primalSouls`. Capital is the saved wallet plus owned Ancients' `spentHeroSouls`, excluding lifetime sacrificed souls. A reward must be positive and at least 25% of capital (`-ascension-min-gain 0.25`). Missing data defers assessment with a diagnostic and bounded retry. The first Ascension after Transcension is mandatory after beating boss 130, once its control is unlocked; it does not require a reward number or a combat wall.

Ascension is part of `-progression`. A disabled toggle by itself is insufficient. Pending inputs, stale damage observations or unavailable save facts defer input; known fish collection has queue priority. Transient OCR gaps and same-window tab/modal visits preserve the wall history, but a fresh progression observation is required before opening the dialog. Successful hero purchases and ordinary skills no longer repeatedly postpone a proven wall by ten seconds. F8, a changed display/window, or an observed manual zone drop clears the Ascension assessment.

The bot clicks the recognized right-hand red spiral, recognizes the owned Ascension dialog and its Yes/No controls, then confirms the save-approved reset with its green `Yes`. A manually opened Ascension dialog is never automatically confirmed. A recognized Junk Pile blocker belonging to this transaction receives one Yes, then the bot waits for closure and resumes the owned Ascension confirmation. If the client returns to Heroes, it reopens Ascension. An orphaned Junk Pile prompt after F8/restart receives No. Recognition matches fixed text and controls without OCR of the Forge Core amount; equipped relics are untouched. All background actions are suspended during this transaction, and the native confirmation controls are rechecked before input. It does not use `Buy Quick Ascension`, spend rubies or transcend. A missed transition returns to shared navigation recovery after twenty seconds. Following a confirmed return to zone 1, `-progression -export-dir` performs the bounded MAX skill setup, buys newly unlocked upgrades and starts progression as soon as passive damage is recognized. The startup sweep does not OCR hero names or levels; ordinary play levels only the latest available hero. A fresh export and Ancient plan follow the upgrade/progression handoff. The game bulk buyer excludes Ascension. Combat/progression continues during Ancient spending; input stays serialized and popup windows suppress fish clicks. Startup retains its cursor across F8 and pauses with a reason if a stage cannot finish within five minutes. `-progression` requires `-export-dir` at launch so the cycle can continue after reset. Free owned clickers are assigned again after the reset. Fixture tests cover startup and handoffs; two complete native cycles still need live verification.

### Gild redistribution

Progression uses the current distribution in a fresh export, with no permanent transfer history. It selects the latest purchased supported hero (Atlas through Xavira), requiring level 1000 and its available upgrades. A useful affordable transfer costs 80 Hero Souls per gild moved and preserves `-ancient-reserve`. After Ancient spending it refreshes the wallet before transferring. The bot opens Gilded Heroes, locates the complete target name, holds Q while clicking, closes the panel and reads a fresh outcome. Already-on-target distributions are a no-op, including after restart or manual transfers. Missing controls and unchanged outcomes use bounded retries and release the panel to ordinary navigation; F8 permits a fresh reassessment. New hires and readiness changes coalesce into a delayed export rather than one export per hero click. Preview commands remain read-only. Actual Q transfer and outcome should be checked in the installed game; fixture tests cover recognition and queue recovery.

### Achievement progress preview

```sh
go run . -mode achievements-plan -save "path/to/fresh-save.txt" -out artifacts/achievements-plan.json
```

This read-only report lists internal achievements, earned status, supported save counters and separate Steam labels. Missing counters and unsupported builds are reported explicitly. It does not change gameplay or spend rubies. Omit `-out` to print JSON.

To inspect ordered goals, create `artifacts/achievement-goals.json`:

```json
{"config":{"goals":[140,126]}}
```

Then add `-achievement-goals artifacts/achievement-goals.json`. Internal ID 140 is Overtime (250 five-minute quests); 126 is Red Sea (500 ruby quests). The report's `questPriority` is a preference among valid free quest offers. `nextState` contains profile-bound completion for a later evaluation; the preview leaves the input file unchanged. Internal IDs and requirements come from the installed-client catalog, not Steam label spelling.

To use quest goals during normal progression, run the following command.

```sh
go run . -mode run -progression -mercenaries -export-dir "path/to/export" -achievement-goals artifacts/achievement-goals.json -stats
```

Keep the configuration file across restarts. The bot saves completion for the current profile. Quest goals require `-mercenaries`, combat goals require `-progression`, and both use `-export-dir`. For example, `{"config":{"goals":[5,21,29,1]}}` selects click, boss, hero-level and zone goals. The first actionable goal of each kind (combat or quest) takes priority.

Combat goals shorten the requested interval between ordinary monster clicks from 100 to 75 ms when the relevant screen is visible. Boss assistance requires a recognized boss zone. Hero assistance helps earn gold while saving for the next hero. The normal buying policy and explicit `-x/-y` click interval are unchanged. Each burst ends after at most 300 clicks or two minutes. A fresh export must show progress before another burst for that goal. The bot checks quest progress after collecting rewards and reuses shared exports when available. Missing evidence restores ordinary play. Goals never authorize spending rubies, burying a mercenary or resetting progress.

### Timelapse checks during progression

```sh
go run . -mode run -progression -export-dir "path/to/export" -timelapse -stats
```

`-timelapse` reuses fresh progression exports. During an ordinary climb the bot waits for the next predicted Timelapse zone before requesting a dedicated export, with a five-minute cooldown between requests. A forecast without a useful offer leaves the climb uninterrupted until another gameplay export.

When a Timelapse is worth checking, the bot reads the free Auto Clicker count and the current zone, opens the Ruby Shop and the duration chooser, reads the price and balance, then closes both screens. It also checks the Quick Ascension reward on the same Shop frame when an estimate is available. The duration check proceeds independently if that read fails. The report shows the estimated zones, measured Active time when available, and missing preparation. When the chooser's wallet and clicker count match the export, it also compares the saved setup with and without Nogardnit and shows a partial assignment if it gives a distinct zone gain. A hidden or changing counter leaves the price readable. Offer checks never spend rubies, detach clickers, switch builds or move gilds. F8 or a changed window cancels the visit.

By default no spending allowance is created. To test affordability on a supported platform, add `-ruby-budget 300 -ruby-reserve 500 -ruby-per-ascension 100`. This example limits the total to 300 rubies, protects a balance of 500 and caps each ordinary Ascension at 100. Omitting the last option sets the cap to the total. These checks cover Timelapse and Quick Ascension offers only. `-mercenaries` can spend rubies independently on revivals.

A positive budget uses `artifacts/ruby-budget.json` and its lock file. Keep the same working directory, profile and limits across restarts. A new reservation requires an export observed in the current session. A counter increment alone never renews the cap. A new cap requires an observed reset and a matching fresh export. A pending debit or invalid ledger blocks spending and is reported alongside the displayed offer. Windows supports the default preview only until durable budget storage has been verified there.

### Timelapse preparation preview

```sh
go run . -mode timelapse-plan -save "path/to/fresh-save.txt" -out artifacts/timelapse-plan.json
```

The preview checks the next forecast step against the saved hero, level, upgrades, gilds, Hybrid Ancients, Outsiders and ruby balance. If the next step is ordinary play, the report defers purchase preparation. Otherwise `estimate` gives projected zones per ruby. To estimate saved time, pass `-active-zones-per-hour` with the value reported by `run -stats` during a comparable climb. The rate requires a minute of observed progression and excludes pauses, resets and observation gaps over 30 seconds. A save alone cannot confirm a free Auto Clicker. Omit `-out` to print JSON. For transcendent saves from build `1.0e12-6144`, `quickAscension` estimates the reward using the highest completed zone, current bonuses and equipped relics. If the estimate is unavailable, `quickAscensionError` explains why. Missing Ancients are reported without summoning them. The bot can analyze offers, confirmations and results offline. A normal run never submits a Timelapse or Quick Ascension purchase. The normal run keeps its Active strategy.

On Steam build `1.0e12-5684`, `heroRequirements` compares the first immediate Timelapse with the saved roster. It shows the target level, locked heroes, unmet upgrade IDs in prerequisite order and any other hero that needs levels. A run can show the same information before opening the shop. These requirements alone cannot establish the expected damage gain or trigger a purchase or gild transfer.

`gildEconomics` compares the same Timelapse with and without moving gilds on build `1.0e12-6144`. It keeps all hired heroes at their saved levels, applies purchased damage upgrades and equipped relic bonuses, and estimates zone time from expected monster counts and boss timers. Each scenario gets its own projected Hybrid allocation. The transfer cost comes out first and any percentage reserve stays tied to the original wallet.

The saved-level estimate is separate from the ideal forecast. It includes the permanent 2x damage upgrade when present in the save. The gild comparison assumes all Auto Clickers are free. Dark Ritual stacks and temporary buffs are excluded. Fractional Siyalatas levels interpolate between whole levels. Missing damage upgrades or unsupported equipment effects can leave a `conditionalEstimate`, which cannot recommend a transfer. The preview never moves gilds or spends rubies.

For offline analysis, use Tesseract with English data and a screenshot of the full game window. You can read the Ruby Shop, the duration chooser, or a Steam confirmation or result for Quick Ascension or the 8-hour Timelapse.

```sh
go run . -mode timelapse-plan -screenshot "artifacts/shop.png"
go run . -mode timelapse-plan -screenshot "artifacts/result.png"
```

On an offer screenshot, add `-save "path/to/fresh-save.txt"` to compare the visible ruby balance with the export. For a matching Ruby Shop balance, `quickAscensionComparison` checks the reward at the displayed precision. On Steam build `1.0e12-5684`, `referenceOnly` marks a comparison with the `1.0e12-6144` model. A match cannot establish the exact reward or enable a purchase.

On a duration chooser the optional `shop.clickers` field reports the free and owned Auto Clickers visible behind the dialog. A hidden counter leaves the prices usable. With a matching offer and a save from build `1.0e12-6144`, `hybridPreparation` identifies the next step for the first forecast row. The Steam forecast starts at the first unfinished zone in the current run when available. The visible zone can lag behind while farming. A live visit checks the visible zone against the export.

To see whether a Timelapse could reveal Nogardnit's effect, pair a fresh export with the duration chooser from the same game state.

```sh
go run . -mode timelapse-plan -save "path/to/before.txt" -screenshot artifacts/durations.png
```

With a matching ruby balance and a visible counter, `nogardnitPreview.offers` compares each duration using the saved heroes, upgrades, gilds, equipment and Hero Souls. `differentFromNoBonus` and `differentFromAllFree` show whether the current free count predicts a distinct gain. When a partial assignment could separate all three predictions, `distinctPartial` gives an example free count and zone gain. This preview never moves clickers. Steam results use the reference model.

The plan checks hero levels and prerequisite upgrades first. It quotes Summon All against the full missing roster and compares the saved heroes' projected zone gain with the minimum before suggesting Hero Soul spending. A partial or unreadable pool defers that spending because the forecast assumes every clicker is free. After a roster or balance change, use a fresh save. During a run the preview keeps the original reserve amount in memory for the same profile, build, Ascension and ruby balance.

`forecast.firstIdleGain` estimates the immediate gain under ideal Hybrid preparation, before duration limits and the minimum gain threshold. The `nogardnit` estimate uses saved levels with one or all Auto Clickers free.

### Compare an observed offer offline

Use adjacent exports from the same run and a screenshot of the offer taken before the ruby debit. For a Timelapse, use the duration chooser and specify the selected hours (`8`, `24`, `48` or `168`). For Quick Ascension, use the main Ruby Shop.

```sh
go run . -mode timelapse-plan -save "path/to/before.txt" -screenshot artifacts/durations.png -after-save "path/to/after.txt" -timelapse-hours 8 -purchase-result artifacts/timelapse-result.png
go run . -mode timelapse-plan -save "path/to/before.txt" -screenshot artifacts/shop.png -after-save "path/to/after.txt" -purchase-result artifacts/quick-result.png
```

The report checks the profile, build, reset counters, heroes and exact ruby debit. A missing forecast appears as `forecastError` without discarding the observed changes. For Timelapse, `outcome.zoneDelta` tracks visible positions. When both Steam saves include `highestFinishedZone`, the report uses `runZoneDelta` for progress, including after a boss rollback. `zonesMinusForecast` compares that progress with the duration-limited forecast.

For Quick Ascension, `outcome.heroSoulsDelta` is the net saved credit. `soulCreditMatchesDisplay` compares it with the displayed reward and `creditMinusEstimate` compares it with the estimated gross reward. The game drops the smaller amount when the decimal exponents differ by more than ten. `outcome.quickWallet` applies that rule before final rounding and shows the remaining difference in `afterMinusEstimate`. A zero net credit blocks the Active plan.

`-purchase-result` requires a receipt from the same purchase. The report checks the displayed Quick Ascension reward or the remaining Timelapse ruby balance against the exports. `outcome.nativeResult.zonesBeaten` is the game's count. `zonesOutsideResult` is progress between saves minus that count. These commands never update the spending ledger.

On Steam build `1.0e12-5684`, add `-purchase-confirmation artifacts/confirm.png` to either command to check the confirmation prompt too. The report includes `outcome.nativeConfirmation` only when the offer, prompt, result and exports agree. The Timelapse prompt omits the duration, so this check supports only the 8-hour offer with a unique price in the chooser. A match cannot establish capture order or who submitted the purchase.

With a matching Quick Ascension result, `outcome.activeAfter` previews an Active Ancient allocation using the entire post-purchase wallet and the requested reserve. The report checks for unchanged heroes, upgrades, equipped relics and Timelapse count. Incomplete evidence or a calculator error leaves the receipt visible with `outcome.activeAfterError`. The plan is advisory and never submitted to the game.

When the chooser shows the clicker count, `outcome.nogardnit` compares the whole interval at zero, observed and fully free clickers. The comparison requires unchanged damage inputs. The result also checks the clicker counts and available placement counters.

To isolate a Steam Timelapse from other combat, add `-timelapse-log "path/to/Player.log"` to the Timelapse receipt command. Use the log from that session or the excerpt between the two exports. `outcome.loggedTimelapse` separates progress before and after the purchase and repeats the comparison from its starting zone. The log needs one matching zone pair. The markers alone cannot identify the account or run. Keep the log private.

### Ancient purchases

Export a fresh save using the game settings. Preview an Active-build allocation without game input:

```sh
go run . -mode ancients-plan -save "path/to/clickerHeroSave.txt"
```

The bot includes a Go port of the [MIT Ancient calculator](https://github.com/tomcur/ClickerHeroesCalculator). It uses saved Ancient/Outsider levels and current Hero Souls, excludes pending Ascension rewards, and applies no extra percentage reserve by default. `-ancient-reserve` optionally sets a spending floor as a percentage or an absolute scientific value; `-ancient-skill-rate` sets the skill-Ancient allocation from 0 to 1 (default 1). Set `-ancient-beyond8k` if your best hero is levelled beyond 8000, matching the calculator's Wepwawet setting. Large quantities stay decimal strings. Allocation uses 384-bit arithmetic, the Active allocation formulas and search with conservative bounds for client purchase pricing and balance rounding, and purchase inputs truncated downward to six significant digits. After allocation and input truncation, non-exponential Ancients at level `1e9` or higher require an entered increase of at least 0.1%; smaller residual purchases are omitted. Small levels and exponential Ancients keep useful `+1` purchases. The Active allocation is an approximate model for damage, gold, farming and skills.

For small Active saves the calculator optimizes Fragsworth, Bhaal, Argaiv, Mammon, Mimzee, Pluto and Morgulis together, keeping other planned purchases fixed. It compares all affordable batches with retaining souls. The score is estimated click damage times the gold multiplier raised to `0.926²` (`0.905²` with `-ancient-beyond8k`), using the existing Active gold-to-damage level ratios. This assumes sustained clicks, critical hits, gilds, chests and Golden Clicks. Equal scores favor lower spending. The score estimates progress from reinvesting gold and does not predict elapsed time. The search applies up to 256 Hero Souls, with all owned levels below `1e9` and at most 512 souls of purchasing power after accounting for the Chor'gorloth discount.

Outside that range the formula-based allocation keeps its economic soul bank. If Morgulis is owned, a separate check compares the actual entered quantity and guarded cost against leaving the souls unspent, using the native bonus `1 + 0.10 * unspent souls + 0.11 * Morgulis level`. It merges an existing Morgulis purchase and preserves the spending floor and 0.1% minimum. The native suite checks small Active allocations against exhaustive search, frozen allocation formulas, independent client-price vectors and reserve invariants, including a `1e1000` soul budget. The preview is saved to `artifacts/ancients-plan.json`. Manually supplied saves are read only; automatic acquisition cleans up its own new export as described below.

Run one purchase batch before ordinary automation:

```sh
go run . -mode run -ancients-save "path/to/clickerHeroSave.txt"
```

After Quick Ascension, use `-export-dir` for live purchases. A single `-ancients-save` file from that run can still be used with `-mode ancients-plan` for a preview. Before a nonempty batch the bot checks a fresh export against the credited profile, run, counters and exact Hero Souls balance. It recalculates purchases from the refreshed roster with the configured reserve. Zone progress is allowed. If verification fails, play continues without the batch.

Start on Heroes or Ancients with the English full-screen layout and expanded Ancient cards. Press F8. The bot uses the fresh save to budget Hero Souls and locate planned purchases in the alphabetical list.

For distant targets, the bot estimates the scrollbar position from the saved roster and tries one drag toward the nearest planned purchase along the way. It checks the visible names on a fresh frame after every move. Nearby targets and missed drags use the wheel. The bot uses the scrollbar arrows for clipped targets, fine adjustments or two wheel attempts without movement.

Each purchase requires a complete button and a matching name and level. The portrait may extend beyond the viewport. The bot subtracts the guarded cost of each submitted purchase from the saved balance and checks that the remainder covers the next cost plus the reserve. It never reads the wallet from the screen.

The bot holds `V` while clicking the button and enters the quantity rounded down to at most six significant digits. After at least 200 ms, it checks that the dialog and OK button remain visible and clicks OK once. It skips OCR of the input field. A fresh frame showing the Ancients tab with the dialog closed marks the purchase as submitted. The bot does not reread the resulting level.

Fish collection remains active on the Ancients tab and takes priority over pending purchase and scroll confirmations. It waits while a dialog covers the game. Other automation resumes when the bot returns to Heroes.

A closed quantity dialog can acknowledge a submission even if the game did not raise the level, so a silently failed purchase can underbuy. Submitted items are never replayed. Missing/unreadable names, no movement and repeated direction changes stop after bounded retries, with the target, direction and readable neighbors in the log. An unreadable or changed row before a purchase, insufficient calculated budget, a dialog that stays open, an unknown/foreign context or F8 interruption pauses purchases. Logs identify each input stage, the entered quantity and the cause of a timeout. A blocked batch stops Ancient purchases, safely cancels an owned quantity dialog and returns to ordinary gameplay. F8 remains available; it never replays the stopped batch. A fresh export and new plan are required before another batch. The level-purchase batch never summons or respecs Ancients, imports/edits saves or spends rubies; post-Transcension Summon All is owned separately by the prestige controller. Progression manages free owned clickers; the hero-startup/spending handoff uses `-progression -export-dir`. Screen recognition and transaction checks are tested against supplied frames; native purchases need a live game check.

For automatic export, specify the existing folder where the installed game writes its saves:

```sh
go run . -mode run -progression -mercenaries -export-dir "C:\path\to\save-folder"
```

`-export-dir` replaces `-ancients-save`. Before initial hero/upgrade setup (at any zone), following a confirmed Ascension, or immediately in an export-only run without `-progression`, the bot opens the menu, clicks the recognized `Save`, restores the original game process after Explorer opens, closes the menu, then reads a new or changed `clickerHeroSave*.txt`. It snapshots the folder immediately before Save, ignores unchanged old files and waits for a stable, fully decodable export. Raw save contents stay in memory; the plan contains allocation data only. The export folder must already exist. Accepted save facts are shared in memory across features. Unchanged tab visits, scrolling and the ordinary footer pass reuse them; changed inventory, a new reset assessment or a transaction receipt can request another export. Each acquisition logs its reason. Confirmed resets invalidate the previous cycle. F8 revokes queued input and pending purchase decisions. If interrupted after Save, the bot closes the menu and takes a new directory snapshot before exporting again. It leaves files created during the interruption untouched. The bot rejects competing files and tries a fresh Save. It deletes a new export only after acceptance, provided the file identity, timestamp, size and contents still match. Pre-existing files, rejected results and exports interrupted by F8 or an observed window change are preserved. Avoid manually exporting or copying saves into that folder during a request. A single new file cannot identify its writer. This mode requires foreground game process identification; ordinary input never reaches Explorer. Fish collection remains active when the main game screen is visible, including while the fresh export is read; settings/dialogs and Explorer prohibit fish input. Other automation waits during acquisition and purchases. Export failures report the stage and menu state. Ordinary navigation failures save the latest available frame to `artifacts/save-export-failure-*.png` and retry after five seconds. An interrupted purchase batch is never replayed. An empty Ancient plan skips the tab visit; a purchase batch returns to Heroes and continues. Existing Auto Clicker assignments are preserved.

During progression, the bot checks the earned gift icon every five minutes (`-gild-interval`, for example `-gild-interval 10m`), starting with one check when the run first starts after F8. It clicks the gift, opens the central chest, selects the visible `Open All`, then closes the Gilded Heroes result panel. If a single reward has no `Open All`, it closes the reward using its visible X. Recognition uses small fixed screen regions and OpenCV templates for the fixed `Click to open!` prompt and controls, without OCR or extra captures. The changing congratulation title and animated chest artwork are not used. Fish, skill, progression, hero and monster actions are suspended while these windows are open; old panel observations and queued actions are discarded at each transition, while a known fish position is retained until the windows close. Missing/unknown controls are skipped, and an unchanged transaction switches to safe navigation recovery after three repeated clicks or twenty seconds. Verified close controls retry on fresh frames while ordinary gameplay resumes once the dialog is gone. It only opens earned rewards and never uses `Get More`, ruby purchases or gild transfers. As with hero recognition, keep the game full-screen on the primary display.

With `-mercenaries`, the bot recognizes the notification over the penultimate tab, collects rewards, sends idle mercenaries on new quests, checks the bottom of the roster, and returns to Heroes. With `-progression`, a pending update in the initial save also triggers one inspection of the visible tab if its badge has already cleared. This uses the existing export. Only visible roster controls determine what to do. It can also service a Mercenaries tab left open manually. The visible roster is read once per viewport. Collect and Start Quest use the saved row position. When a seasonal card appears, the bot skips it and reads the regular offers below it. A fresh frame must show the chosen reward and duration on the selected row and a readable `Okay` button above the paid reroll. Game input underneath quest and recovery dialogs is suspended. F8 cancels the pending visit. On resume the bot closes an interrupted quest dialog and declines a recognized orphaned recovery prompt.

The bot prefers a free recruitment quest of up to eight hours when it sees a vacancy and no recruitment in progress. It reads the roster again after collecting a new recruit. During Clickmas it skips the seasonal quest and uses the ordinary rows below it. The bot selects a quest and checks the highlighted reward on a fresh frame before pressing Okay. The paid Hire button only indicates a vacancy. Other free quests can follow the active achievement preference. Otherwise, ruby quests follow `4h > 2h > 1h > 30m > 15m > 8h > 5m`; short non-ruby quests precede 24h/48h ruby quests, following the [community ranking](https://clickerheroes.fandom.com/wiki/General_Tips). Dead cards are recognized by their tombstone portraits before their frozen timers are read. Only dead-card rank and bonus text are read for recovery. The bot uses the [community ruby-farming revive ranges](https://ch.jehare.nl/guide/): levels 2-8 without a ruby bonus, or a higher ceiling for stronger ruby bonuses. It revives worthwhile mercenaries using the price and ruby balance shown in the native confirmation, keeps them for later if funds are insufficient, and buries mercenaries outside the paid range. A recognized recovery prompt receives Yes once; after it closes, the roster is read again because card positions may have changed. Unknown traits never authorize burial or spending. Mercenaries with remaining extra lives are deferred until their native chooser is verified. Paid rerolls, paid recruitment and candy canes are excluded. Recognition uses the English full-screen layout shown in the test screenshots; unreadable states end the visit and retry later.

Screen capture has one owner. Fish, skills, progression and due hero analysis consume immutable shared frames in separate bounded workers, each with one running job and one replaceable waiting frame. Results update state as they finish; slow SIFT does not delay other features. A found fish position is cached until collection, so tabs and covering modals do not require another scan. While a position is known, no new fish scans are scheduled; input waits only for the main game to be visible. One deduplicated priority queue feeds sequential input, with fish first. Confirmations consume later shared frames rather than starting private capture/retry loops. A tab, layout, foreground identity or F8 generation change cancels stale decisions. Ordinary capture waits up to 250 ms after the previous capture finishes; slow capture does not immediately trigger another screenshot. Capture also waits during native input and brief UI settling (150-200 ms), so it does not observe a half-drag or temporary Q modifier. `-fish-interval` is a scheduling interval, not a promise that SIFT finishes that quickly. See [Automation pipeline](docs/automation-pipeline.md).

### Read a slow run report

Run with `-stats` and stop the bot to print the `pipeline:` line. It includes the last recognized resolution, how often it changed, window mode, fish interval and OCR timeout. Counts and cumulative times cover the whole run. Each p50 and p95 uses the latest 256 samples of that measurement.

- `context` includes viewport discovery and HUD checks, including unsuccessful attempts. The remaining capture time appears under `capture` for actual images and `viewport-unavailable` for missing viewports. Idle polls and failed reads appear as `stream-idle` and `capture-error`.
- For each analyzer, `analyzer-queue` ends when the worker takes the job. The analyzer time covers the read. `result-wait` measures how long a finished result waited for the coordinator, including time blocked by input. A read that finishes during shutdown can have no corresponding delivery.
- `fish-time` covers all pickup scans. `fish-without-sift` shows the subset that skipped SIFT, including the time spent checking the bauble.
- `ocr-wait` measures contention for a Tesseract slot. `ocr-exec` measures execution. The timeout rate covers all executions. F8 cancels queued and running screen OCR without recording a timeout.
- `queue` and `action-queue` measure the total and distribution of waits until the input worker receives each command. `input-time` covers completed gestures. Fish and hero response times start at the source frame, include any wait for a dialog to close and end when the gesture finishes. Without native timestamps, timing starts at the capture request. Game confirmation follows separately.
- `stale` counts discarded results. `wait-polls` counts timer observations of each state. Stages can overlap, so their percentiles do not add up to response time.

The [game hotkey reference](docs/hotkeys.md) records keyboard actions, target tabs and sources for future features.

## Check the project

```sh
go fmt ./...
go test ./...
go build .
```

On headless Linux, run tests with `xvfb-run -a go test ./...` because the keyboard hook needs an X display. `Dockerfile.gocv` includes OpenCV and Tesseract with English data and sets `REQUIRE_OCR_TESTS=1`, so missing OCR dependencies fail the test suite. For a native test environment, use `REQUIRE_OCR_TESTS=1 go test ./...` to require OCR checks too. When running `xvfb-run` as a Docker command, use `docker run --init` so its X server startup signal is handled correctly.

On an interactive Windows desktop, run the following PowerShell commands to exercise native capture without the game. The test creates its own window, checks the colors and crop before and after a resize, and closes it. It sends no input and saves no images. The separate monitor test only runs on GitHub Actions.

```powershell
$env:CH_WGC_TEST = '1'
go test -count=1 -v ./internal/windowcapture
Remove-Item Env:CH_WGC_TEST
```

To replay the private macOS window captures, extract the original PNGs with their filenames intact and set `CH_SCREEN_DIR` to that folder. These optional tests use simulated input and never open the game.

```sh
CH_SCREEN_DIR=artifacts/window-frames REQUIRE_OCR_TESTS=1 go test -p 1 ./internal/bot -run 'TestNative(WindowFrames|WelcomeRecovery|RosterFrames)|TestRubyShop|TestDimmedHUD|TestObscuredOverlays|TestTimelapsePreview'
```

To replay the optional offer tests, point `CH_OFFER_SCREEN_DIR` at the private capture folder containing the original `offer-before.png`, `offer-shop.png`, `offer-durations.png`, `offer-shop-restored.png` and `offer-return.png` files. The outcome tests pair the screenshots with synthetic saves.

```sh
CH_OFFER_SCREEN_DIR=artifacts/offer-frames REQUIRE_OCR_TESTS=1 go test -p 1 ./internal/bot -run 'TestTimelapsePoolNative|TestTimelapseOfferNativeReplay|TestShopOutcomeNativeScreensAndSyntheticSaves' -count=1
```

## Project layout

The project uses one Go module and keeps `go run .` and `go build .` as its entry points.

```text
main.go                     Command launcher
internal/bot/               CLI, shared pipeline, navigation, input and game controllers
internal/timing/            Bounded duration samples and lifetime totals
internal/vision/            OpenCV templates, alpha masks, SIFT fish detection and embedded assets
internal/windowcapture/     In-process Windows Graphics Capture and ScreenCaptureKit streams
internal/ancientcalc/       Save decoding, Ancient allocation and prestige/build calculations
internal/achievementgoal/   Achievement goal rules
internal/rubybudget/        Persisted ruby allowance and purchase ledger
internal/timelapse/         Forecast and purchase policy
testdata/                   Shared screenshot regression corpus
```

`internal/bot/input.go` owns cancellable input waits and held-key clicks. `list_scroll.go` owns common list scrolling and scrollbar recognition; `navigation.go` owns recovery to known game screens. Feature controllers retain their own targets and completion rules. `internal/vision` consumes images and returns recognition results; it does not capture screens, send input or depend on the bot coordinator. Its assets are embedded, so the executable does not require the source folders at runtime.

`go.mod` declares dependencies and `go.sum` records their checksums. The calculator remains independent of native vision and input. Calculator tests need no OpenCV, Tesseract or desktop session:

```sh
CGO_ENABLED=0 go test ./internal/ancientcalc
```
