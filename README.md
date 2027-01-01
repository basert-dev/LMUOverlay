# LMU Overlay

Overlays for Le Mans Ultimate, written in Go. Reads the game's official shared memory (`LMU_Data`), computes strategy values and shows HTML overlays in transparent, click-through, always-on-top windows.

<p>
<img src="docs/fuel.png" alt="Fuel / virtual energy overlay: box lap, energy to add, use per lap, saving targets, fuel ratio and pit stop time" width="340">
&nbsp;
<img src="docs/damage.png" alt="Damage overlay: aero, body, suspension and tyre condition, with suspension damage per corner" width="220">
</p>

## Requirements

- In LMU: **Settings → Gameplay → Enable Plugins = ON**, then restart the game. This also turns on the built-in shared memory; no plugin DLL is needed.
- Display mode **Borderless** or **Windowed**: overlay windows can't draw over exclusive fullscreen.
- Go 1.25+ and the WebView2 runtime (already part of Windows 11).

## Build & run

```powershell
go build -ldflags "-H=windowsgui" -o bin/lmuoverlay.exe ./cmd/lmuoverlay   # no console window
go build -o bin/lmudump.exe ./cmd/lmudump
go build -o bin/lmureplay.exe ./cmd/lmureplay
.\bin\lmuoverlay.exe            # overlay windows + tray icon
.\bin\lmuoverlay.exe -headless  # web server only: open the logged address, e.g. http://127.0.0.1:49740/overlays/
.\bin\lmuoverlay.exe -demo      # simulated race (10x speed), no game needed
.\bin\lmuoverlay.exe -record    # start with recording on (tray: Record race)
```

The exe icon comes from `cmd/lmuoverlay/rsrc_windows_amd64.syso`, which `go build` links in by itself; after changing the icon run `go generate ./cmd/lmuoverlay`. The overlay is built as a Windows app, so no console window opens. Started from a terminal it still prints its log there; it also writes `lmuoverlay.log` next to `config.json`, new at every start.

To quit it from a script, as with "Quit" in the tray menu, set its named event (PowerShell): `[Threading.EventWaitHandle]::OpenExisting('LMUOverlayQuit').Set()`.

The web server takes a free port each time it starts (`listen` is `127.0.0.1:0`), so copies never clash; the overlay windows are given the address. **Open in browser** and **Open debug data** in the tray menu open it, and it is logged at the start. For a fixed link set a port in `listen`, e.g. `127.0.0.1:8397` (a replay, or a taken port, still gets a free one).

Run it from the project folder, or set `overlayDir` in `config.json`. That file is created with defaults on first start.

**Tray menu → Overlays** switches each overlay on or off; the choice is saved to `config.json`. Fuel and damage are on by default, lift and coast is off.

**Tray menu → Edit layout** turns the overlays blue: drag one to move it, drag the triangle in its bottom-right corner to change its width. Unticking Edit layout saves the positions to `config.json`.

Each window's height follows its content, so overlays fit at any resolution and Windows display scaling. The layout stays put: outside Edit layout the app puts every window back at its saved position within 2 seconds when something moves it, for example Windows rearranging windows after a screen is connected. A window whose saved spot is on a screen that isn't there right now sits on the primary screen until that screen is back.

## Overlays

Overlays are plain HTML files in `overlays/`. **Editing or adding one needs no rebuild**: the app watches the folder and open overlays reload themselves. To add an overlay:

1. Create `overlays/myoverlay.html`, include `lib/overlay.css` and `lib/overlay.js`, and call ``overlay(state => html`…`)``. The callback returns the whole overlay as a template on every update, built from plain functions that take data and return ``html`…` `` (see `fuel.html`). Values are escaped; ``${cond && html`…`}`` and `${list.map(…)}` work.
2. Add a window entry for it to `config.json`, then restart; it is then also in the tray menu under **Overlays**. Or open it in a browser right away.

`overlays/index.html` shows the raw state JSON that overlays receive.

New *data* (a field from shared memory or a new calculation) needs Go changes: add it to `lmu.Snapshot` (`internal/lmu/snapshot.go`), then to `engine.State` (`internal/engine/engine.go`).

## When overlays show

