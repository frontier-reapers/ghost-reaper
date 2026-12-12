#!/usr/bin/env python3
"""3D distance-measurement collector and confidence-gated trilateration solver.

Stores observer-to-target distance measurements in the shared SQLite MemoryDB
(`data/memory.db`) and only commits solved 3D positions once >= 4 non-coplanar
measurements yield a well-conditioned, low-residual solution.
"""

from __future__ import annotations

import argparse
import json
import math
import sqlite3
import sys
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

REPO_ROOT = Path(__file__).resolve().parents[4]
sys.path.insert(0, str(REPO_ROOT))
sys.path.insert(0, str(REPO_ROOT / ".agents" / "skills" / "pilot" / "scripts"))

from dashboard.db import DEFAULT_DB_PATH, MemoryDB

TRILAT_SCHEMA_SQL = """
PRAGMA journal_mode = WAL;
PRAGMA busy_timeout = 5000;

CREATE TABLE IF NOT EXISTS trilateration_measurements (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    solar_system_id TEXT NOT NULL,
    solar_system_name TEXT,
    target_id TEXT NOT NULL,
    target_kind TEXT NOT NULL,
    target_name TEXT,
    obs_x REAL NOT NULL,
    obs_y REAL NOT NULL,
    obs_z REAL NOT NULL,
    distance_m REAL NOT NULL,
    character_name TEXT,
    observed_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_trilat_meas_target
    ON trilateration_measurements(solar_system_id, target_id);

CREATE TABLE IF NOT EXISTS trilateration_solutions (
    solar_system_id TEXT NOT NULL,
    target_id TEXT NOT NULL,
    solar_system_name TEXT,
    target_kind TEXT NOT NULL,
    target_name TEXT,
    est_x REAL NOT NULL,
    est_y REAL NOT NULL,
    est_z REAL NOT NULL,
    rms_error_m REAL NOT NULL,
    measurement_count INTEGER NOT NULL,
    confidence TEXT NOT NULL,
    solved_at TEXT NOT NULL,
    PRIMARY KEY (solar_system_id, target_id)
);
"""


def _utc_now() -> str:
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _connect(db_path: Path) -> sqlite3.Connection:
    db_path.parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(str(db_path), timeout=10.0)
    conn.row_factory = sqlite3.Row
    conn.executescript(TRILAT_SCHEMA_SQL)
    return conn


def _dist3(a: tuple[float, float, float], b: tuple[float, float, float]) -> float:
    return math.sqrt((a[0] - b[0]) ** 2 + (a[1] - b[1]) ** 2 + (a[2] - b[2]) ** 2)


def _solve_3x3(A: list[list[float]], b: list[float]) -> list[float] | None:
    """Solve 3x3 linear system Ax = b with partial pivoting. Returns None if singular."""
    M = [row[:] + [b[i]] for i, row in enumerate(A)]
    for col in range(3):
        pivot = max(range(col, 3), key=lambda r: abs(M[r][col]))
        if abs(M[pivot][col]) < 1e-18:
            return None
        if pivot != col:
            M[col], M[pivot] = M[pivot], M[col]
        piv = M[col][col]
        for j in range(col, 4):
            M[col][j] /= piv
        for r in range(3):
            if r == col:
                continue
            factor = M[r][col]
            for j in range(col, 4):
                M[r][j] -= factor * M[col][j]
    return [M[0][3], M[1][3], M[2][3]]


def _det3(M: list[list[float]]) -> float:
    return (
        M[0][0] * (M[1][1] * M[2][2] - M[1][2] * M[2][1])
        - M[0][1] * (M[1][0] * M[2][2] - M[1][2] * M[2][0])
        + M[0][2] * (M[1][0] * M[2][1] - M[1][1] * M[2][0])
    )


