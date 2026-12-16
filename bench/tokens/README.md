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

Many models (`make_scale_repo.py`, `questions_scale.json`): the 4 models of `repo/`, one more
whose meaning is only in a `HAVING` and a comment (`repeat_buyers`), and filler models that use
the same words, up to N files. 7 questions, 2 runs each, Sonnet, 2026-12-09:

| models | arm | correct | median input tokens | median turns | cost (14 runs) |
|---|---|---|---|---|---|
| 6 | fons + arche | 14/14 | 7,705 | 2 | $0.148 |
| 40 | fons + arche | 14/14 | 12,535 | 3 | $0.159 |
| 200 | fons + arche, arche 1.7 / fons 0.3 (context cut at 4,000 chars) | 7/14 | 12,152 | 4 | $0.218 |
| 200 | fons + arche, `definitions` tool | 14/14 | 13,333 | 3 | $0.203 |
| 200 | shell + code (`grep`, `cat`, `sqlite3`) | 14/14 | 17,564 | 4 | $0.226 |

At 200 models the old context named 20 tables and left 180 out, `repeat_buyers` among them,
and it had no `HAVING`; the agent guessed the rest. With `definitions` the instructions name
the tables and the agent fetches the one or two it needs (one extra call).

```sh
python3 make_scale_repo.py /tmp/scale-200 200
python3 ../arche/skills/arche/scripts/arche.py /tmp/scale-200 --out /tmp/scale-out --fons
python3 run.py --db shop.sqlite --questions questions_scale.json --repo /tmp/scale-200 \
  --arms direct,fons-arche --fons-after ./fons --context /tmp/scale-out/fons-context.json \
  --reps 2 --out runs/scale-200.jsonl
```

TPC-H (`make_tpch.py`, scale factor 0.1 in SQLite, `questions_tpch.json`: six questions whose
answer depends on a rule only the code has: returned items left out of net revenue, a
repeat buyer has 20+ orders in a `HAVING`, a late delivery counts truck and rail only, ...).
Sonnet, 2026-12-09. "per question": a new session for each question, 3 runs each; "one
session": the six questions in a row in one session (`--session`), 2 runs. Input tokens are
billed input (fresh + cache write + cache read), median per question; cost is per six
questions. Every arm answered every question correctly.

| models | arm | per question: input / turns / cost | one session: input / cost |
|---|---|---|---|
| 6 | shell + code | 11,298 / 4 / $0.058 | 13,163 / $0.037 |
| 6 | fons 0.4 + arche 1.8 | 7,856 / 2 / $0.066 | 9,612 / $0.029 |
| 6 | this branch | 6,655 / 2 / $0.053 | 9,023 / $0.029 |
| 40 | shell + code | 12,249 / 4 / $0.067 | 13,609 / $0.038 |
| 40 | fons 0.4 + arche 1.8 | 11,799 / 3 / $0.069 | 15,277 / $0.039 |
| 40 | this branch | 8,040 / 3 / $0.054 | 12,137 / $0.035 |
| 200 | shell + code | 14,365 / 4 / $0.075 | 22,485 / $0.051 |
| 200 | fons 0.4 + arche 1.8 | 12,622 / 3 / $0.066 | 15,492 / $0.038 |
| 200 | this branch | 8,048 / 3 / $0.050 | 11,744 / $0.034 |

Against shell + code, this branch reads 34-44% fewer input tokens per question and costs
8-34% less; the gap grows with the repository. It is slower by 1-2 s a question (the MCP
server starts with each session). What changed from 0.4: tool definitions 3.9k -> 2.1k
characters, a one-line context for large repositories (definitions fetched on demand), and a
narrower `definitions` search.

```sh
python3 make_tpch.py db tpch.sqlite 0.1 && python3 make_tpch.py repo /tmp/tpch-200 200
python3 run.py --db tpch.sqlite --questions questions_tpch.json --source tpch --repo /tmp/tpch-200 \
  --arms direct,fons-arche --fons-after ./fons --context fons-context.json --reps 3 [--session]
```

