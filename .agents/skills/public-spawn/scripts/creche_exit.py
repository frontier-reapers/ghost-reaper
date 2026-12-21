#!/usr/bin/env python3
"""Automate Creche 01 interior: beacons 1-3, merge companion, fit Leap, go to exit beacon.
Usage: creche_exit.py --character NAME
"""
import argparse, json, subprocess, sys, os
H = os.path.dirname(os.path.abspath(__file__))
S = os.path.join(H, "..", "..")
AOO = os.path.join(S, "pilot/scripts/aoo.py")
TR = os.path.join(S, "transit/scripts/sublight_transit.py")
DK = os.path.join(S, "docking/scripts/dock_assembly.py")
FIT = os.path.join(H, "fit_creche_leap.py")
ap = argparse.ArgumentParser(); ap.add_argument("--character", required=True); a = ap.parse_args()

def aoo(cmd, args=None):
    c = [sys.executable, AOO, "--character", a.character, "--program", "ghost-reaper", cmd]
    if args: c.append(json.dumps(args))
    r = subprocess.run(c, capture_output=True, text=True)
    try: return json.loads(r.stdout)
    except Exception: return {"raw": r.stdout[-300:], "err": r.stderr[-300:]}

def run(script, *args):
    r = subprocess.run([sys.executable, script, "--character", a.character, *args], capture_output=True, text=True)
    return r.stdout

def transit(ball, stop, secs=150):
    out = run(TR, "--ball-id", str(ball), "--stop-distance", str(stop), "--no-go-around", "--max-seconds", str(secs))
    try: return json.loads(out[out.index("{"):])["status"]
    except Exception: return "unknown"

def markers(): return aoo("list_markers").get("markers", [])

# Phase 1: beacons until a companion Assembly marker (type 95968) appears
for _ in range(8):
    m = markers()
    if not m: break
    asm = [x for x in m if x["type_id"] == 95968]
    if asm: break
    tgt = [x for x in m if x["type_id"] == 56947]
    if not tgt: break
    print("beacon", tgt[0]["ball_id"], transit(tgt[0]["ball_id"], 10), flush=True)
m = markers(); asm = [x for x in m if x["type_id"] == 95968]
if asm:
    ball = asm[0]["ball_id"]
    print("assembly", transit(ball, 40), flush=True)
    out = run(DK, "--ball-id", str(ball), "--lane", "connect", "--inspect-ports", "--no-go-around")
    d = json.loads(out[out.index("{"):])
    pairs = [(p["ship_port"], p["target_port"]) for p in d.get("pairs", d.get("ready_pairs", [])) if p.get("lane") == "connect"]
    # fallback: scan any list of dicts with ship_port/target_port
    if not pairs:
        def walk(o):
            if isinstance(o, dict):
                if "ship_port" in o and "target_port" in o and o.get("lane") == "connect": pairs.append((o["ship_port"], o["target_port"]))
                for v in o.values(): walk(v)
            elif isinstance(o, list):
                for v in o: walk(v)
        walk(d)
    want = [p for p in pairs if str(p[0][1]) == "5" and str(p[1][1]) == "2"] or pairs
    sp, tp = want[0]
    print("merge", sp, tp, flush=True)
    print(run(DK, "--ball-id", str(ball), "--ship-port", f"{sp[0]}:{sp[1]}", "--target-port", f"{tp[0]}:{tp[1]}", "--merge", "--no-go-around")[-200:])
    print(run(FIT)[-600:], flush=True)
# Phase 3: exit: guide path then exit beacon
nearby = aoo("list_nearby", {"distance": 100000, "group_ids": [920]}).get("objects", [])
for g in nearby[:1]:
    print("guide", transit(g["ball_id"], 50), flush=True)
for _ in range(3):
    ex = [x for x in markers() if x["type_id"] == 56947]
    if not ex: break
    print("exit beacon", transit(ex[0]["ball_id"], 10, 200), flush=True)
print(json.dumps(aoo("look_around", {"directions": "six"}))[:600])
print(json.dumps(aoo("get_temperature")))
