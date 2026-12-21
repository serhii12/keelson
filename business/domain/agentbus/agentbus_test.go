package agentbus_test

import (
	"errors"
	"testing"

	"github.com/serhii12/keelson/business/domain/agentbus"
)

func TestRunRefusesIllegalMoves(t *testing.T) {
	t.Parallel()
	q, r, w := agentbus.StatusQueued, agentbus.StatusRunning, agentbus.StatusWaitingApproval
	d, f, c := agentbus.StatusDone, agentbus.StatusFailed, agentbus.StatusCanceled
	legal := map[[2]agentbus.Status]bool{
		{q, r}: true, {q, w}: true, {q, f}: true, {q, c}: true,
		{r, r}: true, {r, q}: true, {r, w}: true, {r, d}: true, {r, f}: true, {r, c}: true,
		{w, q}: true, {w, c}: true,
	}
	all := []agentbus.Status{q, r, w, d, f, c}
	for _, from := range all {
		for _, to := range all {
			run := agentbus.Run{Status: from}
			err := run.MoveTo(to)
			switch want := legal[[2]agentbus.Status{from, to}]; {
			case want && err != nil:
				t.Errorf("%s to %s must be allowed: %v", from, to, err)
			case !want && !errors.Is(err, agentbus.ErrBadMove):
				t.Errorf("%s to %s must be refused, got %v", from, to, err)
			case !want && run.Status != from:
				t.Errorf("a refused move from %s changed the status to %s", from, run.Status)
			}
		}
	}
}