Re-run 2026-12-16 (Claude Code 2.1.348, Sonnet 5.5, arche 1.10.1, fons main at ec2318d), with
fons *without* context as a third arm, so the table shows what arche adds:

| repository | arm | correct | median input | median turns | cost (18 runs) |
|---|---|---|---|---|---|
| `repo/` (4 models) | shell + code | 18/18 | 12,543 | 4 | $0.238 |
| `repo/` (4 models) | fons, no context | 0/18 | 8,868 | 4 | $0.274 |
| `repo/` (4 models) | fons + arche | 18/18 | 6,366 | 2 | $0.174 |
| TPC-H, 200 models | shell + code | 18/18 | 22,328 | 5 | $0.305 |
| TPC-H, 200 models | fons, no context | 3/18 | 5,056 | 2 | $0.139 |
| TPC-H, 200 models | fons + arche | 18/18 | 8,510 | 3 | $0.152 |

Records: `runs/2026-12-16-sonnet-5-5-repo.jsonl`, `runs/2026-12-16-sonnet-5-5-tpch-200.jsonl`.

```sh
python3 make_data.py shop.sqlite && fons add shop shop.sqlite
arche run repo --out /tmp/shop-map --fons
python3 run.py --db shop.sqlite --questions questions_repo.json --repo repo \
  --arms direct,fons-after,fons-arche --fons-after "$(command -v fons)" \
  --context /tmp/shop-map/fons-context.json --reps 3 --out runs/repo.jsonl
python3 make_tpch.py db tpch.sqlite 0.1 && python3 make_tpch.py repo /tmp/tpch-200 200
fons add tpch tpch.sqlite && arche run /tmp/tpch-200 --out /tmp/tpch-map --fons
python3 run.py --db tpch.sqlite --questions questions_tpch.json --source tpch --repo /tmp/tpch-200 \
  --arms direct,fons-after,fons-arche --fons-after "$(command -v fons)" \
  --context /tmp/tpch-map/fons-context.json --reps 3 --out runs/tpch-200.jsonl
```

On your own data (keep the database, questions and transcripts out of git):

```sh
python3 run.py --db app.sqlite --questions my-questions.json --repo ~/my-analytics-repo \
  --source app --policy policy.yaml --context fons-context.json \
  --arms direct,fons-after,fons-arche --reps 3 --out runs/app.jsonl
```

- `--source NAME` names the fons source the fons arms use (default `shop`).
- `--policy FILE` puts a source policy (a YAML mapping: `deny`, `mask`, `max_rows`, ...) on it,
  so the runs also show what the policy refused.
- Each fons run's record gets `audit`: fons's own audit entries for that run (`fons log
  --json`: the SQL, rows returned, `ok` / `refused` / `error` and the reason).
- `--libra-sqlite` (change questions, `libra` arm): the models are SQLite SQL (a D1 app, say),
  so libra runs them with `--engine sqlite --database --db` (de-arsenal after 1.4.0).
  Model files may be `create view x as ...` as well as `create table x as ...`.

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

Round 3 (`runs/2026-12-09-sonnet-r3.jsonl`, fons arm only) shortens type names in
`columns=true` replies: fons 8,690 median input, 3 turns, $0.296, 30/30 (direct in round 2:
8,950, 3 turns, $0.255).

Round 4 (`runs/2026-12-09-sonnet-r4.jsonl`, fons arm only) puts local sources' tables and
columns into the MCP instructions at startup: fons 6,396 median input, 2 turns, $0.278,
30/30. 17 runs answered with a single query, 13 with two; none listed tables. Against
direct (round 2: 8,950, 3 turns, $0.255) that is 29% less input and one turn less; the
remaining cost gap is the schema's cache write at session start.