def trilaterate_3d(
    measurements: list[tuple[float, float, float, float]],
    *,
    min_points: int = 4,
    min_baseline_m: float = 500.0,
) -> dict[str, Any]:
    """Attempt 3D trilateration from [(x, y, z, d), ...].

    Returns a status dict with `status` in:
      - `insufficient_data` (< min_points)
      - `weak_geometry` (collinear / coplanar / tiny baseline)
      - `low_confidence` (converged but RMS residual too large)
      - `confident` (passed geometry and residual gates)
    """
    n = len(measurements)
    if n < min_points:
        return {
            "status": "insufficient_data",
            "measurement_count": n,
            "needed": min_points,
        }

    # Shift coordinates relative to first observer for numerical stability (EVE coords ~1e11 m)
    x0, y0, z0, d0 = measurements[0]
    pts = [(x - x0, y - y0, z - z0, d) for (x, y, z, d) in measurements]

    # Check baseline spread & 3D non-coplanarity via normalized covariance matrix
    max_baseline = max(
        _dist3((pts[i][0], pts[i][1], pts[i][2]), (pts[j][0], pts[j][1], pts[j][2]))
        for i in range(n)
        for j in range(i + 1, n)
    )
    if max_baseline < min_baseline_m:
        return {
            "status": "weak_geometry",
            "reason": f"max baseline {max_baseline:.1f} m < {min_baseline_m:.1f} m",
            "measurement_count": n,
            "max_baseline_m": round(max_baseline, 1),
        }

    # Linearized normal equations from sphere-difference equations (i = 1..n-1):
    #   2*(xi)*px + 2*(yi)*py + 2*(zi)*pz = xi^2 + yi^2 + zi^2 + d0^2 - di^2
    # Scale by max_baseline so condition checks are dimensionless.
    S = max_baseline
    ata = [[0.0, 0.0, 0.0] for _ in range(3)]
    atb = [0.0, 0.0, 0.0]
    for xi, yi, zi, di in pts[1:]:
        a = [2.0 * xi / S, 2.0 * yi / S, 2.0 * zi / S]
        rhs = (xi * xi + yi * yi + zi * zi + d0 * d0 - di * di) / (S * S)
        for r in range(3):
            atb[r] += a[r] * rhs
            for c in range(3):
                ata[r][c] += a[r] * a[c]

    trace = ata[0][0] + ata[1][1] + ata[2][2]
    det = _det3(ata)
    # Dimensionless non-coplanarity metric: det / (trace/3)^3 in [0, 1]
    scale_cube = (trace / 3.0) ** 3 if trace > 0 else 0.0
    det_ratio = abs(det) / scale_cube if scale_cube > 0 else 0.0
    if det_ratio < 1e-4:
        return {
            "status": "weak_geometry",
            "reason": f"observer points nearly coplanar/collinear (det_ratio={det_ratio:.2e})",
            "measurement_count": n,
            "max_baseline_m": round(max_baseline, 1),
            "det_ratio": det_ratio,
        }

    sol_scaled = _solve_3x3(ata, atb)
    if sol_scaled is None:
        return {
            "status": "weak_geometry",
            "reason": "singular linearized normal matrix",
            "measurement_count": n,
        }

    px, py, pz = sol_scaled[0] * S, sol_scaled[1] * S, sol_scaled[2] * S

    # Nonlinear Gauss-Newton refinement on exact Euclidean distance residuals
    for _ in range(25):
        jtj = [[0.0, 0.0, 0.0] for _ in range(3)]
        jtr = [0.0, 0.0, 0.0]
        for xi, yi, zi, di in pts:
            dx, dy, dz = px - xi, py - yi, pz - zi
            r_est = math.sqrt(dx * dx + dy * dy + dz * dz)
            if r_est < 1e-6:
                continue
            res = r_est - di
            J = [dx / r_est, dy / r_est, dz / r_est]
            for r in range(3):
                jtr[r] += J[r] * res
                for c in range(3):
                    jtj[r][c] += J[r] * J[c]
        step = _solve_3x3(jtj, [-v for v in jtr])
        if step is None:
            break
        px += step[0]
        py += step[1]
        pz += step[2]
        if math.sqrt(step[0] ** 2 + step[1] ** 2 + step[2] ** 2) < 1e-3:
            break

    residuals = [
        abs(math.sqrt((px - xi) ** 2 + (py - yi) ** 2 + (pz - zi) ** 2) - di)
        for (xi, yi, zi, di) in pts
    ]
    rms = math.sqrt(sum(r * r for r in residuals) / n)
    mean_d = sum(d for (_, _, _, d) in pts) / n
    max_allowed_rms = max(500.0, 0.005 * mean_d)

    est = (x0 + px, y0 + py, z0 + pz)
    confident = rms <= max_allowed_rms
    return {
        "status": "confident" if confident else "low_confidence",
        "position": [round(est[0], 2), round(est[1], 2), round(est[2], 2)],
        "rms_error_m": round(rms, 2),
        "max_allowed_rms_m": round(max_allowed_rms, 2),
        "measurement_count": n,
        "max_baseline_m": round(max_baseline, 1),
        "det_ratio": round(det_ratio, 6),
    }


