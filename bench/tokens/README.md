# Token benchmark: direct database access vs fons

Does an agent spend fewer tokens answering data questions through fons than by reading the
database itself? This benchmark answers it with real Claude Code runs, not estimates.

- **Data**: `make_data.py` builds a made-up online shop in one SQLite file (12 tables,
  16k orders, 40k order items, 120k web events, wide text columns). Fixed seed.
- **Questions**: `questions.json`, 10 analytics questions. Each has a gold SQL query, and a
  run counts as correct only if its final `ANSWER:` line matches the gold result.
- **Arms**: every run is a fresh `claude -p` in an empty folder with the same short system
  prompt. Only the way to the data differs:
  - `direct`: the Bash tool only, told the SQLite path (it uses the `sqlite3` CLI).
  - `fons-before`: fons MCP tools only, a fons built from `main` (JSON results).
  - `fons-after`: fons MCP tools only, this branch (compact results, `list_tables columns=true`).
- **Measured** from Claude Code's own stream-json: input tokens (fresh + cache write +
  cache read), output tokens, turns, tool-result size, cost, and correctness.

```sh
python3 make_data.py shop.sqlite
python3 run.py --db shop.sqlite --fons-before ./fons-main --fons-after ./fons \
  --arms direct,fons-before,fons-after --reps 3 --jobs 4 --out results.jsonl
python3 report.py results.jsonl
```

Runs use the account `claude` is signed in to. Results and transcripts stay local
(`results*.jsonl`, `*-transcripts/` are ignored by git).

## Results (2026-12-09, Claude Code 2.1.340, Sonnet)

All 150 runs answered correctly. Raw records: [runs/](runs/).

Round 1 (`runs/2026-12-09-sonnet.jsonl`, 90 runs):

| arm | median input | median output | median turns | median tool-result chars | cost |
|---|---|---|---|---|---|
| direct | 8,699 | 376 | 3 | 843 | $0.239 |
| fons-before (main, JSON) | 10,897 | 526 | 6 | 2,323 | $0.338 |
| fons-after (compact, `columns=true`) | 8,930 | 409 | 4 | 2,410 | $0.321 |

Round 2 (`runs/2026-12-09-sonnet-r2.jsonl`, 60 runs) adds multi-table `describe` and server
instructions that tell the agent to use few calls:

| arm | median input | median output | median turns | median tool-result chars | cost |
|---|---|---|---|---|---|
| direct | 8,950 | 374 | 3 | 1,007 | $0.255 |
| fons-after | 9,085 | 421 | 3 | 2,388 | $0.332 |

What the transcripts show:

- The direct agent nearly always made two Bash calls: `.schema` (all tables or only the ones
  it needed) together with a check such as `select distinct status`, then the final SQL.
- In round 2 every fons run started with `list_tables columns=true`; 6 of 10 then answered
  with one query, 4 ran a second query to check. None used `describe`.
- The remaining cost gap comes from fons's longer schema reply (every table with types),
  which is written to the prompt cache. Input tokens are within 2%.
- This is the friendliest case for direct access: a local file, a shell, and a 12-table
  schema that `.schema` prints compactly. It says nothing yet about remote warehouses, large
  catalogs, or runs where the agent may not see raw personal data.