The overlay windows show only while you are on track (driving, or watching cars: the game reports realtime or "on track") **and** LMU is the window in front. Menus, the garage, setup screens and switching to another app or the desktop hide them, like TinyPedal. Edit layout always shows them. In a browser (no `?win=`) pages always show.

## Watching a teammate

While a teammate drives your car (endurance team races), the game has no player car and no telemetry. The overlays then follow your team's car anyway: the REST API names it (`teamInfo`), its virtual energy comes from REST and its fuel from scoring. The fuel overlay shows the driver's name in the title. Both levels only come in 1/255 steps (0.39 %), so a single lap's use is rough; the 5-lap average evens that out to about 0.1 %, and the safety margin's spread is capped at 5 % of the average (the rough laps would inflate it). While you are in the game's replay the VE level stops updating; a lap that starts or ends on a level that hasn't changed for 30 s is skipped ("no VE data" in `/api/debug`). The damage overlay stays empty: there is no damage data for a car someone else drives.

## Damage overlay

Integrity values, 100 = undamaged:

- **Aero** and **Susp** (worst corner) come from LMU's local REST API (`localhost:6397/rest/garage/UIScreen/RepairAndRefuel`, `wearables`), polled once a second. They show "–" while the API doesn't answer.
- **Body** comes from the 8 dent zones in shared memory.
- **Tyre** is the least tread left (wear, not damage; 0 with a flat or lost wheel).
- The car shows each corner's suspension state (green / orange / red) and the overall damage: the lowest of Aero, Body and Susp, or 0 with a flat or lost wheel.
- Next to each wheel: that corner's **suspension damage** in % (rounded up, so any damage shows), only while it is damaged.
- Repair times: the fuel overlay's **Pit stop** row shows the game's stop time for the pit menu as set, so cycle DAMAGE (Do Not Repair / Repair Body / Repair All) in the game to compare. In testing, Repair Body was a flat 30 s, and Repair All grew a lot with heavy suspension damage. A dent alone can't be repaired; the game then offers no repair.

## Lift and coast overlay

Off by default: switch it on with **tray menu → Overlays → Lift and coast**. It shows the game's own lift-and-coast progress (`mLiftAndCoastProgress` in shared memory) as a row of purple LEDs, for wheels that can't show it themselves. The row fills in 1 to 1.5 s and then drops to 0 at once; the overlay keeps the full row lit 0.35 s longer so you can see it (`HOLD_MS` in `lift.html`). In a test drive the drop came 2 to 2.5 s before the (late) braking point, and it came even with the throttle still fully open.

- The number of LEDs follows the width: 12 at the default width, fewer when you make the overlay narrower in **Edit layout**, down to 3. The last LED always comes on at the same moment, just before the value drops.
- Set the save target (+1 / +2 / +3) in the game's fuel page as usual. The game doesn't report that setting to other programs, so the overlay can't show which one is set.
- While a teammate drives it is empty, and so it is when replaying recordings made before this overlay existed. Newer recordings keep about one value per second, so the LEDs jump in a replay.

## Fuel / virtual energy overlay

The overlay shows **pit-menu values**: the level you leave the pits with, because that is what LMU's pit menu sets.

- **Fuel-only cars** (e.g. LMP2): everything in liters.
- **VE cars** (Hypercar, LMGT3): everything in % virtual energy, plus the **fuel ratio** to set in the pit menu: liters of fuel per 100 % VE (0.68 = 68 L at 100 %). It is fuel per lap (plus the `sigmaK` margin) divided by VE per lap, rounded up to 0.01, so fuel never runs out before VE. It is the same for any stop, because fuel and VE cover the same laps.

