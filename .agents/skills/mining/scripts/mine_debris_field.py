#!/usr/bin/env python3
"""Loop mine_asteroid.py over nearest Salvageable Debris pieces (group 5133) until target Debris count.
Each piece yields only a few Debris and vanishes (MiningTargetYieldsNothing) - hop to the next.
Usage: mine_debris_field.py --character NAME [--target 60] [--per-piece-seconds 90]
"""
import argparse, json, os, subprocess, sys, time
H = os.path.dirname(os.path.abspath(__file__))
AOO = os.path.join(H, "../../pilot/scripts/aoo.py")
MINE = os.path.join(H, "mine_asteroid.py")
ap = argparse.ArgumentParser()
ap.add_argument("--character", required=True); ap.add_argument("--target", type=int, default=60)
ap.add_argument("--per-piece-seconds", type=int, default=90); ap.add_argument("--max-pieces", type=int, default=40)
a = ap.parse_args()
def aoo(cmd, args=None):
    c = [sys.executable, AOO, "--character", a.character, "--program", "ghost-reaper", cmd] + ([json.dumps(args)] if args else [])
    r = subprocess.run(c, capture_output=True, text=True)
    try: return json.loads(r.stdout)
    except Exception: return {}
def debris():
    return sum(i["quantity"] for i in aoo("list_cargo").get("items", []) if i["type_id"] == 99014)
tried = set(); t0 = debris()
for n in range(a.max_pieces):
    have = debris(); print(f"[field] piece {n} debris={have}/{a.target}", flush=True)
    if have >= a.target: break
    objs = [o for o in aoo("list_nearby", {"distance": 60000, "group_ids": [5133]}).get("objects", []) if o["ball_id"] not in tried]
    if not objs: print("[field] no more pieces"); break
    o = min(objs, key=lambda x: x["distance"]); tried.add(o["ball_id"])
    print(f"[field] target {o['ball_id']} @ {o['distance']:.0f} m", flush=True)
    try:
        subprocess.run([sys.executable, "-u", MINE, "--character", a.character, "--target-ball-id", o["ball_id"],
                        "--target-ore", "Debris", "--target-qty", str(a.target - have), "--max-seconds", str(a.per_piece_seconds)],
                       capture_output=True, text=True, timeout=a.per_piece_seconds + 120)
    except subprocess.TimeoutExpired:
        aoo("stop_mining", {"module_id": 0})
print(f"[field] done debris={debris()} (+{debris()-t0})")
