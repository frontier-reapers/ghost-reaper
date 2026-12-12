"""Unit tests for the 3D trilateration solver."""

from __future__ import annotations

import math
import subprocess
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / ".agents" / "skills" / "trilateration" / "scripts"))

from trilaterate import _connect, record_measurement, solve_system, trilaterate_3d


def _dist(a: tuple[float, float, float], b: tuple[float, float, float]) -> float:
    return math.sqrt((a[0] - b[0]) ** 2 + (a[1] - b[1]) ** 2 + (a[2] - b[2]) ** 2)


def test_insufficient_points() -> None:
    res = trilaterate_3d([(0, 0, 0, 1000), (2000, 0, 0, 1000), (0, 2000, 0, 1000)])
    assert res["status"] == "insufficient_data"


def test_coplanar_rejected() -> None:
    target = (5000.0, 3000.0, 4000.0)
    # All observers on z=0 plane -> mirror ambiguity -> must reject
    obs = [(0.0, 0.0, 0.0), (10000.0, 0.0, 0.0), (0.0, 10000.0, 0.0), (10000.0, 10000.0, 0.0)]
    meas = [(x, y, z, _dist((x, y, z), target)) for x, y, z in obs]
    res = trilaterate_3d(meas)
    assert res["status"] == "weak_geometry"


def test_eve_scale_3d_trilateration() -> None:
    base = (2.17e11, -2.8e10, -2.06e11)
    target = (base[0] + 61000.0, base[1] - 14500.0, base[2] + 32000.0)
    offsets = [
        (0.0, 0.0, 0.0),
        (25000.0, 0.0, 0.0),
        (0.0, 25000.0, 0.0),
        (0.0, 0.0, 25000.0),
        (15000.0, -18000.0, 12000.0),
    ]
    meas = [
        (base[0] + dx, base[1] + dy, base[2] + dz, _dist((base[0] + dx, base[1] + dy, base[2] + dz), target))
        for dx, dy, dz in offsets
    ]
    res = trilaterate_3d(meas)
    assert res["status"] == "confident"
    assert res["rms_error_m"] < 1.0
    for est_c, true_c in zip(res["position"], target):
        assert abs(est_c - true_c) < 1.0


def test_solve_system_persists_confident_fix(tmp_path: Path) -> None:
    db_path = tmp_path / "trilat.db"
    conn = _connect(db_path)
    base = (2.17e11, -2.8e10, -2.06e11)
    target = (base[0] + 61000.0, base[1] - 14500.0, base[2] + 32000.0)
    offsets = [
        (0.0, 0.0, 0.0),
        (25000.0, 0.0, 0.0),
        (0.0, 25000.0, 0.0),
        (0.0, 0.0, 25000.0),
    ]
    for dx, dy, dz in offsets:
        ox, oy, oz = base[0] + dx, base[1] + dy, base[2] + dz
        inserted = record_measurement(
            conn,
            solar_system_id="30000001",
            solar_system_name="SYS-001",
            target_id="9223372036831012956",
            target_kind="site",
            target_name="Test Site",
            obs_x=ox,
            obs_y=oy,
            obs_z=oz,
            distance_m=_dist((ox, oy, oz), target),
            character_name="Tester",
        )
        assert inserted is True
    conn.close()

    res = solve_system(db_path, system_id="30000001")
    assert res["targets_checked"] == 1
    assert res["results"][0]["status"] == "confident"


def test_trilaterate_snapshot_accepts_program_flag() -> None:
    script = REPO_ROOT / ".agents" / "skills" / "trilateration" / "scripts" / "trilaterate.py"
    proc = subprocess.run(
        [sys.executable, str(script), "snapshot", "--help"],
        capture_output=True,
        text=True,
        check=False,
    )
    assert proc.returncode == 0
    assert "--program" in proc.stdout