- **Stop now**: the setting if you pit at the end of the current lap.
- **Pit stop**: the game's own stop time for what is set in the pit menu right now (refuel, tyres, repairs, driver change), from `pitStopLength` in the REST API. It doesn't include the pit lane (`pitLoss`). Adjust the pit menu and watch it change. "–" while in the pits, where the game reports none.
- **Box L*n***: the setting if you pit at the end of lap *n*. This is the latest possible lap unless you set one. It only moves to a later lap once that lap is clearly reachable (by half the safety margin, at least 0.1 laps), so it doesn't flicker on the edge; it moves back to an earlier lap at once, so it is always reachable. To set one: `POST /api/planned-lap?lap=N`, `?delta=1` / `?delta=-1`, or `?lap=0` for latest. A hotkey could call this later.
- **⚑+1**: extra-lap risk. In a timed race, when the clock reaches zero the overall leader finishes their lap, and you finish when you next cross the line after that. If the leader crosses just after you, you drive one more lap. The model runs both cars' line-crossing schedules under pace scenarios (±`sigmaK`·σ) and plans for the worst case. ⚑+1 means that worst case includes a lap more than the expected case. The pit targets then show two values: the big one also covers the extra lap (take it by default), and the small **risky X** only covers the expected finish. It saves a second or two in the pits, but if the extra lap happens you have to save a lap's worth over the stint.
- A red value with **can't reach** means you would run dry before that stop. An orange value with **arrive X** means you get there, but with less than `minLeftPct` (X is what you'd arrive with, worked out with the safety margin, so usually a bit low).
- An orange value with **short X** means the tank can't hold enough to reach the flag from that stop: save that much, or stop again.
- **Use**: average use per lap (over the counted laps, their number in brackets; or "game" / "this lap" while it is an estimate) and the last lap's use. A last lap that wasn't counted (a pit lap) is dimmed; after a refuel it shows "–". **target** is the most you can use per lap from here and still make the box lap with `minLeftPct` left, or the flag (with the reserve) when no stop is needed; orange when it is below the average, i.e. you have to save.
- **Save/lap +1 / +2 / +3**: how much less to use per lap, from now until the stop, to pit 1, 2 or 3 laps later than the window closes (e.g. 1 % short with 5 laps to go = 0.2 % per lap). It is measured against the per-lap use with the safety margin. Green is a saving up to 5 % of normal use, orange up to 12 %, red above that; a cell keeps its colour until the value is 0.5 % past the limit. When a saving would get you to the flag, it shows "no stop" instead (arriving with the reserve).
- **No stop needed · X spare**: what you will have left at the flag beyond the reserve, to two decimals (VE).
- Before the green flag of a race (grid, formation lap) the game's race clock is no use, so there is no plan, only "Wait for race start" and the use per lap.
- The footer shows the single-stop pit window and the time left.

Consumption and pace are averaged over the last `sampleLaps` clean laps. Laps with a pit visit or a refuel are skipped, and so is the first, partial lap. Yellows don't matter: LMU has no full course yellow and nobody slows down for a local yellow. Settings are under `strategy` in `config.json`:

Until your first clean lap the overlay still shows numbers, marked **⚠** in the title:

1. **⚠ game estimate**: the use per lap the game assumes, worked out from its pit menu ("23% 6 laps", "100% 26 laps": each amount lasts that many whole laps).
2. **⚠ this lap**: once a quarter of the lap you are on is seen (not through the pits or with a refuel), its use so far projected to a whole lap. Use around a lap is uneven, so the projection is blended with the game's estimate by how much of the lap was seen (half a lap seen: half each). The fuel ratio also shows from then on.
3. **⚠ 1 lap / 2 laps**: your own clean laps, ignoring the game's estimate. From 3 laps on the ⚠ goes away.

Estimates are planned with a 5 % spread on the use per lap.

| key | meaning |
|---|---|
| `reserveLaps` | laps of margin at the flag |
| `minLeftPct` | % of the tank never to go below, at the box lap and at the flag (on top of `reserveLaps`): running dry is a stop-and-go penalty. Default 0.15 |
| `sigmaK` | std devs added to consumption and to the pace scenarios |
| `pitLoss` | seconds lost driving through the pit lane, on top of the refuel time (both can remove a lap from your race) |
| `refuelRate` | liters per second for refuel service time, only used until the game reports its own rate (0 = ignore). The game's rates come from its REST API; VE cars fall back to 0.4 s per 1 % |
| `leaderPitLoss` | seconds the leader still loses in the pits before the flag, if known |

## Screenshots

`docs/fuel.png` is a moment from a recorded race (`-replay … -from 1500`), `docs/damage.png` from the demo race (`-demo`), both rendered at the overlay's own width at 2× scale.

## Debugging the numbers

