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
