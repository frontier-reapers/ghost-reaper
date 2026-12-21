#!/usr/bin/env python3
"""Visit and loot all wrecks/containers of given type_names within radius (0 hostiles gate enforced):
loot_wrecks.py --character N [--types "Spilled Cargo,Cargo Container"] [--radius 8000] [--keep Salt,Fuel,Crude,Frame]"""
import argparse, json, os, subprocess, sys
H = os.path.dirname(os.path.abspath(__file__))
ap = argparse.ArgumentParser(); ap.add_argument("--character", required=True)
ap.add_argument("--types", default="Spilled Cargo"); ap.add_argument("--radius", type=int, default=8000); a = ap.parse_args()
types = set(t.strip() for t in a.types.split(","))
def aoo(cmd, args=None):
    c = [sys.executable, os.path.join(H, "aoo.py"), "--character", a.character, "--program", "ghost-reaper", cmd] + ([json.dumps(args)] if args else [])
    r = subprocess.run(c, capture_output=True, text=True)
    try: return json.loads(r.stdout)
    except Exception: return {"error": (r.stderr or "")[-160:]}
seen = set()
while True:
    ships = aoo("list_ships").get("ships", [])
    if any(s.get("attacking_me") or s.get("targeting_me") for s in ships): print("HOSTILE targeting - abort"); break
    objs = [o for o in aoo("list_nearby", {"distance": a.radius}).get("objects", []) if o["type_name"] in types and o["ball_id"] not in seen]
    if not objs: break
    o = min(objs, key=lambda x: x["distance"]); seen.add(o["ball_id"])
    subprocess.run([sys.executable, os.path.join(H, "../../transit/scripts/sublight_transit.py"), "--character", a.character, "--ball-id", o["ball_id"], "--stop-distance", "40", "--max-seconds", "120", "--force-long"], capture_output=True, text=True)
    c = aoo("list_container", {"ball_id": o["ball_id"]})
    items = c.get("items", [])
    print(o["type_name"], o["ball_id"], [(i["type_name"], i["quantity"]) for i in items] or c.get("error"), flush=True)
    for i in items:
        aoo("take_from_container", {"ball_id": o["ball_id"], "item_id": str(i["item_id"])})
print("done", len(seen))
