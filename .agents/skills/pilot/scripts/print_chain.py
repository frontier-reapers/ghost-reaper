#!/usr/bin/env python3
"""Run a list of printer/processor jobs sequentially via a persistent GhostSession.

Usage:
  print_chain.py --character N --module ID [--item-ids 1,2] [--max-internal-k 460] recipe:runs ...
"""

from __future__ import annotations

import argparse
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import aoo  # noqa: E402


def main() -> int:
    ap = argparse.ArgumentParser(description="Run sequential printer/processor jobs safely.")
    ap.add_argument("--character", required=True)
    ap.add_argument("--program", default=None)
    ap.add_argument("--module", type=int, required=True)
    ap.add_argument("--item-ids", default="", help="Optional comma-separated input item_ids (e.g. dual-input recipe 69)")
    ap.add_argument("--max-internal-k", type=float, default=460.0, help="Abort before starting a job if internal heat >= this K")
    ap.add_argument("steps", nargs="+")
    args = ap.parse_args()

    item_ids = [int(x.strip()) for x in args.item_ids.split(",") if x.strip()]

    with aoo.GhostSession(character=args.character, program=args.program) as s:
        for st in args.steps:
            temp = s.call("get_temperature") or {}
            int_k = float(temp.get("internal") or 0.0)
            if int_k >= args.max_internal_k:
                print(
                    f"thermal_abort: internal {int_k:.1f} K >= {args.max_internal_k:.1f} K before {st}",
                    flush=True,
                )
                return 4

            rid, runs = (st.split(":") + ["0"])[:2]
            payload: dict[str, object] = {
                "module_id": args.module,
                "recipe_id": int(rid),
                "runs": int(runs),
            }
            if item_ids:
                payload["item_ids"] = item_ids
            r = s.call("start_job", payload)
            print(st, "started" if r.get("started") else r, flush=True)
            if not r.get("started"):
                return 2
            secs = float(r.get("seconds") or 5) + 2
            time.sleep(secs)
            for _ in range(60):
                c = s.call("collect_output", {"module_id": args.module})
                if c.get("collected"):
                    print(
                        " collected",
                        [(i["type_name"], i["quantity"]) for i in c.get("items") or []],
                        flush=True,
                    )
                    break
                time.sleep(2)
            else:
                print(" collect failed", c, flush=True)
                return 3
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