def record_measurement(
    conn: sqlite3.Connection,
    *,
    solar_system_id: str,
    solar_system_name: str | None,
    target_id: str,
    target_kind: str,
    target_name: str | None,
    obs_x: float,
    obs_y: float,
    obs_z: float,
    distance_m: float,
    character_name: str | None = None,
    dedup_radius_m: float = 50.0,
) -> bool:
    """Insert a measurement unless an existing one for this target is within dedup_radius_m."""
    existing = conn.execute(
        "SELECT obs_x, obs_y, obs_z FROM trilateration_measurements WHERE solar_system_id = ? AND target_id = ?",
        (str(solar_system_id), str(target_id)),
    ).fetchall()
    for row in existing:
        if _dist3((obs_x, obs_y, obs_z), (row["obs_x"], row["obs_y"], row["obs_z"])) < dedup_radius_m:
            return False

    conn.execute(
        """
        INSERT INTO trilateration_measurements (
            solar_system_id, solar_system_name, target_id, target_kind, target_name,
            obs_x, obs_y, obs_z, distance_m, character_name, observed_at
        ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
        """,
        (
            str(solar_system_id),
            solar_system_name,
            str(target_id),
            target_kind,
            target_name,
            float(obs_x),
            float(obs_y),
            float(obs_z),
            float(distance_m),
            character_name,
            _utc_now(),
        ),
    )
    conn.commit()
    return True


def cmd_snapshot(args: argparse.Namespace) -> int:
    from aoo import call

    c = lambda cmd, params=None: call(
        cmd,
        params,
        character=args.character,
        program=getattr(args, "program", None),
        timeout=20.0,
    )
    ship = c("get_ship_state")
    if not ship.get("in_space") or not ship.get("position"):
        print(json.dumps({"error": "ship not in space or no position"}))
        return 1

    ox, oy, oz = ship["position"]
    sys_map = c("get_system_map")
    sid = str(sys_map.get("solar_system_id") or ship.get("solar_system_id"))
    sname = sys_map.get("solar_system_name") or sid

    conn = _connect(Path(args.db))
    recorded = 0
    skipped = 0

    # Record sites (no coordinates returned by list_sites, only distance!)
    for site in c("list_sites").get("sites", []):
        if site.get("site_id") is not None and site.get("distance") is not None:
            ok = record_measurement(
                conn,
                solar_system_id=sid,
                solar_system_name=sname,
                target_id=str(site["site_id"]),
                target_kind="site",
                target_name=site.get("kind") or "Site",
                obs_x=ox,
                obs_y=oy,
                obs_z=oz,
                distance_m=float(site["distance"]),
                character_name=args.character,
            )
            recorded += int(ok)
            skipped += int(not ok)

    # Record unresolved scan signatures
    try:
        for sig in c("list_signatures").get("signatures", []):
            if sig.get("scan_id") is not None and sig.get("distance") is not None:
                ok = record_measurement(
                    conn,
                    solar_system_id=sid,
                    solar_system_name=sname,
                    target_id=str(sig["scan_id"]),
                    target_kind="signature",
                    target_name=sig.get("title") or "Signature",
                    obs_x=ox,
                    obs_y=oy,
                    obs_z=oz,
                    distance_m=float(sig["distance"]),
                    character_name=args.character,
                )
                recorded += int(ok)
                skipped += int(not ok)
    except Exception:
        pass

    conn.close()
    print(
        json.dumps(
            {
                "solar_system_id": sid,
                "solar_system_name": sname,
                "observer_position": [round(ox, 1), round(oy, 1), round(oz, 1)],
                "recorded": recorded,
                "skipped_duplicate_vantage": skipped,
            },
            indent=2,
        )
    )
    return 0


