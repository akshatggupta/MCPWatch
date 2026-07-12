// Package adapters: Cassandra / ScyllaDB adapter (CQL). Cassandra has no
// concept of a "full table scan is bad but sometimes fine" — a query
// without a partition key either uses ALLOW FILTERING (a well-known
// footgun) or is rejected outright. So the danger signal here is
// structurally different from both SQL's missing-WHERE and Mongo's
// empty-filter: it's specifically about partition-key presence.
package adapters

import (
	"regexp"
	"strings"
)

type CassandraAdapter struct{}

func NewCassandraAdapter() *CassandraAdapter { return &CassandraAdapter{} }

func (a *CassandraAdapter) Name() string { return "cassandra" }

var (
	cqlWriteRe          = regexp.MustCompile(`(?i)^\s*(UPDATE|DELETE)\s+.*?FROM?\s*([a-zA-Z_.]+)`)
	cqlSelectRe         = regexp.MustCompile(`(?i)^\s*SELECT\b.*\bFROM\s+([a-zA-Z_.]+)`)
	cqlAllowFilteringRe = regexp.MustCompile(`(?i)ALLOW\s+FILTERING`)
	cqlWhereRe          = regexp.MustCompile(`(?i)\bWHERE\b`)
)

func (a *CassandraAdapter) ParseCall(call MCPCall) (ParsedQuery, error) {
	raw, _ := call.Arguments["cql"].(string)
	if raw == "" {
		raw, _ = call.Arguments["query"].(string)
	}
	pq := ParsedQuery{RawQuery: raw}

	allowFiltering := cqlAllowFilteringRe.MatchString(raw)

	switch {
	case cqlWriteRe.MatchString(raw):
		m := cqlWriteRe.FindStringSubmatch(raw)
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
		// In CQL, "has filter" for our purposes means a WHERE clause that
		// does NOT rely on ALLOW FILTERING — i.e. it actually used the
		// partition key as Cassandra intends.
		pq.HasFilter = cqlWhereRe.MatchString(raw) && !allowFiltering
		pq.UsesIndex = !allowFiltering
		return pq, nil

	case cqlSelectRe.MatchString(raw):
		m := cqlSelectRe.FindStringSubmatch(raw)
		table := ""
		if len(m) > 1 {
			table = m[1]
		}
		pq.Operation = OpRead
		pq.Targets = []string{table}
		pq.HasFilter = cqlWhereRe.MatchString(raw) && !allowFiltering
		pq.UsesIndex = !allowFiltering
		return pq, nil
	}

	if call.ToolName == "vector_search" {
		pq.Operation = OpVectorSearch
		pq.VectorQuery = true
		if t, ok := call.Arguments["index"].(string); ok {
			pq.Targets = []string{t}
		}
		return pq, nil
	}

	pq.Operation = OpRead
	return pq, nil
}

func (a *CassandraAdapter) AssessRisk(pq ParsedQuery, ctx SessionContext) []RiskFlag {
	var flags []RiskFlag

	if pq.Operation == OpDelete || pq.Operation == OpWrite {
		if !pq.HasFilter {
			flags = append(flags, RiskFlag{
				Rule:     "no-where-write",
				Severity: SeverityCritical,
				Message:  "write without a valid partition key — relies on ALLOW FILTERING or matches unexpectedly broad rows",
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
			Message:  "query uses ALLOW FILTERING — scans across partitions instead of a targeted lookup",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	if pq.Operation == OpVectorSearch && ctx.MaxVectorAge > 0 {
		flags = append(flags, RiskFlag{
			Rule:     "stale-vector-read",
			Severity: SeverityMedium,
			Message:  "some results from Cassandra vector index exceed configured freshness window",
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

func (a *CassandraAdapter) ExtractTables(pq ParsedQuery) []string {
	return pq.Targets
}