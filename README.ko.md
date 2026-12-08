# fons

**어떤 데이터든, 바이너리 하나로 쿼리한다.**

fons는 데이터 소스를 한 번 등록하면 SQL 한 줄로 조회하고 다른 소스와 조인하게 해 주는 Go 단일 바이너리입니다. DuckDB가 안에 들어 있고, 서버나 데몬 없이 명령마다 실행하고 끝납니다.

```bash
fons add users ./exports/users.csv
fons add shop  'postgres://app:${SHOP_PG_PASSWORD}@db.internal/shop'
fons sql "select u.plan, count(*) from shop.public.orders o join users u on u.id = o.user_id group by 1"
```

- `fons ls` 최대 메모리 20 MB, `fons sql "select 42"` 54 MB, 바이너리 76 MB(Linux amd64). CI가 예산을 넘으면 실패합니다.
- 모든 쿼리에 메모리 상한(기본 1 GB, `--memory`). 넘치면 디스크로 내립니다.
- 데이터베이스는 읽기 전용으로 붙고, 개인정보·비밀로 보이는 컬럼은 `•••`로 가려지며, 출력은 기본 1,000행에서 멈춥니다.
- 비밀번호는 설정 파일에 쓰지 않습니다. `${VAR}`로 적으면 쓸 때 환경 변수에서 읽습니다.
- 쿼리에 이름이 나온 소스에만 연결합니다.

AI 에이전트에는 `fons mcp`로 읽기 전용 도구 다섯 개(`list_sources`, `list_tables`, `describe`, `peek`, `query`)를 제공합니다. SELECT 한 문장만 실행되고, 등록한 소스 밖의 파일·네트워크 접근은 잠기며, 민감 컬럼은 가려지고 결과 행 수는 제한됩니다. 설정 방법은 [docs/mcp.md](docs/mcp.md)를 보세요.

```bash
claude mcp add fons -- /절대/경로/fons mcp
```

명령과 소스 종류는 [README.md](README.md), 설정 파일 규약은 [docs/sources-yaml.md](docs/sources-yaml.md)를 보세요.

상태: 초기 프로토타입(비공개). 파일과 로컬 쿼리는 테스트했고, Postgres·MySQL·SQLite는 처음 쓸 때 내려받는 DuckDB 확장을 거치며 실제 서버로는 아직 검증하지 않았습니다.