def cmd_record(args: argparse.Namespace) -> int:
    conn = _connect(Path(args.db))
    ok = record_measurement(
        conn,
        solar_system_id=str(args.system_id),
        solar_system_name=args.system_name,
        target_id=str(args.target_id),
        target_kind=args.target_kind,
        target_name=args.target_name,
        obs_x=args.obs_x,
        obs_y=args.obs_y,
        obs_z=args.obs_z,
        distance_m=args.distance,
        character_name=args.character,
    )
    conn.close()
    print(json.dumps({"recorded": ok, "target_id": str(args.target_id)}))
    return 0


def solve_system(
    db_path: Path | str = DEFAULT_DB_PATH,
    *,
    system_id: str | int | None = None,
    min_points: int = 4,
) -> dict[str, Any]:
    """Attempt 3D trilateration on tracked targets and persist confident fixes."""
    resolved_db = Path(db_path)
    conn = _connect(resolved_db)
    mem_db = MemoryDB(resolved_db)

    where = "WHERE solar_system_id = ?" if system_id is not None else ""
    params = (str(system_id),) if system_id is not None else ()
    targets = conn.execute(
        f"""
        SELECT DISTINCT solar_system_id, solar_system_name, target_id, target_kind, target_name
        FROM trilateration_measurements {where}
        ORDER BY solar_system_id, target_id
        """,
        params,
    ).fetchall()

    results = []
    for t in targets:
        rows = conn.execute(
            """
            SELECT obs_x, obs_y, obs_z, distance_m
            FROM trilateration_measurements
            WHERE solar_system_id = ? AND target_id = ?
            """,
            (t["solar_system_id"], t["target_id"]),
        ).fetchall()
        meas = [(r["obs_x"], r["obs_y"], r["obs_z"], r["distance_m"]) for r in rows]
        res = trilaterate_3d(meas, min_points=min_points)
        entry = {
            "solar_system_id": t["solar_system_id"],
            "solar_system_name": t["solar_system_name"],
            "target_id": t["target_id"],
            "target_kind": t["target_kind"],
            "target_name": t["target_name"],
            **res,
        }
        results.append(entry)

        if res["status"] == "confident":
            px, py, pz = res["position"]
            conn.execute(
                """
                INSERT INTO trilateration_solutions (
                    solar_system_id, target_id, solar_system_name, target_kind, target_name,
                    est_x, est_y, est_z, rms_error_m, measurement_count, confidence, solved_at
                ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
                ON CONFLICT(solar_system_id, target_id) DO UPDATE SET
                    est_x=excluded.est_x, est_y=excluded.est_y, est_z=excluded.est_z,
                    rms_error_m=excluded.rms_error_m, measurement_count=excluded.measurement_count,
                    confidence=excluded.confidence, solved_at=excluded.solved_at
                """,
                (
                    t["solar_system_id"],
                    t["target_id"],
                    t["solar_system_name"],
                    t["target_kind"],
                    t["target_name"],
                    px,
                    py,
                    pz,
                    res["rms_error_m"],
                    res["measurement_count"],
                    "confident",
                    _utc_now(),
                ),
            )
            conn.commit()
            mem_db.create_memory(
                title=f"Trilaterated {t['target_kind']}: {t['target_name']} ({t['solar_system_name'] or t['solar_system_id']})",
                content=(
                    f"Target {t['target_id']} ({t['target_kind']}: {t['target_name']}) solved at "
                    f"x={px:.1f}, y={py:.1f}, z={pz:.1f} (RMS={res['rms_error_m']:.1f} m, "
                    f"n={res['measurement_count']}, baseline={res['max_baseline_m']:.0f} m)."
                ),
                category="intel",
                key=f"trilat:{t['solar_system_id']}:{t['target_id']}",
                solar_system_id=t["solar_system_id"],
                solar_system_name=t["solar_system_name"],
                character_name="shared",
                tags=["trilateration", t["target_kind"], (t["solar_system_name"] or "").lower()],
                confidence="inferred",
            )

    conn.close()
    return {"targets_checked": len(results), "results": results}


