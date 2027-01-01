---
name: transit
description: Choose the optimal travel mode (Cast, Slingshot, Leap, or Sublight) via ETA cost-benefit analysis and run Loop 1 guarded transit scripts so long approaches never end the agent turn prematurely or waste hours slow-boating. Use before any intra-grid travel, when Leap is unavailable or ineffective, when planning a sublight approach, or when waiting on arrival.
---

# EVE Frontier Transit & Loop Continuity

## 1. Transit Mode Cost-Benefit Matrix (Choose Mode BEFORE Moving)

Never start a sublight approach blindly. First measure target distance (`get_direction(ball_id)` or Euclidean distance from `get_ship_state().position`) and `max_speed` (`get_ship_state().max_speed`), then compute:

```text
ETA (seconds) = max(0, distance_m - stop_distance_m) / max(1.0, max_speed_mps)
```

Pick the fastest safe mode in priority order:

| Priority | Mode | When to Use | Guardrails & Failure Rule |
|---|---|---|---|
| **1** | **Cast / Slingshot** | Target `>= 15 km` (or any cross-grid/system move) and you have an online `Cast Vector Controller` + linked `Lantern` (`Cast Torch`) or a `Slingshot` | Filter out `- S1` / `- S2` / `Sun` targets and check Sun line-of-sight clearance (dogleg around Suns in small systems via `scripts/cast_transit.py`). For player Cast, require `get_cast_quote().arrival >= 1.0`, `fuel_short == false`, and `temperature_k < heat_limit_k`. Before casting after `detach_section`, move `>= 650 m` clear so your Cast bubble does not tow the detached assembly. For interstellar `deploy_cast`, pass `lanterns=3` (`not_the_kit` otherwise) and enforce `break_chance` is `None`/`0` AND `landing_spread <= 0.20 × destination_LS × 0.2998 Gm` via `cast_transit.py quote-deploy` (covers observed `4–5×` tail landing offsets; note unvisited `get_map_info` `LS` is an inflated placeholder). For `Slingshot` static casts, close to `<= 500 m` before `initiate_static_cast` (farther calls can return `initiated: true` with `get_cast_status().static == null`), fly to `static.field.centre` (`--stop-distance 10 --no-go-around`), confirm `inside && ready`, then `cast_commit()`. |
| **2** | **Leap (`leap_to.py`)** | Target `3 km – 250 km` intra-grid, `Leap` + `Leap Booster`(s) online, `warp_scrambled == false` | `leap_to.py` runs a pre-flight check for online `Leap` and `Leap Booster`s (exiting with code `2` and `missing_leap_boosters` / `leap_boosters_offline` / `no_leap_module` / `leap_offline` on Solo/Alone Spawn or unboosted hulls). If `Leap` aborts pre-flight, returns `held=true, active=false`, or fails to accelerate above sublight speed on Hop #1, **abort `Leap` immediately** and re-evaluate — do not loop `leap_to.py` or fall back to a slowboat. **NEVER** pass `--allow-overheated` when `internal >= 480 K` for multi-minute sunlit transits (only for `< 60 s` dashes *into verified shade*). Cool `< 200 K` in shade first. |
| **3** | **Sublight (`sublight_transit.py`)** | `ETA <= 300 s` (soft cap) or `<= 600 s` (hard cap on high-value hull) | See strict ETA bands below. Always run via `scripts/sublight_transit.py` so stall, overheat, and hostile checks run at ~0.5 Hz. |
| **4** | **Re-target or Cost-Benefit Reset** | Sublight `ETA > 600 s` (`> 10 min`) and Cast/Slingshot/Leap unavailable | **Do NOT slow-boat.** Pick a closer target (`< 25 km`), recover/fit `Leap`, reach a `Slingshot`, or execute a `self-destruct` cost-benefit reset if on a starter/low-value hull. |

### Sublight ETA Decision Bands

