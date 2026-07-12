// Package adapters: MySQL adapter. MySQL's SQL dialect is close enough to
// Postgres's for the same regex-based parsing to work for the rules we
// care about (no-WHERE writes, unfiltered SELECTs). Rather than duplicate
// that logic, MySQLAdapter wraps PostgresAdapter's parsing and only
// overrides what's actually different: the adapter name and, eventually,
// EXPLAIN output parsing (MySQL's EXPLAIN format differs from Postgres's,
// which matters once the live proxy path is wired in — left as a TODO
// here since ParseCall's conservative index guess doesn't need it yet).
package adapters

type MySQLAdapter struct {
	sqlCore *PostgresAdapter
}

func NewMySQLAdapter() *MySQLAdapter {
	return &MySQLAdapter{sqlCore: NewPostgresAdapter()}
}

func (a *MySQLAdapter) Name() string { return "mysql" }

func (a *MySQLAdapter) ParseCall(call MCPCall) (ParsedQuery, error) {
	// Shared SQL parsing — MySQL and Postgres agree closely enough on
	// UPDATE/DELETE/SELECT/WHERE syntax for this to be correct.
	return a.sqlCore.ParseCall(call)
}

func (a *MySQLAdapter) AssessRisk(pq ParsedQuery, ctx SessionContext) []RiskFlag {
	// TODO: once the live proxy calls EXPLAIN before forwarding a
	// flagged-candidate query, parse MySQL's `type=ALL` signal here
	// instead of relying on PostgresAdapter's seq-scan wording. Rule
	// *logic* (thresholds, severities) is shared via sqlCore for now.
	return a.sqlCore.AssessRisk(pq, ctx)
}

func (a *MySQLAdapter) ExtractTables(pq ParsedQuery) []string {
	return a.sqlCore.ExtractTables(pq)
}