### Redshift stand-in

`load_pg.py` loads the same data into Postgres under an `analytics` schema, with
`svv_tables`/`svv_columns` views as in CI. fons reaches it as a `redshift://` source (the
remote path); the direct arm uses `psql`.

| run | arm | correct | median input | median output | median turns | cost |
|---|---|---|---|---|---|---|
| `redshift.jsonl` | psql | 29/30 | 14,954 | 510 | 5 | $0.338 |
| `redshift.jsonl` | fons (no remote `columns=true` yet) | 30/30 | 13,220 | 536 | 5 | $0.312 |
| `redshift-r2.jsonl` | fons (`columns=true` on remote) | 30/30 | 11,908 | 488 | 4 | $0.347 |
| `redshift-r3.jsonl` | fons (short type names) | 30/30 | 11,798 | 512 | 4 | $0.337 |

`psql` usually started with `\d orders` or `\dt`, missed the `analytics` schema, and
found it through `\dt` or `information_schema`. fons runs started with
`list_tables columns=true`, then one or two queries. The query latency of a real Redshift
cluster is not modelled: both arms would pay it per call, and fons makes fewer calls.

### Questions that need the company's definitions

`questions_repo.json` asks 6 questions in business terms ("net revenue", "active customers")
whose answers depend on the SQL models in `repo/`. The direct arm gets a copy of `repo/` as
its working folder; `fons-arche` gets `repo-fons-context.json`, written by
`arche.py repo --fons` (Meerkatia/arche#52); `fons-after` gets neither.
Run: `--questions questions_repo.json --repo repo --arms direct,fons-after,fons-arche`.

| arm | correct | median input | median output | median turns | cost |
|---|---|---|---|---|---|
| direct (Bash + sqlite3 + repo) | 18/18 | 14,704 | 527 | 4 | $0.225 |
| fons-after (no context) | 0/18 | 10,556 | 813 | 4 | $0.295 |
| fons-arche | 18/18 | 6,822 | 293 | 2 | $0.160 |

The direct agent always made three Bash calls: `ls`/`grep -ril <keyword>` with `.tables` or
`.schema`, then `cat` of the matched models (all four in 2 of 6 runs), then the SQL. The
fons-arche agent wrote one query from the digest. With four small models the repository is
cheap to read; a larger one would widen the gap.

### Checking a change before it is merged (with Libra)

`questions_verify.json` gives each run a git repository whose last commit changes one model
in `repo/` (filter widened, date moved, margin formula, a no-op refactor, filter removed) and
asks what the change does to the model's result: row counts, or the change in a total and
the number of rows whose value changed. Gold values are computed in SQLite outside the
agent's reach. The direct arm has Bash with `sqlite3` and `git`. The libra arm has Bash
limited to `libra`, `git` and `cat`; `libra diff` (de-libra, Meerkatia/de-arsenal#130) runs the
old and new model inside the fons source and returns aggregates only, with the changed line
from arche runs of both commits (made once per question). Data: `make_duckdb.py` copies the
SQLite file for libra.
Run: `--questions questions_verify.json --repo repo --arms direct,libra --duckdb ... --arche ...`.

| arm | correct | median input | median output | median turns | median seconds | cost of 15 |
|---|---|---|---|---|---|---|
| direct (Bash + sqlite3 + git) | 15/15 | 12,714 | 695 | 4 | 7.3 | $0.179 |
| libra (fons source + arche) | 15/15 | 9,006 | 419 | 3 | 5.4 | $0.122 |

Both arms got every answer right, so the difference is cost: 29% fewer input tokens, 40%
fewer output tokens, 32% lower cost, about a quarter less time. The direct agent read the
diff, then wrote its own before/after queries; the libra agent read the model and git log,
then made one `libra diff` call and copied the numbers. The libra agent never had raw access
to the database. The changes are small and the data is local; larger models or a remote
warehouse were not measured here.