- **`<= 90 s`** (e.g., `<= 4–7 km`): Execute directly via `scripts/sublight_transit.py`.
- **`90 s – 300 s` (`1.5–5 min`, soft cap)**: Acceptable when Cast/Leap is unavailable (exiting a Crèche scrambler bubble, approaching a nearby rock/dock, or breaking hostile contact) AND thermal state is safe (`external < 450 K`, or in shade / `heat_watchdog.py` active).
- **`300 s – 600 s` (`5–10 min`, caution band)**: Justified **only** for high-value objectives on an invested hull (fitted Cast/Shield/valuable cargo) when no closer target exists. Must use `sublight_transit.py`.
- **`> 600 s` (`> 10 min`, HARD STOP)**: **Do NOT slow-boat.** Example: `207 km @ 45 m/s` takes **77 minutes**. `sublight_transit.py` refuses `ETA > 600 s` by default (exit code `2`, `status="eta_exceeded"`). Switch to Cast/Slingshot/Leap, pick a closer object, or self-destruct if on a fresh/low-value hull (`self-destruct` skill).

## 2. Loop Continuity Rules (Never Drop the Loop During Transit)

In long autonomous runs, emitting prose such as *"Waiting 300 s for arrival..."* after calling `fly_to` **without calling `schedule` or a blocking Loop 1 script in the same turn immediately terminates the agent turn** (forcing a Ralph Loop restart and context reset).

1. **Default to blocking Loop 1 scripts (`leap_to.py` / `sublight_transit.py`):** Run them inside `run_command`. They hold the turn open until arrival, stall, overheat, hostile lock, or timeout, returning structured JSON so the next step executes immediately without extra turns.
2. **If you ever use `schedule` instead of a Loop 1 script:**
   - **NEVER** finish a turn with *"Waiting ~Xs..."* / *"En route..."* text unless `schedule(DurationSeconds=...)` (or a blocking `run_command`) was called in that exact turn — including when waiting out shield or cast cooldowns, otherwise the agent/subagent goes idle prematurely mid-cooldown.
   - **Never** schedule waits `> 180 s` in direct sunlight (`external >= 200 K`) without `heat_watchdog.py` running (`heat` skill).
3. **Never bypass a `leap_to.py` abort with raw `fly_to` + long `schedule(...)` waits:** Whenever `leap_to.py` aborts (`missing_leap_boosters`, `leap_ineffective`, etc.), run `sublight_transit.py --eta-check-only` (respecting the `> 600 s` HARD STOP). Fit `Leap Booster`s on `facing: "y-"`, re-target a closer local rock, `Supply Dock` / `Supply Station` / `Access Dock`, or extra `Assembly` (`solo-spawn` skill), or execute a `self-destruct` reset to a Crèche Public Spawn if deadlocked.
4. **Never stack redundant long `fly_to` waits:** If `sublight_transit.py` reports `status="stalled"` (e.g., wedged inside `Creche 01` geometry for `25 s`), try at most 1–2 short lateral/upward backoffs (`<= 60 s`). If still wedged, immediately execute a `self-destruct` reset.

## 3. Loop 1 Script (`scripts/sublight_transit.py`)

```bash
# Check ETA before committing (no movement; exits 0 if <= 600s, exits 2 if > 600s)
python .agents/skills/transit/scripts/sublight_transit.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --stop-distance 500 --eta-check-only

# Guarded sublight transit to a ball_id (auto-aborts on stall, overheat, hostile lock, or ETA > 600s)
python .agents/skills/transit/scripts/sublight_transit.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --stop-distance 500 --max-seconds 300

# Tight marker / Slingshot field entry (stop_distance=10, disable go_around inside Creche)
python .agents/skills/transit/scripts/sublight_transit.py --character "<CHARACTER>" --ball-id "<BALL_ID>" --stop-distance 10 --no-go-around --max-seconds 180

# Guarded sublight transit to world coordinates
python .agents/skills/transit/scripts/sublight_transit.py --character "<CHARACTER>" --x <X> --y <Y> --z <Z> --stop-distance 250 --max-seconds 300
```

### Handling JSON `status` Results

