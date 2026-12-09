#!/usr/bin/env python3
"""Summarize results.jsonl from run.py as a Markdown table per arm and per question."""
import json, statistics as st, sys
from collections import defaultdict

recs = [json.loads(l) for l in open(sys.argv[1] if len(sys.argv) > 1 else "results.jsonl")]
by = defaultdict(list)
for r in recs:
    by[r["arm"]].append(r)

def med(xs):
    return st.median(xs) if xs else 0

print("| arm | runs | correct | median input tokens | median output tokens | median turns | median tool-result chars | median seconds | median model seconds | median other seconds | total cost (USD) |")
print("|---|---|---|---|---|---|---|---|---|---|---|")
for arm, rs in by.items():
    print(f"| {arm} | {len(rs)} | {sum(r['ok'] for r in rs)}/{len(rs)} | {med([r['total_input_tokens'] for r in rs]):,.0f} | "
          f"{med([r['output_tokens'] for r in rs]):,.0f} | {med([r['turns'] or 0 for r in rs]):.0f} | "
          f"{med([r['tool_result_chars'] for r in rs]):,.0f} | {med([r['seconds'] for r in rs]):.1f} | "
          f"{med([r.get('api_seconds', 0) for r in rs]):.1f} | {med([r['seconds'] - r.get('api_seconds', 0) for r in rs]):.1f} | {sum(r['cost_usd'] or 0 for r in rs):.3f} |")
print()
arms = list(by)
print("Per question (mean total input tokens / mean output tokens / correct):\n")
print("| question | " + " | ".join(arms) + " |")
print("|---|" + "---|" * len(arms))
qs = sorted({r["question"] for r in recs}, key=lambda q: [r["question"] for r in recs].index(q))
for q in qs:
    cells = []
    for a in arms:
        rs = [r for r in by[a] if r["question"] == q]
        if not rs:
            cells.append("-")
            continue
        cells.append(f"{st.mean(r['total_input_tokens'] for r in rs):,.0f} / {st.mean(r['output_tokens'] for r in rs):,.0f} / "
                     f"{sum(r['ok'] for r in rs)}/{len(rs)}")
    print(f"| {q} | " + " | ".join(cells) + " |")