def cmd_solve(args: argparse.Namespace) -> int:
    output = solve_system(args.db, system_id=args.system_id, min_points=args.min_points)
    print(json.dumps(output, indent=2))
    return 0


def cmd_status(args: argparse.Namespace) -> int:
    conn = _connect(Path(args.db))
    where = "WHERE solar_system_id = ?" if args.system_id else ""
    params = (str(args.system_id),) if args.system_id else ()
    counts = conn.execute(
        f"""
        SELECT solar_system_id, solar_system_name, target_id, target_kind, target_name, COUNT(*) AS n
        FROM trilateration_measurements {where}
        GROUP BY solar_system_id, target_id
        ORDER BY n DESC, target_id
        """,
        params,
    ).fetchall()
    solved = conn.execute(
        f"SELECT * FROM trilateration_solutions {where}",
        params,
    ).fetchall()
    conn.close()
    print(
        json.dumps(
            {
                "tracked_targets": len(counts),
                "solved_confident": len(solved),
                "targets": [dict(r) for r in counts],
                "solutions": [dict(r) for r in solved],
            },
            indent=2,
        )
    )
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="3D distance measurement & trilateration tool.")
    parser.add_argument("--db", default=str(DEFAULT_DB_PATH), help="Path to SQLite MemoryDB")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_snap = sub.add_parser("snapshot", help="Record distances to all sites & signatures from live ship")
    p_snap.add_argument("--character", required=True, help="Character name")
    p_snap.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")

    p_rec = sub.add_parser("record", help="Record a single manual distance measurement")
    p_rec.add_argument("--system-id", required=True)
    p_rec.add_argument("--system-name", default=None)
    p_rec.add_argument("--target-id", required=True)
    p_rec.add_argument("--target-kind", required=True)
    p_rec.add_argument("--target-name", default=None)
    p_rec.add_argument("--obs-x", type=float, required=True)
    p_rec.add_argument("--obs-y", type=float, required=True)
    p_rec.add_argument("--obs-z", type=float, required=True)
    p_rec.add_argument("--distance", type=float, required=True)
    p_rec.add_argument("--character", default=None)

    p_solve = sub.add_parser("solve", help="Attempt 3D trilateration on targets with enough measurements")
    p_solve.add_argument("--system-id", default=None)
    p_solve.add_argument("--min-points", type=int, default=4)

    p_stat = sub.add_parser("status", help="Show measurement counts and solved positions")
    p_stat.add_argument("--system-id", default=None)

    args = parser.parse_args()
    if args.cmd == "snapshot":
        return cmd_snapshot(args)
    if args.cmd == "record":
        return cmd_record(args)
    if args.cmd == "solve":
        return cmd_solve(args)
    if args.cmd == "status":
        return cmd_status(args)
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
