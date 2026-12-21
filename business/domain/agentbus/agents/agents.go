// Package agents lists every agent that a run can start.
package agents

import (
	"github.com/serhii12/keelson/business/domain/agentbus/agents/projectsummarizer"
	"github.com/serhii12/keelson/business/sdk/agent"
)

// All returns every agent by name.
func All() map[string]agent.Definition {
	return map[string]agent.Definition{
		projectsummarizer.Name: projectsummarizer.New(),
	}
}
