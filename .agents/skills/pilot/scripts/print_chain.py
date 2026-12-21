#!/usr/bin/env python3
"""Run a list of printer/processor jobs sequentially: print_chain.py --character N --module ID recipe:runs ..."""
import argparse, json, subprocess, sys, time, os
H = os.path.dirname(os.path.abspath(__file__))
ap = argparse.ArgumentParser(); ap.add_argument("--character", required=True); ap.add_argument("--module", type=int, required=True)
ap.add_argument("steps", nargs="+"); a = ap.parse_args()
def aoo(cmd, args):
    r = subprocess.run([sys.executable, os.path.join(H, "aoo.py"), "--character", a.character, "--program", "ghost-reaper", cmd, json.dumps(args)], capture_output=True, text=True)
    try: return json.loads(r.stdout)
    except Exception: return {"error": (r.stderr or r.stdout)[-300:]}
for st in a.steps:
    rid, runs = (st.split(":") + ["0"])[:2]
    r = aoo("start_job", {"module_id": a.module, "recipe_id": int(rid), "runs": int(runs)})
    print(st, "started" if r.get("started") else r, flush=True)
    if not r.get("started"): sys.exit(2)
    secs = float(r.get("seconds") or 5) + 2
    time.sleep(secs)
    for _ in range(30):
        c = aoo("collect_output", {"module_id": a.module})
        if c.get("collected"): print(" collected", [(i["type_name"], i["quantity"]) for i in c["items"]], flush=True); break
        time.sleep(2)
    else: print(" collect failed", c); sys.exit(3)