| `status` | Exit Code | Meaning & Next Action |
|---|---|---|
| `arrived` | `0` | Within `stop_distance + 50 m`. `sublight_transit.py` zeros manual inputs and issues `stop()` on arrival to eliminate coast drift (unless `--eta-check-only` is set); proceed immediately (dock, mine, scan, cast, etc.). |
| `eta_exceeded` | `2` | `ETA > 600 s` (`10 min`). Do not slow-boat — use Cast/Slingshot/Leap, pick a closer target, or `self_destruct` if starter hull. (Override only in rare emergencies with `--force-long`.) |
| `stalled` | `1` | Distance failed to shrink by `>= 20 m` over `--stall-seconds` (default `25 s`). Back off `~500 m` with `--no-go-around`; if wedged in Crèche mesh after 2 attempts, `self_destruct`. |
| `overheated` | `1` | `internal >= 470 K` or Shell `heat` triggered. Abort transit, immediately fly/Leap to nearest umbra (`Shocked Ingot` / `Access Dock`) or pop a `Thermal Salve`. |
| `hostile_abort` | `1` | An NPC/ship is `targeting_me` or `attacking_me`. Assess threat (`combat` skill), burn away, or `Leap` clear. |
| `timeout` | `1` | Reached `--max-seconds` without arriving. Re-evaluate remaining ETA vs. Leap/Cast/reset before re-running. |
| `no_ship` | `1` | Ship destroyed during transit; enter `respawn` loop immediately. |

## 4. Guarded Cast & Interstellar Deploy-Cast Script (`scripts/cast_transit.py`)

Use `scripts/cast_transit.py` for Stargate hops through small systems (auto-doglegs around Suns obstructing the direct gate-to-gate segment) and for `Torch Ejector` (`deploy_cast`) interstellar casts:

```bash
# Check Sun clearance on direct paths to all Stargates in the current system
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" check

# Sun-safe cast to a Stargate (auto-doglegs if occluded), approach, and jump
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" transit-hop --gate "<DEST_SYSTEM>"

# Multi-gate route with transit prep (cargo refuel + offline idle modules), fuel floor, and hot-system guard
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" route --gates "SYS1,SYS2" --fuel-floor-kg 870 --prepare-transit --sync

# Rank candidate interstellar deploy_cast targets / Caustic exits (skips 0.0 ly parent; includes UI torch estimates)
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" sweep-deploy --lanterns 3

# Offline Deploy-mode spread & Torch-count estimator (N=3..12, no game client required)
python .agents/skills/transit/scripts/cast_transit.py estimate-torches --distance-ly 30.0 --bubble-ls 3000.0

# Read-only Torch Ejector quote enforcing the Caustic bubble-size gate (exit 0=safe, 2=blocked)
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" quote-deploy --system "<SYSTEM>" --lanterns 3

# Execute guarded Torch Ejector cast (enforces Golden Reserve --min-reserve-torches 3 for unvisited/risky targets)
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" deploy-cast --system "<SYSTEM>" --lanterns 3

# Probe or execute an open-space escape hop (checks 0° heading, then 5 orthogonal vectors)
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" escape-hop --distance-km 1000 --quote-only
python .agents/skills/transit/scripts/cast_transit.py --character "<CHARACTER>" escape-hop --distance-km 1000 --exit-cast-hud
```

`cast_transit.py` automatically logs every Cast (`cast-gate`, `cast-point`, `transit-hop`, `route`, `escape-hop`, and `deploy-cast`) as an OPSEC-safe row in gitignored `docs/fuel-consumption.md` (sanitizing raw coordinates, `#XX-XXXX` callsigns, and item IDs; logging failures never abort a cast), logs exact 3D start/landing coordinates in gitignored `docs/location_history.md`, and runs a best-effort post-Cast `trilaterate.py snapshot` + `solve` into `data/memory.db`. For direct MCP `cast_commit`, `deploy_cast`, or static `Slingshot` casts executed outside `cast_transit.py`, append matching rows via:

```bash
python .agents/skills/transit/scripts/cast_transit.py log-cast \
  --scope intra --route "<SYSTEM>: site -> site" --distance "120.5 Gm (402.0 LS)" \
  --mass "250.4 t (payload 45.0 t)" --fuel-type "D-Fuel (3 bays)" \
  --mode "2x fitted" --quoted-fuel "97.5 (open 66.5 + travel 31.0)" \
  --actual-burn "99.1 (1200.0 -> 1100.9)" --factors "charge_s=26; ext=40K; arr=1.0"

python .agents/skills/transit/scripts/cast_transit.py log-location \
  --scope intra --origin-system "<SYS>" --dest-system "<SYS>" --route "<LABEL>" \
  --start-pos "[x, y, z]" --land-pos "[x, y, z]" \
  --delta-distance "120.5 Gm (401.9 LS)" --quoted-spread "4.0 m" --notes "ok"
```

`cast_transit.py` automatically paginates `list_cast_targets` past 60 targets (`offset` / `truncated`), clears stale routes (`clear_route`) before `add_waypoint` (tolerating `WaypointAlreadySet`), runs `check_route_sun_clearance` and auto-doglegs around Suns for **both** `cast-gate` and open-space `cast-point` (`--force-dogleg` / `--dogleg-offset-gm` supported, preventing `99%`-short breaks next to a star during base returns), chooses the **shortest** dip-free Sun dogleg (avoiding `> 2,000 Gm` Power-Wall detours), and re-issues `cast_plot(..., align=True)` if onboard alignment stalls (`plot.off_rad` stops decreasing over ~4 s). For custom Cast loops, poll `get_cast_status().plot.aligned == true` (not `ready`) and wait until `get_cast_quote().settle_left_s == 0` before `cast_commit()` (`RefuseSettling` otherwise). `escape-hop` separates ship-level blockers (`fuel_short`, `no_generator`, `over_capacity`, `walled`, `settle_left_s`, `cooldown_s`, thermal limit) from directional blockers (`warning`, `arrival <= 0`, `castable: false`), tries an emergency cargo `refuel` on `fuel_short` (unless `--no-refuel`), and optionally clears Cast HUD mode via `ready_module` toggle (`--exit-cast-hud`, also available on `cast-gate` and `cast-point`).

