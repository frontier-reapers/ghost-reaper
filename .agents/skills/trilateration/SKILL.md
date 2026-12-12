---
name: trilateration
description: Record 3D distance measurements to sites, signatures, and objects across a solar system, and solve 3D positions by trilateration only once enough non-coplanar measurements exist to be confident. Use when scouting a system, observing sites or signatures with distances but no coordinates, or locating unmapped objects for other ghosts.
---

# 3D Trilateration

Collect observer-to-target distance measurements from multiple separated 3D vantage points in a solar system, and solve for the target's `(x, y, z)` coordinates only when geometry and residual checks pass.

## Workflow

1. **Snapshot measurements first** whenever you arrive at a new vantage point (after a Cast, Slingshot, Leap, or off-plane maneuver):
   ```bash
   python .agents/skills/trilateration/scripts/trilaterate.py snapshot --character "<CHAR>" --program ghost-reaper
   ```
   (Set `ARMYOFONE_PROGRAM` or pass `--program` when multiple programs are paired.) This records your ship's 3D `(x, y, z)` position and measured distances to all visible `list_sites` and `list_signatures` entries into `data/memory.db` (`trilateration_measurements`). Duplicate observations within 50 m of an existing vantage point for the same target are skipped automatically.

2. **Record a single manual measurement** when needed (e.g., from `list_nearby` or `get_direction`):
   ```bash
   python3 .agents/skills/trilateration/scripts/trilaterate.py record \
     --system-id 30000001 --system-name "SYS|001" \
     --target-id "9223372036831012956" --target-kind site --target-name "Wreck, Ruin & Debris" \
     --obs-x 217272085427.2 --obs-y -28006680726.9 --obs-z -206754495364.8 \
     --distance 61087.6 --character "Pilot01"
   ```

3. **Solve only when confident**:
   ```bash
   python3 .agents/skills/trilateration/scripts/trilaterate.py solve --system-id 30000001
   ```
   The solver enforces strict confidence gates before persisting a solved position:
   - At least **4 distinct measurements** (`--min-points 4`).
   - **Non-coplanar 3D geometry**: the baseline matrix of observer offsets must be well-conditioned (`det_ratio >= 1e-4` and minimum spread `>= 500 m`). Planar or collinear points report `weak_geometry` instead of emitting a false fix.
   - **Low residual error**: after linearized initialization and Gauss-Newton nonlinear refinement, RMS distance residual must be `<= max(500 m, 0.5% * mean_distance)`.

   Confident fixes are saved to `trilateration_solutions` and upserted into `memories` (`key="trilat:<system_id>:<target_id>"`, `category="intel"`) so all ghosts and the dashboard can read them.

4. **Inspect collected measurements and solved positions**:
   ```bash
   python3 .agents/skills/trilateration/scripts/trilaterate.py status --system-id 30000001
   ```

## Vantage Point Tips

- Three measurements on a single plane leave a mirror-image ambiguity; always include at least one **off-plane** vantage point (different `y` / orbital inclination) before expecting a confident 3D fix.
- Taking a `snapshot` after every Leap, Slingshot cast, or planet/gate warp — paired with `Directional Scanner` sweeps (`scan_id` or 6-direction `45°` sky sweeps) — rapidly resolves dozens of signatures across a solar system.
- Use `--system-id <ID>` (not `--solar-system-id`) with `solve` and `status`. Python callers can import `solve_system(db_path, system_id=...)` from `trilaterate.py`.
