// Package adapters: registry. This is the only file that needs to change
// when adding a new database to the CLI/config surface — the proxy code
// itself never references a concrete adapter type, only the Adapter
// interface, via this registry.
package adapters

import "fmt"

func New(dialect string) (Adapter, error) {
	switch dialect {
	case "postgres", "postgresql":
		return NewPostgresAdapter(), nil
	case "cockroachdb", "cockroach":
		return NewCockroachDBAdapter(), nil
	case "mysql":
		return NewMySQLAdapter(), nil
	case "mongodb", "mongo":
		return NewMongoAdapter(), nil
	case "cassandra", "scylla", "scylladb":
		return NewCassandraAdapter(), nil
	default:
		return nil, fmt.Errorf(
			"unknown dialect %q — supported: postgres, cockroachdb, mysql, mongodb, cassandra "+
				"(or implement the Adapter interface for your database and register it here)",
			dialect,
		)
	}
}

// DetectFromMCPMetadata inspects an MCP server's initialize/handshake
// response for hints about which database it's backed by, so most users
// never need to pass --dialect explicitly. Falls back to "" (caller must
// then require --dialect) if nothing recognizable is found.
func DetectFromMCPMetadata(serverName, serverVersion string) string {
	// Real implementation matches on serverName strings the way an MCP
	// initialize handshake reports them, e.g. "cockroachdb-mcp-server",
	// "postgres-mcp", "mongodb-mcp-server". Left minimal here — this is
	// the one place worth spending real effort once adapters exist for
	// enough servers to have example handshake payloads to test against.
	known := map[string]string{
		"cockroachdb-mcp-server": "cockroachdb",
		"postgres-mcp":           "postgres",
		"mysql-mcp":              "mysql",
		"mongodb-mcp-server":     "mongodb",
		"cassandra-mcp":          "cassandra",
	}
	if d, ok := known[serverName]; ok {
		return d
	}
	return ""
}