Safety gates enforced by `quote-deploy` / `deploy-cast` (exit code `2` without touching cargo Torches):
- `refused_invalid_kit`: rejects `lanterns != 3` (the game requires strictly `lanterns=3` when `cargo_torches >= 3`, or fails with `not_the_kit`).
- `refused_insufficient_cargo_torches`: checks `list_cargo()` before quoting so `< 3` cargo Torches fails cleanly instead of returning `not_the_kit`.
- `refused_golden_reserve`: enforces `--min-reserve-torches 3` when firing at an unvisited or `spread_ratio > 0.25` target (visited safe catch systems like a visited `>= 35,000 LS` catch system remain allowed even on the final `3` Torches; override only with `--allow-last-shot`).
- `ray_obstructed` / `ray_obstructed_spread_anomaly`: blocks when `break_chance > 0` (even `1e-15`, which inflates spread `1,400×–8,000×`) OR when `landing_spread > 10 × (3.0e-6 × distance_m)` clear-ray baseline (catches `break_chance: None` obstructed outliers). Bypass intervening stars (`~12–20 ly` off the ray) via free NPC stargate hops.
- `leap_to.py` guards: `--hostile-range-m 80000` ignores stale `targeting_me` phantom locks past `80 km` (`attacking_me` always aborts); `--max-obstacles 3` aborts cleanly with `obstacle_blocked` instead of looping inside an asteroid tube; omitting `--max-seconds` auto-sizes timeout from distance.
- `caustic_overshoot_risk`: `landing_spread > max_spread_ratio (0.20) × destination_LS × 0.2998 Gm` (conservative default absorbing observed `4–5×` tail landing offsets inside visited bubbles).
- `unvisited_destination_size_placeholder` *(warning)*: emitted when `destination_visited == false` or `get_map_info` lacks `body`/`celestials`, because unvisited `LS` values are inflated placeholders that can shrink `> 4×` on arrival (e.g., `~35,000 LS → ~8,000 LS`).
- `caustic_zero_ly_trap`: blocks `deploy_cast` from a Caustic system to its `0.0 ly` parent (executes `within_system: true` without leaving the Caustic).
- `displacement_shield_active` / `displacement_shield_cooldown`: blocks `deploy_cast` while `Displacement Shield` (`99034`) is `active` or in its `~70 s` post-deactivation `cooldown` (`list_abilities()`), preventing `"The Cast Torch formation fizzled: The Displacement Shield holds this ship still"` from permanently expending cargo Torches.
- `refused_insufficient_charged_torches` & `refused_cap_recharge_timeout`: sorts `charge_torches().torches` by `charge` descending (non-contiguous indices are charged in cargo!), automatically runs up to 3 follow-up `charge_torches(lantern_ids=...)` top-up passes so low-Cap (`2×`) hulls fill Torches to `100%` `capacity` (tracked in `charge_passes`), and polls BOTH `get_vitals().capacitor` and `get_cast_quote().charge_held >= charge_need + 10.0` before calling `deploy_cast` (preventing `RefuseReachCharge`).
- **Ghost Protocol `deploy_cast` limit vs. live UI multi-Torch scaling (`N = 3..12`) & `D-Reactor` + `Torch Ejector` + `Locus`:** Ghost Protocol locks `deploy_cast` to `maxItems: 3` (`deployable == 3`, fixed `53.6 m` ring, `3.000e-6 × d` MCP spread) and exposes no command, reviewed `press_key`, or `get_cast_status()` visibility for the client's Deploy placement overlay. In the live client UI's Deploy placement mode, operators can place up to **`12` Torches** (hard UI cap, mass- and distance-independent), narrowing landing spread by an exact closed-form law verified across multiple interstellar distances (`~56 ly` and `~93 ly`) and a `-9.5%` mass delta (`0 LS` spread change): `Spread_UI(d, N) = 4.842e-6 * d / sqrt((N-1)(N-2)/2) = 1.614 * Spread_MCP(d, 3) / sqrt((N-1)(N-2)/2)` (`7.42×` tighter at `N = 12`; mass only scales Deploy `energy`/`charge_need` linearly while Deploy `heat_k` stays flat). Live Caustic landing calibration confirmed a `~2.9×` UI tail landing relative to displayed `N = 12` spread, matching the conservative `~3×` UI / `~5×` MCP margin. Use `cast_transit.py estimate-torches --distance-ly <LY> [--bubble-ls <LS>]` offline — `quote-deploy` and `sweep-deploy` now embed `torch_estimate` (`recommended_torches`, `ui_spread_3_ls`, `ui_spread_12_ls`, `achievable_in_ui`, `landing_confidence_3`, `landing_confidence_12`). Live `D-Reactor` (`18.56 MW`) tests proved `D-Reactor` completely clears `wall_mw` with zero extra idle burn, but pure hull-fitted interstellar casts still bill massive fuel/caps (`~15.2 t` D-Fuel / `~1.76 GJ` at `~25.5 ly` at `8.29e-6 × d` spread — `2.76×` worse than `deploy_cast`!) and adding a 4th fitted `Cast Torch` collapses `fathom` `~300×` (`4,700×–15,525×` worse spread). Pair a **`D-Reactor`** with a **`Torch Ejector` (`r318`)** and a **`Locus` (`99418`, `r355`)** rather than brute-forcing `deploy_cast` from an `Emergency Generator` hull into `< 1,500 LS` 1-planet systems.
- `low_arrival`, `walled`, `thermal_limit`, `not_castable`, and `missing_destination_size`.
- If a cast still lands in a `Caustic ########` system (`status="caustic_landing"`, exit code `1`), first sweep `list_known_systems()` for a clear backward-hemisphere non-`0.0 ly` visited catch system (`break_chance: None`, `landing_spread <= 0.20 × real_bubble`, live-verified escape); only if all exits are ray-obstructed (`614×–2,430×`) or small/unvisited, preserve the ship under `Displacement Shield` for a `Locus` catch-gate rescue, or run `self_destruct` → `sever_connection` → `respawn_at` (live-verified clean in Cycle 8; see `self-destruct` skill).
