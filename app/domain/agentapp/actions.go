package agentapp

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/stores/agentdb"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/types/feature"
	"github.com/serhii12/keelson/business/types/scope"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// Actions returns the agent run and agent memory actions for the registry.
func Actions() []action.Def {
	m := newMemoryActions()
	return []action.Def{rateAction(), m.list, m.set, m.delete}
}

// MaxCorrection is the longest corrected output in characters. api/openapi.json must match it.
const MaxCorrection = 4000

// RateRun is the rate input.
type RateRun struct {
	RunID           string `json:"run_id" schema:"format=uuid,maxLength=36" doc:"Agent run id."`
	Rating          string `json:"rating" schema:"enum=up|down"`
	Comment         string `json:"comment,omitzero" schema:"maxLength=2000"`
	CorrectedOutput string `json:"corrected_output,omitzero" schema:"maxLength=4000" doc:"The answer the run should have given."`
}

// Validate checks the free-text lengths in characters.
func (r RateRun) Validate() error {
	var fe web.FieldErrors
	if r.Rating != string(agentbus.RatingUp) && r.Rating != string(agentbus.RatingDown) {
		fe.Add("rating", "must be up or down")
	}
	if len([]rune(r.Comment)) > 2000 {
		fe.Add("comment", "must be at most 2000 characters")
	}
	if len([]rune(r.CorrectedOutput)) > MaxCorrection {
		fe.Add("corrected_output", "must be at most 4000 characters")
	}
	return fe.Err()
}

// RunRating is the HTTP body of a rating; the run id comes from the path.
type RunRating struct {
	Rating          string `json:"rating"`
	Comment         string `json:"comment"`
	CorrectedOutput string `json:"corrected_output"`
}

// Feedback is the stored rating.
type Feedback struct {
	RunID           string `json:"run_id"`
	Rating          string `json:"rating"`
	Comment         string `json:"comment"`
	CorrectedOutput string `json:"corrected_output"`
	UpdatedAt       string `json:"updated_at"`
}

var errRunNotFound = action.Fail(action.NotFound, "Agent run not found.", "Use the run id from the run's page or its agent_run.finished event.")

func rateAction() *action.Action[RateRun, Feedback] {
	return &action.Action[RateRun, Feedback]{
		Name: "rate_agent_run", Title: "Rate an agent run", Toolset: "agents", Feature: feature.Agents,
		Class: action.Update, Risk: action.Risk{Stakes: action.Low, Reversible: true}, Scope: scope.AgentsRun,
		Description: "Rate an agent run up or down for the user, with an optional comment and the answer it should have given. " +
			"A new rating replaces the user's earlier one. A down rating with a correction becomes an eval case.",
		Pattern: `Report a wrong agent answer: rate_agent_run {"run_id":"<id>","rating":"down","corrected_output":"<the right answer>"}`,
		Run:     rate,
	}
}

func rate(ctx context.Context, c action.Caller, in RateRun) (Feedback, error) {
	runID, err := uuid.Parse(in.RunID)
	if err != nil {
		return Feedback{}, errRunNotFound
	}
	f, err := agentbus.New(agentdb.New(c.Q)).Rate(ctx, agentbus.Feedback{
		TenantID: c.TenantID, RunID: runID, UserID: c.UserID, Rating: agentbus.Rating(in.Rating),
		Comment: in.Comment, CorrectedOutput: in.CorrectedOutput,
	}, c.Admin)
	switch {
	case errors.Is(err, agentbus.ErrNotFound):
		return Feedback{}, errRunNotFound
	case err != nil:
		return Feedback{}, err
	}
	err = auditbus.New(auditdb.New(c.Q)).Record(ctx, auditbus.Event{
		TenantID: c.TenantID, UserID: c.UserID, Actor: c.Actor, Action: "agent.feedback", Outcome: in.Rating, IP: c.IP, TraceID: otel.TraceID(ctx),
	})
	if err != nil {
		return Feedback{}, err
	}
	return Feedback{
		RunID: f.RunID.String(), Rating: string(f.Rating), Comment: f.Comment, CorrectedOutput: f.CorrectedOutput,
		UpdatedAt: f.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}, nil
}

func bindRate(r *http.Request) (RateRun, error) {
	var in RunRating
	if err := web.Decode(r, &in); err != nil {
		return RateRun{}, err
	}
	return RateRun{RunID: web.Param(r, "id"), Rating: in.Rating, Comment: in.Comment, CorrectedOutput: in.CorrectedOutput}, nil
}

func respondFeedback(f Feedback) web.Encoder { return web.JSON{Value: f} }
