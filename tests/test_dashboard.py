"""Unit tests for the shared SQLite MemoryDB used by Python skill scripts."""

from __future__ import annotations

import tempfile
import unittest
from pathlib import Path

from dashboard.db import MemoryDB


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
            content="3 Refuges in SYS-002",
            category="infrastructure",
            key="infra:SYS-002",
            solar_system_id="30000002",
            solar_system_name="SYS-002",
            character_name="shared",
            tags=["refuge", "network-node"],
            confidence="observed",
        )
        self.assertEqual(created["category"], "infrastructure")
        self.assertEqual(created["tags"], ["refuge", "network-node"])

        # Upsert via same key updates in place
        upserted = self.db.create_memory(
            title="Home Base Updated",
            content="3 Refuges + 1 Network Node",
            category="infrastructure",
            key="infra:SYS-002",
            tags=["refuge"],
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
            title="Hold Refuge",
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


if __name__ == "__main__":
    unittest.main()
