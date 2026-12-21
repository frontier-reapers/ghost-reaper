#!/usr/bin/env python3
"""Fly to and `take` loose salvage objects by type_name: take_nearby.py --character N --type Debris [--max 40] [--radius 60000]"""
import argparse, json, os, subprocess, sys
H = os.path.dirname(os.path.abspath(__file__))
ap = argparse.ArgumentParser(); ap.add_argument("--character", required=True); ap.add_argument("--type", default="Debris")
ap.add_argument("--max", type=int, default=40); ap.add_argument("--radius", type=int, default=60000); a = ap.parse_args()
def aoo(cmd, args=None, check=False):
    c = [sys.executable, os.path.join(H, "aoo.py"), "--character", a.character, "--program", "ghost-reaper", cmd] + ([json.dumps(args)] if args else [])
    r = subprocess.run(c, capture_output=True, text=True)
    try: return json.loads(r.stdout)
    except Exception: return {"error": (r.stderr or "")[-200:]}
got = 0; bad = set()
for _ in range(a.max * 2):
    objs = [o for o in aoo("list_nearby", {"distance": a.radius, "group_ids": [4890, 5136, 5137]} if False else {"distance": a.radius}).get("objects", [])
            if o["type_name"] == a.type and o["ball_id"] not in bad]
    if not objs: break
    o = min(objs, key=lambda x: x["distance"])
    if o["distance"] > 150:
        subprocess.run([sys.executable, os.path.join(H, "../../transit/scripts/sublight_transit.py"), "--character", a.character, "--ball-id", o["ball_id"], "--stop-distance", "40", "--max-seconds", "180", "--force-long"], capture_output=True, text=True)
    r = aoo("take", {"ball_id": o["ball_id"]})
    if r.get("issued"): got += 1; print("took", o["ball_id"], got, flush=True)
    else: bad.add(o["ball_id"]); print("fail", o["ball_id"], r, flush=True)
    if got >= a.max: break
print("done", got)
