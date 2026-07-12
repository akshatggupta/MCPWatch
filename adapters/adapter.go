
package adapters

import "time"

// Severity levels shared across every adapter, so the dashboard and
// session reports never need to know which database produced a flag.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
)

// MCPCall is the raw JSON-RPC tool call as captured by the proxy, before
// any database-specific interpretation.
type MCPCall struct {
	ToolName  string                 `json:"tool_name"`
	Arguments map[string]interface{} `json:"arguments"`
	Timestamp time.Time              `json:"timestamp"`
	SessionID string                 `json:"session_id"`
}

// ParsedQuery is the adapter's interpretation of an MCPCall: what
// operation it represents, in terms the risk engine can reason about
// without caring whether it came from SQL, a Mongo filter, or CQL.
type ParsedQuery struct {
	Operation   OperationKind // read, write, delete, vector_search
	Targets     []string      // tables / collections touched
	HasFilter   bool          // does the write/delete scope to specific rows?
	UsesIndex   bool          // did the query hit an index (vs. full scan)?
	VectorQuery bool          // is this a vector/similarity search?
	RawQuery    string        // original query text, for display in the TUI
}

type OperationKind string

const (
	OpRead         OperationKind = "read"
	OpWrite        OperationKind = "write"
	OpDelete       OperationKind = "delete"
	OpVectorSearch OperationKind = "vector_search"
)

// SessionContext gives an adapter visibility into the current session so
// rules like "repeated near-identical query" or "N+1 pattern" can be
// evaluated without each adapter reimplementing session tracking.
type SessionContext struct {
	SessionID      string
	PriorQueries   []ParsedQuery
	AllowedTargets []string // configured allow-list, empty = no restriction
	MaxVectorAge   time.Duration
}

// RiskFlag is what gets shown in the TUI and stored in the session report.
type RiskFlag struct {
	Rule        string   `json:"rule"`
	Severity    Severity `json:"severity"`
	Message     string   `json:"message"`
	Target      string   `json:"target,omitempty"`
	RowsAtRisk  int      `json:"rows_at_risk,omitempty"`
}

// Adapter is the one interface every database backend must implement.
// Adding a new database means writing one of these — the proxy, TUI,
// and session recorder never need to change.
type Adapter interface {
	// Name returns the dialect identifier used in --dialect and .mcpinspect.yml
	Name() string

	// ParseCall interprets a raw MCP tool call into a ParsedQuery this
	// database's syntax represents (SQL text, Mongo filter doc, CQL, etc).
	ParseCall(call MCPCall) (ParsedQuery, error)

	// AssessRisk applies this dialect's rule set to a parsed query and
	// returns zero or more flags. Rules are intentionally simple and
	// explainable — no scoring model, just "did this pattern match."
	AssessRisk(pq ParsedQuery, ctx SessionContext) []RiskFlag

	// ExtractTables returns the tables/collections a query touches, used
	// for allow-list enforcement and the session summary report.
	ExtractTables(pq ParsedQuery) []string
}