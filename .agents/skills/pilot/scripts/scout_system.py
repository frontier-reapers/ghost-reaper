#!/usr/bin/env python3
"""Fast tactical reconnaissance of the current solar system and local surroundings."""

from __future__ import annotations

import argparse
import json
import sys

from aoo import GameError, call

SKIP_CLUTTER_GROUPS = [226, 227]  # Large Collidable Object, Cloud


def scout(*, character: str | None = None, program: str | None = None) -> dict:
    ship = call("get_ship_state", character=character, program=program)
    vitals = call("get_vitals", character=character, program=program)
    sys_map = call("get_system_map", character=character, program=program)
    nearby = call(
        "list_nearby",
        {"distance": 200000, "skip_group_ids": SKIP_CLUTTER_GROUPS},
        character=character,
        program=program,
    )
    ships = call("list_ships", character=character, program=program)
    structures = call("list_visible_structures", character=character, program=program)
    my_structures = call("list_my_structures", character=character, program=program)
    sites = call("list_sites", character=character, program=program)
    landmarks = call("list_landmarks", character=character, program=program)
    cargo = call("list_cargo", character=character, program=program)

    here_id = ship.get("solar_system_id")
    local_my_structures = [
        s for s in my_structures.get("structures", []) if s.get("solar_system_id") == here_id
    ]
    gates = [l for l in landmarks.get("landmarks", []) if l.get("kind") == "Stargate"]

    return {
        "system": {
            "id": here_id,
            "name": sys_map.get("solar_system_name"),
            "resources": sys_map.get("resource_label"),
            "infestation": sys_map.get("infestation_label"),
            "crude": sys_map.get("crude_label"),
            "gates": [{"name": g.get("name"), "ball_id": g.get("ball_id"), "distance_m": g.get("distance")} for g in gates],
        },
        "ship": {
            "name": ship.get("ship_name"),
            "type": ship.get("type_name"),
            "berthed": ship.get("berthed"),
            "speed": ship.get("speed"),
            "max_speed": ship.get("max_speed"),
            "fuel": vitals.get("fuel"),
            "fuel_capacity": vitals.get("fuel_capacity"),
            "power_output": vitals.get("power_output"),
            "power_load": vitals.get("power_load"),
            "warp_scrambled": vitals.get("warp_scrambled"),
            "cargo_used": vitals.get("cargo_used"),
            "cargo_capacity": vitals.get("cargo_capacity"),
            "cargo_items": [(i.get("type_name"), i.get("quantity")) for i in cargo.get("items", [])],
        },
        "threats_and_ships": ships.get("ships", []),
        "nearby_interesting": [
            {
                "distance_m": round(o.get("distance", 0), 1),
                "group": o.get("group_name"),
                "type": o.get("type_name"),
                "name": o.get("name"),
                "ball_id": o.get("ball_id"),
            }
            for o in nearby.get("objects", [])[:25]
        ],
        "visible_structures": structures.get("structures", []),
        "my_structures_here": local_my_structures,
        "sites_count": sites.get("count", 0),
        "nearest_sites": sites.get("sites", [])[:5],
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Scout the current solar system and local surroundings.")
    parser.add_argument("--character", default=None, help="Target character name")
    parser.add_argument("--program", default=None, help="Paired ARMY OF ONE program name")
    args = parser.parse_args()

    try:
        print(json.dumps(scout(character=args.character, program=args.program), indent=2))
    except GameError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
