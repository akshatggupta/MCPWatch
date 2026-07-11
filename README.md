# mcpinspect

**This is an early, provisional README. The project is under active development, and features, architecture, and documentation may change as it evolves.

**See what your AI agent is actually doing to your database — before it does it.**

`mcpinspect` is a zero-config, single-binary transparent proxy that sits between any AI agent and any MCP-connected database. It streams every call to a live terminal dashboard and flags dangerous operations — no-WHERE deletes, full scans, missing partition keys, stale vector reads — in real time, before they hit production.

Works with **Postgres, CockroachDB, MySQL, MongoDB, and Cassandra** today, via a pluggable adapter for each database's query dialect. Same proxy, same dashboard, same risk-flagging UX — regardless of what's on the other end.

```
$ mcpinspect --target <your-mcp-endpoint> --dialect postgres

  agent → tool_call   query_rows          SELECT * FROM orders WHERE region = 'us-east'
  agent → tool_call   query_rows          SELECT * FROM users LIMIT 5000        ⚠ full scan (no index)
  agent → tool_call   execute_write       DELETE FROM sessions                  ⛔ no WHERE clause
  agent → tool_call   vector_search       memory.facts (k=8)                    ⚠ 3/8 results >30d stale
```

No agent-side changes. No SDK to install. Point it at your MCP endpoint, point your agent at `mcpinspect` instead, and you're watching traffic in under a minute.

---

## Why this exists

Agents are getting write access to production databases faster than teams have a way to see what that access actually looks like in practice. Most MCP database servers already give you *some* logging — but a JSON log line isn't the same as *understanding*. Nobody wants to grep JSON-RPC frames at 2am to figure out why an agent just deleted half a table, and what "dangerous" looks like is different for every database — a missing `WHERE` clause in Postgres, an empty filter in MongoDB, a missing partition key in Cassandra.

`mcpinspect` closes the gap between "we log it" and "we can see it, understand it, and stop it" — for whichever database you actually run.

## Supported databases

