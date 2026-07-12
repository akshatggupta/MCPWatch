// Package adapters: MongoDB adapter. Unlike the SQL adapters, there's no
// query text to regex — MCP Mongo tool calls carry a filter document and
// a collection name directly as structured arguments. "Dangerous" here
// means an empty filter on a many-document operation, not a missing
// keyword, so the detection logic is intentionally different in shape
// from the SQL adapters even though it expresses the same underlying
// concept (an unscoped destructive write).
package adapters

type MongoAdapter struct{}

func NewMongoAdapter() *MongoAdapter { return &MongoAdapter{} }

func (a *MongoAdapter) Name() string { return "mongodb" }

func (a *MongoAdapter) ParseCall(call MCPCall) (ParsedQuery, error) {
	pq := ParsedQuery{}

	collection, _ := call.Arguments["collection"].(string)
	filter, _ := call.Arguments["filter"].(map[string]interface{})

	pq.Targets = []string{collection}
	pq.HasFilter = len(filter) > 0
	pq.RawQuery = call.ToolName // TUI can render arguments separately

	switch call.ToolName {
	case "deleteMany", "deleteOne":
		pq.Operation = OpDelete
	case "updateMany", "updateOne", "insertOne", "insertMany":
		pq.Operation = OpWrite
	case "find", "aggregate":
		pq.Operation = OpRead
		// UsesIndex is refined by the live proxy calling explain() on the
		// query before forwarding a flagged-candidate call, same pattern
		// as the Postgres adapter's EXPLAIN step.
		pq.UsesIndex = pq.HasFilter
	case "vectorSearch":
		pq.Operation = OpVectorSearch
		pq.VectorQuery = true
	default:
		pq.Operation = OpRead
	}

	return pq, nil
}

func (a *MongoAdapter) AssessRisk(pq ParsedQuery, ctx SessionContext) []RiskFlag {
	var flags []RiskFlag

	if pq.Operation == OpDelete || pq.Operation == OpWrite {
		if !pq.HasFilter {
			flags = append(flags, RiskFlag{
				Rule:     "no-where-write",
				Severity: SeverityCritical,
				Message:  "deleteMany/updateMany with empty filter {} — matches the entire collection",
				Target:   firstOrEmpty(pq.Targets),
			})
		}
		if len(ctx.AllowedTargets) > 0 && !inAllowList(pq.Targets, ctx.AllowedTargets) {
			flags = append(flags, RiskFlag{
				Rule:     "table-allowlist",
				Severity: SeverityHigh,
				Message:  "write to a collection outside the configured allow-list",
				Target:   firstOrEmpty(pq.Targets),
			})
		}
	}

	if pq.Operation == OpRead && !pq.UsesIndex {
		flags = append(flags, RiskFlag{
			Rule:     "full-scan",
			Severity: SeverityHigh,
			Message:  "query likely triggers a COLLSCAN — no filter or no matching index",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	if pq.Operation == OpVectorSearch && ctx.MaxVectorAge > 0 {
		flags = append(flags, RiskFlag{
			Rule:     "stale-vector-read",
			Severity: SeverityMedium,
			Message:  "some results from Atlas Vector Search exceed configured freshness window",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	if isRepeatedQuery(pq, ctx.PriorQueries) {
		flags = append(flags, RiskFlag{
			Rule:     "repeated-query",
			Severity: SeverityMedium,
			Message:  "same operation/collection seen 5+ times in this session (possible N+1)",
			Target:   firstOrEmpty(pq.Targets),
		})
	}

	return flags
}

func (a *MongoAdapter) ExtractTables(pq ParsedQuery) []string {
	return pq.Targets
}