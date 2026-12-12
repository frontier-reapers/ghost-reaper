"""Unit tests for the shared SQLite MemoryDB used by Python skill scripts."""

from __future__ import annotations

import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from dashboard.db import MemoryDB, is_hostile_ship, is_rift_text

PILOT_SCRIPTS = Path(__file__).resolve().parents[1] / ".agents" / "skills" / "pilot" / "scripts"
if str(PILOT_SCRIPTS) not in sys.path:
    sys.path.insert(0, str(PILOT_SCRIPTS))

import aoo  # noqa: E402


class TestMemoryDB(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.db_path = Path(self.tmp.name) / "test_memory.db"
        self.db = MemoryDB(self.db_path)

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def test_character_upsert_preserves_64bit_ids_and_disconnect(self) -> None:
        self.db.upsert_character_state(
            {
                "character_id": "1000001",
                "character_name": "Pilot01",
                "connected": True,
                "ship": {
                    "ship_item_id": "9223372036838449609",
                    "ship_name": "Assembly #W5-LC5X",
                    "type_name": "Assembly",
                    "in_space": True,
                    "berthed": False,
                },
                "vitals": {
                    "hull_hp": 2100.0,
                    "hull_damage": 100.0,
                    "fuel": 499.0,
                    "fuel_capacity": 499.4584,
                    "warp_scrambled": True,
                },
                "system": {"solar_system_id": 30000001, "solar_system_name": "SYS-001"},
                "temperature": {"internal": 2.7, "external": 2.7, "state": "frozen"},
                "shell": {"condition": "Nominal", "vitality": 100},
                "ships": {"ships": [{"name": "Mycena", "hostile": True}]},
            }
        )

        chars = self.db.list_characters()
        self.assertEqual(len(chars), 1)
        ch = chars[0]
        self.assertEqual(ch["character_id"], "1000001")
        self.assertEqual(ch["ship_item_id"], "9223372036838449609")
        self.assertTrue(ch["connected"])
        self.assertEqual(ch["hostiles_count"], 1)

        disconnected = self.db.mark_disconnected_except(set())
        self.assertEqual(disconnected, ["Pilot01"])
        self.assertFalse(self.db.list_characters()[0]["connected"])

    def test_memory_crud_and_key_upsert(self) -> None:
        created = self.db.create_memory(
            title="Home Base",
            content="3 Assemblies in SYS-002",
            category="infrastructure",
            key="infra:SYS-002",
            solar_system_id="30000002",
            solar_system_name="SYS-002",
            character_name="shared",
            tags=["assembly", "network-node"],
            confidence="observed",
        )
        self.assertEqual(created["category"], "infrastructure")
        self.assertEqual(created["tags"], ["assembly", "network-node"])

        # Upsert via same key updates in place
        upserted = self.db.create_memory(
            title="Home Base Updated",
            content="3 Assemblies + 1 Network Node",
            category="infrastructure",
            key="infra:SYS-002",
            tags=["assembly"],
            confidence="operator",
        )
        self.assertEqual(upserted["id"], created["id"])
        self.assertEqual(upserted["title"], "Home Base Updated")

        # Search
        found = self.db.list_memories(query="Network Node", category="infrastructure")
        self.assertEqual(len(found), 1)

        # Update
        updated = self.db.update_memory(created["id"], {"content": "Updated content"})
        self.assertIsNotNone(updated)
        assert updated is not None
        self.assertEqual(updated["content"], "Updated content")

        # Delete
        self.assertTrue(self.db.delete_memory(created["id"]))
        self.assertEqual(self.db.list_memories(), [])

    def test_scoped_objectives_crud_and_query(self) -> None:
        fleet_obj = self.db.create_objective(
            title="Expand gate intel",
            description="Run sync_galactic_intel.py in every new system",
            scope="fleet",
            priority="normal",
        )
        char_obj = self.db.create_objective(
            title="Mine Bitumen",
            description="Gather 50 units of Bitumen",
            scope="character",
            character_name="Pilot01",
            priority="high",
        )
        other_obj = self.db.create_objective(
            title="Hold Base Assembly",
            scope="character",
            character_name="Pilot02",
            priority="critical",
        )
        paused_obj = self.db.create_objective(
            title="Paused Fleet Task",
            scope="fleet",
            status="paused",
        )
        self.assertIsNotNone(paused_obj)

        scoped = self.db.list_objectives(
            character_name="pilot01",
            status="open",
            include_fleet_for_character=True,
        )
        self.assertEqual([o["id"] for o in scoped], [char_obj["id"], fleet_obj["id"]])

        updated = self.db.update_objective(
            fleet_obj["id"],
            {"status": "in_progress", "notes": "Working through star map"},
        )
        self.assertIsNotNone(updated)
        assert updated is not None
        self.assertEqual(updated["status"], "in_progress")
        self.assertEqual(updated["notes"], "Working through star map")

        scoped_after = self.db.list_objectives(
            character_name="Pilot01",
            status="open",
            include_fleet_for_character=True,
        )
        self.assertEqual([o["id"] for o in scoped_after], [fleet_obj["id"], char_obj["id"]])

        with self.assertRaises(ValueError):
            self.db.create_objective(title="Missing pilot", scope="character", character_name="")

        self.assertTrue(self.db.delete_objective(other_obj["id"]))
        self.assertFalse(self.db.delete_objective(999999))

    def test_list_characters_sorted_by_character_id(self) -> None:
        for cid, name, connected in [
            ("2112000148", "PilotD", True),
            ("10", "PilotB", False),
            ("2112000147", "PilotC", False),
            ("9", "PilotA", True),
        ]:
            self.db.upsert_character_state(
                {
                    "character_id": cid,
                    "character_name": name,
                    "connected": connected,
                }
            )

        # Updating the highest ID again must not change the stable ID order.
        self.db.upsert_character_state(
            {
                "character_id": "2112000148",
                "character_name": "PilotD",
                "connected": True,
            }
        )

        chars = self.db.list_characters()
        self.assertEqual(
            [c["character_id"] for c in chars],
            ["9", "10", "2112000147", "2112000148"],
        )

    def test_galactic_intel_resources_npcs_rifts_safety_and_pagination(self) -> None:
        self.assertTrue(is_rift_text("Unstable Rift"))
        self.assertFalse(is_rift_text("Blue Drift"))
        self.assertFalse(is_rift_text("Drifting Annex"))

        self.db.upsert_system(
            {
                "solar_system_id": "30020687",
                "solar_system_name": "UV3|911",
                "region_name": "LRT|C|71",
                "spectral_class": "M",
                "resource_label": "Plentiful",
            },
            discovered_by="Pilot01",
        )
        self.db.upsert_orbital(
            solar_system_id="30020687",
            solar_system_name="UV3|911",
            orbital_id="orb-1",
            orbital_name="Ossuary Mill",
            orbital_kind="Site",
            pos=[1000.0, 0.0, 0.0],
            discovered_by="Pilot01",
        )
        self.db.upsert_orbital(
            solar_system_id="30020687",
            solar_system_name="UV3|911",
            orbital_id="orb-2",
            orbital_name="Safe Dock",
            orbital_kind="Docking Interaction Points",
            pos=[500000.0, 0.0, 0.0],
            safety_status="safe",
            safety_notes="Operator pinned safe",
            safety_source="operator",
            discovered_by="Pilot01",
        )

        # Operator override must hold against auto escalation
        self.db.upsert_orbital(
            solar_system_id="30020687",
            orbital_id="orb-2",
            orbital_name="Safe Dock",
            safety_status="dangerous",
            safety_source="auto",
        )
        near = self.db.resolve_nearest_orbital("30020687", [1100.0, 10.0, 0.0])
        self.assertEqual(near, ("orb-1", "Ossuary Mill"))

        for rname in ("Bitumen", "Bloom", "Debris"):
            self.db.upsert_resource(
                solar_system_id="30020687",
                orbital_id="orb-1",
                orbital_name="Ossuary Mill",
                resource_name=rname,
                source_object_type=rname,
                seen_by="Pilot01",
            )
        self.db.upsert_npc_sighting(
            solar_system_id="30020687",
            orbital_id="orb-1",
            orbital_name="Ossuary Mill",
            npc_type="Ostler",
            attacked_player=True,
            seen_by="Pilot01",
        )
        rift = self.db.upsert_rift(
            solar_system_id="30020687",
            orbital_id="orb-1",
            orbital_name="Ossuary Mill",
            rift_id="rift-1",
            rift_name="Unstable Rift",
            destination_system_name="J51|221",
            seen_by="Pilot01",
        )
        self.assertTrue(rift["is_new"])
        self.db.upsert_structures(
            [
                {
                    "structure_id": "9223372036854418277",
                    "name": "Base Assembly",
                    "type_name": "Assembly",
                    "orbital_id": "orb-2",
                    "orbital_name": "Safe Dock",
                }
            ],
            owner_character="Pilot01",
            is_owned=True,
            default_system_id="30020687",
            default_system_name="UV3|911",
        )

        page1 = self.db.query_intel(
            "resources",
            page=1,
            page_size=2,
            sort_by="resource_name",
            sort_dir="asc",
            orbital="Ossuary",
        )
        self.assertEqual(page1["total"], 3)
        self.assertEqual(page1["total_pages"], 2)
        self.assertEqual([i["resource_name"] for i in page1["items"]], ["Bitumen", "Bloom"])

        for dt in ("systems", "orbitals", "resources", "npcs", "rifts", "structures", "safety"):
            p = self.db.query_intel(dt, page=1, page_size=10, sort_by="invalid_col", sort_dir="asc")
            self.assertGreaterEqual(p["total"], 1)

        summary = self.db.get_intel_summary()
        self.assertEqual(summary["counts"]["rifts_active"], 1)
        self.assertEqual(len(summary["active_rifts"]), 1)

    def test_intel_cli_smoke(self) -> None:
        script = Path(__file__).resolve().parents[1] / ".agents" / "skills" / "pilot" / "scripts" / "intel.py"
        cmds = [
            ["record-rift", "--system-id", "30020687", "--system-name", "UV3|911", "--rift-name", "Alpha Rift", "--character", "Pilot01"],
            ["record-npc", "--system-id", "30020687", "--orbital-name", "Ossuary Mill", "--npc-type", "Mycena", "--attacked", "--character", "Pilot01"],
            ["set-safety", "--type", "npc", "--id", "Mycena", "--safety", "dangerous", "--notes", "Always hostile"],
            ["list", "rifts", "--status", "active"],
            ["summary"],
        ]
        for args in cmds:
            proc = subprocess.run(
                [sys.executable, str(script), "--db", str(self.db_path), *args],
                capture_output=True,
                text=True,
                check=True,
            )
            payload = json.loads(proc.stdout)
            self.assertIsInstance(payload, dict)

    def test_cycle8_hostiles_and_core_module_order(self) -> None:
        self.assertTrue(is_hostile_ship({"npc": True, "attacking_me": True, "type_name": "Caird"}))
        self.assertFalse(is_hostile_ship({"npc": True, "attacking_me": False, "targeting_me": False, "type_name": "Conservator Drone Miner"}))
        self.assertTrue(is_hostile_ship({"npc": True, "targeting_me": True, "type_name": "Conservator Drone Miner"}))
        self.assertFalse(is_hostile_ship({"npc": False, "attacking_me": False, "targeting_me": False, "type_name": "Assembly"}))

        self.db.upsert_character_state(
            {
                "character_id": "2112000148",
                "character_name": "Cycle8Pilot",
                "connected": True,
                "ships": {
                    "ships": [
                        {"npc": True, "attacking_me": True, "targeting_me": True, "type_name": "Caird"},
                        {"npc": True, "attacking_me": False, "targeting_me": False, "type_name": "Conservator Drone Miner"},
                    ]
                },
            }
        )
        chars = self.db.list_characters()
        self.assertEqual(chars[0]["hostiles_count"], 1)

        mods = [
            {"module_id": 4, "type_name": "Material Analyzer"},
            {"module_id": 3, "type_name": "Cast Vector Controller"},
            {"module_id": 2, "type_name": "Field Generator"},
            {"module_id": 1, "type_name": "Fuel Bay"},
        ]
        ordered = [m["type_name"] for m in aoo.iter_core_modules(mods)]
        self.assertEqual(
            ordered,
            ["Fuel Bay", "Field Generator", "Cast Vector Controller", "Material Analyzer"],
        )

    def test_character_activity_db_and_cli(self) -> None:
        self.db.upsert_character_state(
            {
                "character_id": "2112000148",
                "character_name": "Pilot01",
                "connected": True,
                "system": {"solar_system_id": 30020687, "solar_system_name": "UV3|911"},
            }
        )

        # Direct MemoryDB set/idle/clear + preservation across telemetry upsert
        rec = self.db.set_character_activity(
            "pilot01",
            status="working",
            text="Mining for Bitumen to build a Doblidoo",
            source="agent",
        )
        self.assertIsNotNone(rec)
        assert rec is not None
        self.assertEqual(rec["activity_status"], "working")
        self.assertEqual(rec["activity_text"], "Mining for Bitumen to build a Doblidoo")

        self.db.upsert_character_state(
            {
                "character_id": "2112000148",
                "character_name": "Pilot01",
                "connected": True,
                "system": {"solar_system_id": 30020687, "solar_system_name": "UV3|911"},
            }
        )
        ch = self.db.list_characters()[0]
        self.assertEqual(ch["activity_status"], "working")
        self.assertEqual(ch["activity_text"], "Mining for Bitumen to build a Doblidoo")

        script = Path(__file__).resolve().parents[1] / ".agents" / "skills" / "pilot" / "scripts" / "activity.py"
        set_proc = subprocess.run(
            [
                sys.executable,
                str(script),
                "set",
                "--no-api",
                "--db",
                str(self.db_path),
                "--character",
                "Pilot01",
                "--text",
                "Scouting UV3|911 for Rifts",
                "--json",
            ],
            capture_output=True,
            text=True,
            check=True,
        )
        set_data = json.loads(set_proc.stdout)
        self.assertEqual(set_data["activity_status"], "working")
        self.assertEqual(set_data["activity_text"], "Scouting UV3|911 for Rifts")

        show_proc = subprocess.run(
            [sys.executable, str(script), "show", "--db", str(self.db_path), "--character", "Pilot01", "--json"],
            capture_output=True,
            text=True,
            check=True,
        )
        show_data = json.loads(show_proc.stdout)
        self.assertEqual(show_data["characters"][0]["activity_text"], "Scouting UV3|911 for Rifts")

        idle_proc = subprocess.run(
            [
                sys.executable,
                str(script),
                "idle",
                "--no-api",
                "--db",
                str(self.db_path),
                "--character",
                "2112000148",
                "--text",
                "Waiting for fuel resupply",
                "--json",
            ],
            capture_output=True,
            text=True,
            check=True,
        )
        idle_data = json.loads(idle_proc.stdout)
        self.assertEqual(idle_data["activity_status"], "idle")
        self.assertEqual(idle_data["activity_text"], "Waiting for fuel resupply")

        clear_proc = subprocess.run(
            [sys.executable, str(script), "clear", "--no-api", "--db", str(self.db_path), "--character", "Pilot01", "--json"],
            capture_output=True,
            text=True,
            check=True,
        )
        clear_data = json.loads(clear_proc.stdout)
        self.assertEqual(clear_data["activity_status"], "")
        self.assertEqual(clear_data["activity_text"], "")


if __name__ == "__main__":
    unittest.main()