While the app runs, these show what it is working with (local only, on the app's port; **Open debug data** in the tray menu opens the second):

- `GET /api/state`: everything the overlays get.
- `GET /api/debug`: the inputs behind it. The settings, the latest raw game data, and for your car and the leader the sample windows the averages come from, plus the last 30 laps with lap time, fuel and VE used, and whether each was counted (and if not, why: pits, refuel, first lap).

**Recording** (off by default): tray menu → **Record race** streams the game data to `recordings/rec-<date>-<time>.jsonl.gz`. Tick it any time before the race (practice and qualifying are recorded too); it keeps going until you untick it, or stops by itself 5 minutes after the race session ends. The file is written as it goes, so it can be replayed while the race is still running and survives a crash. `/api/debug` shows the current file. **Open recordings folder** shows the files. `-record` starts the app with recording on.

A recording keeps one frame per second plus every frame where a lap count, pits, the game phase or the fuel level jumps, which is enough to reproduce the lap samples exactly. Replay it with:

```powershell
.\bin\lmureplay.exe -laps recordings\rec-....jsonl.gz       # your laps: time, use, counted or why not
.\bin\lmureplay.exe -at 1834 recordings\rec-....jsonl.gz    # state at session time 1834 s
.\bin\lmureplay.exe -debug recordings\rec-....jsonl.gz      # full debug data at the end
```

Or watch it in the overlays, as it happened:

```powershell
.\bin\lmuoverlay.exe -replay recordings\rec-....jsonl.gz -speed 10 -from 2500
```

- `-speed`: 1 = real time (default), 10 = ten times faster. The tray menu changes it while playing (×1 to ×60) and has **Pause**; its top line shows where the replay is ("Replay · Race 41:40 / 1:00:00 · ×10").
- `-from`: start at that session time (seconds) of the race, or of the last session if there is no race. Everything before goes through at once, so the averages are complete when playback starts.
- The game isn't read and nothing is recorded meanwhile. The plan uses your current `config.json` settings, so a change there shows straight away. Gaps longer than 2 s in the recording (menus, loading) are cut short.
- It runs on a free port of its own, so it can run next to the overlay you race with. **Open in browser** in the tray menu opens its pages.

## Builds and releases

GitHub Actions (`.github/workflows/ci.yml`) runs `go vet` and the tests on every push, on Windows. Pushing a version tag also builds the app and publishes a GitHub release with `LMUOverlay-<tag>.zip`: `lmuoverlay.exe` (no console window, gauge icon), `lmureplay.exe`, `lmudump.exe`, `overlays\` and this README. Unzip it anywhere and start `lmuoverlay.exe`; `config.json` is created next to it on the first start.

```powershell
git tag v0.1.0
git push origin v0.1.0
```

## Layout of the code

```
cmd/lmuoverlay   app: shared memory → engine → HTTP/SSE → overlay windows (Wails v3)
cmd/lmudump      prints live shared memory values, to check the struct layout
cmd/lmureplay    replays a saved recording through the engine
cmd/mkicon       writes the exe icon resource (go generate ./cmd/lmuoverlay)
internal/lmu     shared memory structs, lock/event protocol, Snapshot
internal/engine  lap tracking (pace, consumption), state for overlays
internal/strategy finish-line model and fuel plan (pure, unit tested)
internal/server  overlay files, /events (SSE), /api/*
internal/record  rolling recording of game data, save / read / replay
internal/demo    simulated race
internal/appicon the gauge icon, drawn at any size (tray and exe)
overlays/        HTML overlays
```

## Shared memory notes

- The Go structs in `internal/lmu/layout.go` mirror `SharedMemoryInterface.hpp` and `InternalsPlugin.hpp` in `<LMU>\Support\SharedMemoryInterface`. Those headers may not be redistributed, so don't commit them. After a game update, diff them against `layout.go` and run `go test ./internal/lmu` (size/offset checks).
- Reading follows the SDK protocol: wait on `LMU_Data_HoldEvent` then `LMU_Data_DataEvent`, take the `LMU_SharedMemoryLock*` lock, copy, unlock.
- `mVirtualEnergy` is a 0..1 fraction (checked live). `mWear` is tread left (1.0 = new). REST `wearables` damage is 0 = none .. 1 = destroyed.

## License

MIT, see [LICENSE](LICENSE). The Studio 397 SDK headers the shared memory layout is based on are not part of this repository and not covered by it.
