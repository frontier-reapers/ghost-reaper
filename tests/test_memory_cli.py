"""Unit tests for the shared MemoryDB CLI helper (.agents/skills/pilot/scripts/memory.py)."""

from __future__ import annotations

import json
import sys
from pathlib import Path

import pytest

SCRIPTS_DIR = Path(__file__).resolve().parent.parent / ".agents" / "skills" / "pilot" / "scripts"
sys.path.insert(0, str(SCRIPTS_DIR))

import memory as memory_cli  # noqa: E402


def _run_cli(argv: list[str], capsys: pytest.CaptureFixture[str]) -> tuple[int, str, str]:
    rc = memory_cli.main(argv)
    captured = capsys.readouterr()
    return rc, captured.out, captured.err


def test_memory_cli_add_upsert_get_list_update_delete(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    db_path = str(tmp_path / "memory.db")

    # Add with key and comma-separated tags
    rc, out, err = _run_cli(
        [
            "add",
            "--db",
            db_path,
            "--category",
            "intel",
            "--key",
            "status:Pilot01:uv3_911",
            "--title",
            "Pilot01 in UV3|911",
            "--content",
            "Parked in 76 K shade.",
            "--system-id",
            "30020687",
            "--system-name",
            "UV3|911",
            "--character",
            "Pilot01",
            "--tags",
            "shade, cast-ready , ",
            "--json",
        ],
        capsys,
    )
    assert rc == 0, err
    created = json.loads(out)
    assert created["id"] >= 1
    assert created["tags"] == ["shade", "cast-ready"]
    assert created["created_at"]
    assert created["updated_at"]

    # Upsert via 'upsert' alias with same key reuses id
    rc, out, err = _run_cli(
        [
            "upsert",
            "--db",
            db_path,
            "--category",
            "intel",
            "--key",
            "status:Pilot01:uv3_911",
            "--title",
            "Pilot01 in UV3|911 updated",
            "--content",
            "Moved behind Shocked Ingot.",
            "--system-id",
            "30020687",
            "--character",
            "Pilot01",
            "--tags",
            "shade,mining",
            "--confidence",
            "operator",
            "--json",
        ],
        capsys,
    )
    assert rc == 0, err
    upserted = json.loads(out)
    assert upserted["id"] == created["id"]
    assert upserted["title"] == "Pilot01 in UV3|911 updated"
    assert upserted["confidence"] == "operator"
    assert upserted["tags"] == ["shade", "mining"]

    # Add second memory in different category/system
    rc, out, _ = _run_cli(
        [
            "add",
            "--db",
            db_path,
            "--category",
            "threat",
            "--title",
            "Mycena patrol",
            "--content",
            "2 Mycena near Miner Wrecks.",
            "--system-id",
            "30019794",
            "--character",
            "Pilot02",
            "--json",
        ],
        capsys,
    )
    assert rc == 0
    second = json.loads(out)

    # List with filters
    rc, out, _ = _run_cli(
        [
            "list",
            "--db",
            db_path,
            "--category",
            "intel",
            "--character",
            "Pilot01",
            "--system",
            "30020687",
            "--query",
            "Shocked Ingot",
            "--json",
        ],
        capsys,
    )
    assert rc == 0
    listed = json.loads(out)["memories"]
    assert len(listed) == 1
    assert listed[0]["id"] == created["id"]

    # Get by ID and by key
    rc, out, _ = _run_cli(["get", "--db", db_path, "--id", str(created["id"]), "--json"], capsys)
    assert rc == 0
    assert json.loads(out)["key"] == "status:Pilot01:uv3_911"

    rc, out, _ = _run_cli(["get", "--db", db_path, "--key", "status:Pilot01:uv3_911", "--json"], capsys)
    assert rc == 0
    assert json.loads(out)["id"] == created["id"]

    # Missing get returns exit 1
    rc, _, err = _run_cli(["get", "--db", db_path, "--key", "does-not-exist"], capsys)
    assert rc == 1
    assert "not found" in err.lower()

    # Update second memory
    rc, out, _ = _run_cli(
        [
            "update",
            "--db",
            db_path,
            "--id",
            str(second["id"]),
            "--content",
            "Cleared by Pilot02.",
            "--tags",
            "cleared,verified",
            "--json",
        ],
        capsys,
    )
    assert rc == 0
    updated = json.loads(out)
    assert updated["content"] == "Cleared by Pilot02."
    assert updated["tags"] == ["cleared", "verified"]

    # Delete second memory
    rc, out, _ = _run_cli(["delete", "--db", db_path, "--id", str(second["id"]), "--json"], capsys)
    assert rc == 0
    assert json.loads(out) == {"deleted": True, "id": second["id"]}

    # Deleting again returns exit 1
    rc, _, _ = _run_cli(["delete", "--db", db_path, "--id", str(second["id"])], capsys)
    assert rc == 1


def test_memory_cli_requires_content_and_update_fields(tmp_path: Path, capsys: pytest.CaptureFixture[str]) -> None:
    db_path = str(tmp_path / "memory.db")
    rc, _, err = _run_cli(["add", "--db", db_path, "--title", "Empty"], capsys)
    assert rc == 2
    assert "content is required" in err

    rc, _, err = _run_cli(["update", "--db", db_path, "--id", "1"], capsys)
    assert rc == 2
    assert "at least one field" in err
