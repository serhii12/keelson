//go:build evalmodel

package main

import (
	"testing"

	"github.com/serhii12/keelson/business/domain/agentbus/evals"
	"github.com/serhii12/keelson/foundation/config"
)

// TestEvalAnswersPassTheModelGrader asks the model from the LLM_* settings
// to judge each recorded answer against its rubric. It calls a real model,
// so it builds only with -tags evalmodel and never runs in CI.
func TestEvalAnswersPassTheModelGrader(t *testing.T) {
	var cfg Config
	if err := config.Parse(nil, &cfg, config.Lookup()); err != nil {
		t.Fatal(err)
	}
	m := newModel(cfg)
	if m == nil {
		t.Fatal("set LLM_PROVIDER, LLM_MODEL and LLM_API_KEY to grade with a model")
	}
	set, err := evals.Set()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range set {
		if c.Rubric == "" || c.Answer() == "" {
			continue
		}
		pass, why, err := evals.Grade(t.Context(), m, c, c.Answer())
		switch {
		case err != nil:
			t.Errorf("%s: %v", c.Name, err)
		case !pass:
			t.Errorf("%s: the grader failed the answer: %s", c.Name, why)
		}
	}
}
