// Package scope names the OAuth scopes. Business code needs them too, to
// cap what an agent may do, so they live below the app layer.
package scope

// Scopes a credential or an agent can hold.
const (
	ProjectsRead  = "projects:read"
	ProjectsWrite = "projects:write"
	AgentsRun     = "agents:run"
	Webhooks      = "webhooks:manage"
	ActivityRead  = "activity:read"
)
