// Package launchsettings defines the user-editable settings shared by an
// executor account and the runtime executor configuration.
package launchsettings

// Settings contains only values with the same meaning at both boundaries.
// Account identity, instructions, credentials, dependencies, and per-session
// snapshots intentionally remain outside this projection.
type Settings struct {
	// DatabasePath is the fileexplorer SQLite database containing the file index.
	DatabasePath string `form:"database_path"`
	// RootPath is the filesystem root corresponding to indexed paths.
	RootPath string `form:"root_path"`
	// Subdirectory optionally scopes a run beneath RootPath.
	Subdirectory string `form:"subdirectory"`
	// FileExplorerURL is the fileexplorer base URL used to refresh its index.
	FileExplorerURL string `form:"fileexplorer_url"`
	// GatewayURL is the OpenClaw Gateway base URL.
	GatewayURL string `form:"gateway_url"`
	// AgentID selects the OpenClaw agent receiving each request.
	AgentID string `form:"agent_id"`
}
