#!/usr/bin/env bash
# Overview of all 10 members: backups, copies, held data, warnings.
cd "$(dirname "$0")"
for p in $(seq 18101 18110); do curl -fsS "http://127.0.0.1:$p/api/status" 2>/dev/null || echo '{}'; echo; done > /tmp/mdbig-status.jsonl
python3 - /tmp/mdbig-status.jsonl <<'PY'
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1]) if l.strip()]
ok_all = True
print(f"{'Device':8} {'Avail.':9} {'sees':>5} {'holds MB':>8}  folder[backup] done/copies: holder %")
for s in rows:
    if not s.get("ready"):
        print("  (not responding)"); ok_all = False; continue
    me, pr = s["me"], s["prefs"]
    parts = []
    for f in s.get("folders", []):
        t = [r for r in f["replicas"] if r["target"]]
        done = sum(1 for r in t if r["pct"] >= 100)
        bk = "ok" if f["backup"].get("last_ok") else "-"
        holders = ",".join(f"{r['name']} {r['pct']:.0f}" for r in t)
        parts.append(f"{f['label']}[{bk}] {done}/{f['copies']}: {holders}")
        ok_all &= done >= f["copies"]
    print(f"{me['name']:8} {pr['availability']:9} {len(s['nodes']):>5} {s['held_gb']*1024:>8.1f}  " + " | ".join(parts))
    for w in s.get("warnings", []):
        if "Recovery key" not in w:
            print(f"{'':10}! {w}")
print("ALL COPIES COMPLETE" if ok_all else "not all copies complete yet")
PY