| Database | Status | Dialect adapter | Notes |
|---|---|---|---|
| PostgreSQL | ✅ Supported | `postgres` | |
| CockroachDB | ✅ Supported | `postgres` | Postgres wire-compatible — comes free from the Postgres adapter, including distributed vector index staleness checks |
| MySQL | ✅ Supported | `mysql` | Shares most SQL rules with the Postgres adapter; different `EXPLAIN` parsing |
| MongoDB | ✅ Supported | `mongodb` | Filter/aggregation-pipeline aware, not SQL-based |
| Cassandra / ScyllaDB | ✅ Supported | `cassandra` | CQL-aware; flags `ALLOW FILTERING` and missing partition keys instead of missing `WHERE` |
| DynamoDB, others | 🧩 Planned | write your own | Adapter interface is public — see [Adding a database](#adding-a-database) |

`mcpinspect` auto-detects the dialect from the MCP server's metadata where possible, or you set it explicitly with `--dialect`.

## Features

- **Live traffic view** — every MCP tool call, in order, in a terminal UI. Filter by risk level, table/collection, or tool name.
- **Pluggable risk engine per database** — a small, explainable rules engine (not a black-box model) per dialect adapter. SQL databases flag no-WHERE writes and full scans; MongoDB flags empty-filter `deleteMany`/`updateMany` and `COLLSCAN`; Cassandra flags `ALLOW FILTERING` and missing partition keys. Same severity model across all of them.
- **Memory staleness detection** — for agents using vector search for long-term memory (pgvector, CockroachDB's distributed vector index, MongoDB Atlas Vector Search, Cassandra vector index), flags retrieved facts older than a configurable freshness threshold — nearly identical logic across all backends.
- **Session replay** — every session is recorded and replayable step-by-step, with a summary report: tables/collections touched, risky calls, timeline.
- **Zero config** — one binary, one flag. No proxy chains to configure in your agent framework.
- **Read-only by default** — `mcpinspect` never modifies traffic. It observes and forwards.

## Install

```bash
# macOS / Linux
curl -sSL https://get.mcpinspect.dev | sh

# or via Go
go install github.com/yourname/mcpinspect@latest

# or Homebrew
brew install mcpinspect
```

## Quickstart

```bash
# 1. Point mcpinspect at your database's MCP endpoint, telling it the dialect
mcpinspect --target <mcp-endpoint> --dialect postgres --listen :4141
# or: --dialect cockroachdb / mysql / mongodb / cassandra

# 2. Point your agent at mcpinspect instead of the real endpoint
#    (Claude Code / Cursor / LangChain config, one line change)
mcp_server_url: http://localhost:4141

# 3. Watch traffic live
mcpinspect tail
```

That's it. Your agent talks to `mcpinspect`, `mcpinspect` talks to your real database, and you see everything in between — same workflow whether you're on Postgres, CockroachDB, MySQL, MongoDB, or Cassandra.

## Example: catching a dangerous write live

**Postgres / CockroachDB:**
```
$ mcpinspect tail --risk medium+

09:14:02  execute_write   DELETE FROM sessions                     ⛔ CRITICAL  no WHERE clause, 84,201 rows affected
09:14:02  ↳ blocked by policy: destructive-write-guard (dry-run mode, not executed)
09:14:15  query_rows      SELECT * FROM orders LIMIT 50000          ⚠ HIGH      full scan, no index used
09:16:41  vector_search   memory.user_facts (k=8)                   ⚠ MEDIUM    3/8 results >30d stale
```

**MongoDB:**
```
09:21:03  deleteMany      sessions.deleteMany({})                   ⛔ CRITICAL  empty filter, matches entire collection
09:21:19  find            orders.find({status: "pending"})          ⚠ HIGH      COLLSCAN, no index on 'status'
```

**Cassandra:**
```
09:25:44  execute_write   DELETE FROM sessions WHERE user_id = ?    ⛔ CRITICAL  ALLOW FILTERING, no partition key
```

Run in **dry-run mode** and `mcpinspect` will hold destructive writes for human approval instead of forwarding them — useful in CI, staging, or any environment where you want a human in the loop before an agent's write reaches production.

## Architecture

```
Agent (Claude Code / Cursor / LangChain / custom)
        │  MCP calls (JSON-RPC — identical regardless of backend)
        ▼
   mcpinspect (universal proxy — never changes per database)
        │  ├─ forwards untouched to the real MCP server
        │  ├─ dialect adapter (postgres | mysql | mongodb | cassandra | ...)
        │  │      ├─ ParseCall()     → extract table/collection, operation, filter
        │  │      ├─ AssessRisk()    → apply that dialect's rule set
        │  │      └─ ExtractTables() → for allow-list / audit reporting
        │  ├─ session recorder (SQLite, or the target DB itself)
        │  └─ live TUI + optional web dashboard
        ▼
Real MCP Server (Postgres / CockroachDB / MySQL / MongoDB / Cassandra / ...)
```

The proxy and dashboard are database-agnostic. Everything database-specific — what a "dangerous write" looks like, what "full scan" means, how staleness is measured — lives in a small adapter file behind one shared interface. Adding a new database is additive: write an adapter, you don't touch the proxy.

`mcpinspect` never rewrites your queries or your agent's requests — it forwards them exactly as sent, and only annotates what it sees. What you do with a flagged call (block, alert, ignore) is a policy you control.

## Risk rules

The same *concepts* apply across every database — each adapter translates them into that database's actual danger signals:

| Concept | Postgres / CockroachDB | MySQL | MongoDB | Cassandra |
|---|---|---|---|---|
| Dangerous write | `DELETE`/`UPDATE`, no `WHERE` | same | `deleteMany`/`updateMany`, filter `{}` | `DELETE` without full partition key |
| Full scan | `EXPLAIN` → seq scan | `EXPLAIN` → type=ALL | `explain()` → `COLLSCAN` | `ALLOW FILTERING` present |
| Scope guard | table not in allow-list | table not in allow-list | collection not in allow-list | table not in allow-list |
| Staleness | vector index row age | vector index row age | vector index row age | vector index row age |

Default severities and thresholds are configured in plain YAML (`.mcpinspect.yml`) per project — add your own rules, disable defaults, or tune thresholds per table/collection.

```yaml
dialect: postgres   # or: cockroachdb, mysql, mongodb, cassandra

rules:
  no-where-write: critical
  full-scan:
    severity: high
    row_threshold: 10000
  table-allowlist:
    severity: high
    allowed: [orders, inventory, sessions]
  stale-vector-read:
    severity: medium
    max_age: 30d
```

## Adding a database

Every dialect adapter implements one small interface:

```go
type Adapter interface {
    ParseCall(call MCPCall) (ParsedQuery, error)
    AssessRisk(pq ParsedQuery, ctx SessionContext) []RiskFlag
    ExtractTables(pq ParsedQuery) []string
}
```

To add support for a new database (e.g. DynamoDB, Redis, ClickHouse):

1. Create `adapters/<yourdb>.go` implementing `Adapter`.
2. Map that database's dangerous patterns to the shared `RiskFlag` severities (`critical` / `high` / `medium` / `low`).
3. Register it in `adapters/registry.go`.
4. Send a PR — adapters are the part of this project that benefits most from people who actually run that database in production.

## Session replay

```bash
mcpinspect sessions list
mcpinspect sessions show <session-id>
mcpinspect sessions replay <session-id> --speed 2x
```

Every session gets a summary:

```
Session a3f9e1  |  agent: claude-code  |  duration: 4m12s
  Tables touched: orders, sessions, users
  Calls: 23 total · 19 read · 4 write
  Flags: 1 critical, 2 medium
  → full report: mcpinspect sessions show a3f9e1 --format html
```

## Roadmap

- [ ] Web dashboard (read-only, shareable link for team review)
- [ ] Slack/PagerDuty alerting on critical flags
- [ ] DynamoDB, Redis, ClickHouse adapters
- [ ] Policy-as-code: block/allow rules enforced at the proxy, not just flagged
- [ ] Cross-database session view (for teams running agents against more than one backend)

## A note on CockroachDB and Postgres

Because CockroachDB is Postgres wire-protocol compatible, the `postgres` adapter covers both — same SQL dialect, same `EXPLAIN` semantics, same rule set — including distributed vector index staleness checks when running against CockroachDB Cloud's Managed MCP Server. You don't get a second-class experience by running CockroachDB; you get the same adapter Postgres users get, for free.

## Contributing

Issues and PRs welcome. See [CONTRIBUTING.md](./CONTRIBUTING.md). This is early — the risk rule set especially benefits from real-world false-positive/false-negative reports.

## License

MIT