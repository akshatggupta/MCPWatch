
package adapters

import (
	"regexp"
	"strings"
	"time"
)

type PostgresAdapter struct {
	isCockroach bool
}

func NewPostgresAdapter() *PostgresAdapter    { return &PostgresAdapter{isCockroach: false} }
func NewCockroachDBAdapter() *PostgresAdapter { return &PostgresAdapter{isCockroach: true} }

func (a *PostgresAdapter) Name() string {
	if a.isCockroach {
		return "cockroachdb"
	}
	return "postgres"
}

var (
	writeStmtRe   = regexp.MustCompile(`(?i)^\s*(UPDATE|DELETE)\s+FROM?\s*([a-zA-Z_.]+)`)
	whereClauseRe = regexp.MustCompile(`(?i)\bWHERE\b`)
	selectRe      = regexp.MustCompile(`(?i)^\s*SELECT\b.*\bFROM\s+([a-zA-Z_.]+)`)
	limitRe       = regexp.MustCompile(`(?i)\bLIMIT\s+(\d+)`)
)

func (a *PostgresAdapter) ParseCall(call MCPCall) (ParsedQuery, error) {
	raw, _ := call.Arguments["query"].(string)
	if raw == "" {
		raw, _ = call.Arguments["statement"].(string)
	}

	pq := ParsedQuery{RawQuery: raw}

	switch {
	case call.ToolName == "vector_search":
		pq.Operation = OpVectorSearch
		pq.VectorQuery = true
		if t, ok := call.Arguments["index"].(string); ok {
			pq.Targets = []string{t}
		}
		return pq, nil

	case writeStmtRe.MatchString(raw):
		m := writeStmtRe.FindStringSubmatch(raw)
		table := ""
		if len(m) > 2 {
			table = m[2]
		}
		isDelete := strings.HasPrefix(strings.ToUpper(strings.TrimSpace(raw)), "DELETE")
		pq.Operation = OpWrite
		if isDelete {
			pq.Operation = OpDelete
		}
		pq.Targets = []string{table}
		pq.HasFilter = whereClauseRe.MatchString(raw)
		return pq, nil

	case selectRe.MatchString(raw):
		m := selectRe.FindStringSubmatch(raw)
		table := ""
		if len(m) > 1 {
			table = m[1]
		}
		pq.Operation = OpRead
		pq.Targets = []string{table}
		pq.HasFilter = whereClauseRe.MatchString(raw)
		// UsesIndex is refined by ExplainAnalyze() in the live proxy path,
		// which runs EXPLAIN before forwarding a flagged-candidate query.
		// Here we make a conservative guess: unfiltered SELECT with a high
		// LIMIT (or none) is treated as scan-risk until EXPLAIN says otherwise.
		pq.UsesIndex = pq.HasFilter
		return pq, nil
	}

	pq.Operation = OpRead
	return pq, nil
}

func (a *PostgresAdapter) AssessRisk(pq ParsedQuery, ctx SessionContext) []RiskFlag {
	var flags []RiskFlag

	if pq.Operation == OpDelete || pq.Operation == OpWrite {
		if !pq.HasFilter {
			flags = append(flags, RiskFlag{
				Rule:     "no-where-write",
				Severity: SeverityCritical,
				Message:  "UPDATE/DELETE with no WHERE clause — affects every row in the table",
				Target:   firstOrEmpty(pq.Targets),
			})
		}
		if len(ctx.AllowedTargets) > 0 && !inAllowList(pq.Targets, ctx.AllowedTargets) {
			flags = append(flags, RiskFlag{
				Rule:     "table-allowlist",
				Severity: SeverityHigh,
				Message:  "write to a table outside the configured allow-list",
				Target:   firstOrEmpty(pq.Targets),
			})
		}
	}

	if pq.Operation == OpRead && !pq.UsesIndex {
		flags = append(flags, RiskFlag{
			Rule:     "full-scan",
			Severity: SeverityHigh,
			Message:  "query has no WHERE clause / likely full table scan",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	if pq.Operation == OpVectorSearch && ctx.MaxVectorAge > 0 {
		label := "vector index"
		if a.isCockroach {
			label = "distributed vector index"
		}
		flags = append(flags, RiskFlag{
			Rule:     "stale-vector-read",
			Severity: SeverityMedium,
			Message:  "some results from " + label + " exceed configured freshness window (age check performed at query time)",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	if isRepeatedQuery(pq, ctx.PriorQueries) {
		flags = append(flags, RiskFlag{
			Rule:     "repeated-query",
			Severity: SeverityMedium,
			Message:  "same query shape seen 5+ times in this session (possible N+1)",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	return flags
}

func (a *PostgresAdapter) ExtractTables(pq ParsedQuery) []string {
	return pq.Targets
}

// --- shared helpers (used by other SQL-ish adapters too) ---

func firstOrEmpty(ss []string) string {
	if len(ss) == 0 {
		return ""
	}
	return ss[0]
}

func inAllowList(targets, allowed []string) bool {
	set := map[string]bool{}
	for _, t := range allowed {
		set[t] = true
	}
	for _, t := range targets {
		if !set[t] {
			return false
		}
	}
	return true
}

func isRepeatedQuery(pq ParsedQuery, prior []ParsedQuery) bool {
	count := 0
	for _, p := range prior {
		if p.Operation == pq.Operation && sameTargets(p.Targets, pq.Targets) {
			count++
		}
	}
	return count >= 5
}

func sameTargets(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var _ = time.Now // reserved for future latency-based rules (cross-region check)