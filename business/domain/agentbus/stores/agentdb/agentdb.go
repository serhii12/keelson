// Package agentdb is the Postgres adapter for agentbus.Storer. Each query
// filters on tenant_id even under Row-Level Security, to use the tenant-leading indexes.
package agentdb

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/sdk/jobs"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Store implements agentbus.Storer.
type Store struct {
	q sqldb.Querier
}

// New returns a Store on q, which is normally a tenant transaction.
func New(q sqldb.Querier) *Store { return &Store{q: q} }

const runColumns = `id, tenant_id, user_id, agent, status, input, output, error, turns,
	input_tokens, output_tokens, cache_read_tokens, compactions, created_at, updated_at,
	scopes, client_id, error_code, cost_micros, context`

// CreateRun implements agentbus.Storer.
func (s *Store) CreateRun(ctx context.Context, r agentbus.Run) error {
	const q = `INSERT INTO agent_runs (` + runColumns + `)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)`
	view, err := json.Marshal(contextRow(r.Context))
	if err != nil {
		return fmt.Errorf("agentdb: encode context: %w", err)
	}
	_, err = s.q.Exec(ctx, q, r.ID, r.TenantID, r.UserID, r.Agent, string(r.Status), r.Input, r.Output, r.Error, r.Turns,
		r.Usage.InputTokens, r.Usage.OutputTokens, r.Usage.CacheReadTokens, r.Compactions, r.CreatedAt, r.UpdatedAt,
		scopes(r.Scopes), r.ClientID, r.ErrorCode, r.CostMicros, view)
	if err != nil {
		return fmt.Errorf("agentdb: create run: %w", sqldb.Duplicate(err, agentbus.ErrExists))
	}
	return nil
}

// UpdateRun implements agentbus.Storer.
func (s *Store) UpdateRun(ctx context.Context, r agentbus.Run) error {
	const q = `UPDATE agent_runs SET status = $3, output = $4, error = $5, turns = $6,
		input_tokens = $7, output_tokens = $8, cache_read_tokens = $9, compactions = $10, updated_at = $11,
		error_code = $12, cost_micros = $13
		WHERE tenant_id = $1 AND id = $2`
	tag, err := s.q.Exec(ctx, q, r.TenantID, r.ID, string(r.Status), r.Output, r.Error, r.Turns,
		r.Usage.InputTokens, r.Usage.OutputTokens, r.Usage.CacheReadTokens, r.Compactions, r.UpdatedAt,
		r.ErrorCode, r.CostMicros)
	if err != nil {
		return fmt.Errorf("agentdb: update run: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return agentbus.ErrNotFound
	}
	return nil
}

// QueryRun implements agentbus.Storer.
func (s *Store) QueryRun(ctx context.Context, tenantID, id uuid.UUID) (agentbus.Run, error) {
	return s.oneRun(ctx, `SELECT `+runColumns+` FROM agent_runs WHERE tenant_id = $1 AND id = $2`, tenantID, id)
}

// LockRun implements agentbus.Storer. The row lock orders a turn, an
// approval and a cancel on the same run.
func (s *Store) LockRun(ctx context.Context, tenantID, id uuid.UUID) (agentbus.Run, error) {
	return s.oneRun(ctx, `SELECT `+runColumns+` FROM agent_runs WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, tenantID, id)
}

func (s *Store) oneRun(ctx context.Context, q string, tenantID, id uuid.UUID) (agentbus.Run, error) {
	rows, err := s.q.Query(ctx, q, tenantID, id)
	if err != nil {
		return agentbus.Run{}, fmt.Errorf("agentdb: query run: %w", err)
	}
	r, err := pgx.CollectExactlyOneRow(rows, scanRun)
	if errors.Is(err, pgx.ErrNoRows) {
		return agentbus.Run{}, agentbus.ErrNotFound
	}
	return r, err
}

// QueryRuns implements agentbus.Storer.
func (s *Store) QueryRuns(ctx context.Context, tenantID, ownerID uuid.UUID, pg page.Page) ([]agentbus.Run, error) {
	args := []any{tenantID}
	q := `SELECT ` + runColumns + ` FROM agent_runs WHERE tenant_id = $1`
	if ownerID != uuid.Nil() {
		args = append(args, ownerID)
		q += fmt.Sprintf(` AND user_id = $%d`, len(args))
	}
	if !pg.Cursor.IsZero() {
		id, err := uuid.Parse(pg.Cursor.ID)
		if err != nil {
			return nil, fmt.Errorf("agentdb: cursor id: %w", err)
		}
		args = append(args, pg.Cursor.Value, id)
		q += fmt.Sprintf(` AND (created_at, id) < ($%d::timestamptz, $%d)`, len(args)-1, len(args))
	}
	args = append(args, pg.Limit)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.q.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("agentdb: query runs: %w", err)
	}
	return pgx.CollectRows(rows, scanRun)
}

func scanRun(row pgx.CollectableRow) (agentbus.Run, error) {
	var r agentbus.Run
	var status string
	var view []byte
	err := row.Scan(&r.ID, &r.TenantID, &r.UserID, &r.Agent, &status, &r.Input, &r.Output, &r.Error, &r.Turns,
		&r.Usage.InputTokens, &r.Usage.OutputTokens, &r.Usage.CacheReadTokens, &r.Compactions, &r.CreatedAt, &r.UpdatedAt,
		&r.Scopes, &r.ClientID, &r.ErrorCode, &r.CostMicros, &view)
	if err != nil {
		return agentbus.Run{}, err
	}
	r.Status = agentbus.Status(status)
	var c contextRow
	if err := json.Unmarshal(view, &c); err != nil {
		return agentbus.Run{}, fmt.Errorf("agentdb: decode context: %w", err)
	}
	r.Context = agentbus.Context(c)
	return r, nil
}

// contextRow is the stored JSON of a run context. Rows written by earlier
// releases hold '{}', which reads as a zero context.
type contextRow struct {
	View        string   `json:"view,omitzero"`
	Query       string   `json:"q,omitzero"`
	Sort        string   `json:"sort,omitzero"`
	SelectedIDs []string `json:"selected_ids,omitzero"`
}

// scopes stores nil as an empty array, because the column is NOT NULL.
func scopes(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Member implements agentbus.Storer.
func (s *Store) Member(ctx context.Context, tenantID, userID uuid.UUID) (bool, error) {
	const q = `SELECT EXISTS (SELECT 1 FROM memberships m JOIN users u ON u.id = m.user_id
		WHERE m.tenant_id = $1 AND m.user_id = $2 AND NOT u.disabled)`
	var ok bool
	if err := s.q.QueryRow(ctx, q, tenantID, userID).Scan(&ok); err != nil {
		return false, fmt.Errorf("agentdb: member: %w", err)
	}
	return ok, nil
}

// Budget implements agentbus.Storer.
func (s *Store) Budget(ctx context.Context, tenantID uuid.UUID) (int64, bool, error) {
	const q = `SELECT monthly_tokens FROM agent_budgets WHERE tenant_id = $1`
	var n int64
	err := s.q.QueryRow(ctx, q, tenantID).Scan(&n)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, fmt.Errorf("agentdb: budget: %w", err)
	}
	return n, true, nil
}

// TokensSince implements agentbus.Storer.
func (s *Store) TokensSince(ctx context.Context, tenantID uuid.UUID, since time.Time) (int64, error) {
	const q = `SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM agent_runs WHERE tenant_id = $1 AND created_at >= $2`
	var n int64
	if err := s.q.QueryRow(ctx, q, tenantID, since).Scan(&n); err != nil {
		return 0, fmt.Errorf("agentdb: tokens since: %w", err)
	}
	return n, nil
}

// AppendMessages implements agentbus.Storer. The caller holds the run lock,
// so reading the next sequence number cannot race.
func (s *Store) AppendMessages(ctx context.Context, tenantID, runID uuid.UUID, msgs []agentbus.Message) error {
	if len(msgs) == 0 {
		return nil
	}
	var next int
	const qSeq = `SELECT COALESCE(MAX(seq), 0) + 1 FROM agent_messages WHERE tenant_id = $1 AND run_id = $2`
	if err := s.q.QueryRow(ctx, qSeq, tenantID, runID).Scan(&next); err != nil {
		return fmt.Errorf("agentdb: next seq: %w", err)
	}

	const q = `INSERT INTO agent_messages (tenant_id, run_id, seq, role, content) VALUES ($1, $2, $3, $4, $5)`
	for i, m := range msgs {
		data, err := json.Marshal(toRow(m))
		if err != nil {
			return fmt.Errorf("agentdb: encode message: %w", err)
		}
		if _, err := s.q.Exec(ctx, q, tenantID, runID, next+i, string(m.Role), data); err != nil {
			return fmt.Errorf("agentdb: append message: %w", err)
		}
	}
	return nil
}

// Messages implements agentbus.Storer.
func (s *Store) Messages(ctx context.Context, tenantID, runID uuid.UUID) ([]agentbus.Message, error) {
	const q = `SELECT seq, content FROM agent_messages WHERE tenant_id = $1 AND run_id = $2 ORDER BY seq`
	rows, err := s.q.Query(ctx, q, tenantID, runID)
	if err != nil {
		return nil, fmt.Errorf("agentdb: messages: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (agentbus.Message, error) {
		var seq int
		var data []byte
		if err := row.Scan(&seq, &data); err != nil {
			return agentbus.Message{}, err
		}
		var m messageRow
		if err := json.Unmarshal(data, &m); err != nil {
			return agentbus.Message{}, err
		}
		return m.toBus(seq), nil
	})
}

// messageRow is the stored JSON of one message. Its shape must not change:
// rows written by earlier releases are read with it.
type messageRow struct {
	Role       string        `json:"role"`
	Content    string        `json:"content,omitempty"`
	ToolCalls  []toolCallRow `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type toolCallRow struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

func toRow(m agentbus.Message) messageRow {
	r := messageRow{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
	for _, tc := range m.ToolCalls {
		r.ToolCalls = append(r.ToolCalls, toolCallRow(tc))
	}
	return r
}

func (r messageRow) toBus(seq int) agentbus.Message {
	m := agentbus.Message{Seq: seq, Role: agentbus.Role(r.Role), Content: r.Content, ToolCallID: r.ToolCallID}
	for _, tc := range r.ToolCalls {
		m.ToolCalls = append(m.ToolCalls, agentbus.ToolCall(tc))
	}
	return m
}

const approvalColumns = `id, tenant_id, run_id, tool_call_id, tool, arguments, status, decided_by, decided_at, applied, created_at`

// CreateApproval implements agentbus.Storer.
func (s *Store) CreateApproval(ctx context.Context, a agentbus.Approval) error {
	const q = `INSERT INTO agent_approvals (id, tenant_id, run_id, tool_call_id, tool, arguments, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	_, err := s.q.Exec(ctx, q, a.ID, a.TenantID, a.RunID, a.ToolCallID, a.Tool, []byte(a.Arguments), string(a.Status), a.CreatedAt)
	if err != nil {
		return fmt.Errorf("agentdb: create approval: %w", err)
	}
	return nil
}

// UpdateApproval implements agentbus.Storer.
func (s *Store) UpdateApproval(ctx context.Context, a agentbus.Approval) error {
	const q = `UPDATE agent_approvals SET status = $3, decided_by = $4, decided_at = $5, applied = $6
		WHERE tenant_id = $1 AND id = $2`
	var decidedBy *uuid.UUID
	var decidedAt *time.Time
	if a.DecidedBy != uuid.Nil() {
		decidedBy, decidedAt = &a.DecidedBy, &a.DecidedAt
	}
	tag, err := s.q.Exec(ctx, q, a.TenantID, a.ID, string(a.Status), decidedBy, decidedAt, a.Applied)
	if err != nil {
		return fmt.Errorf("agentdb: update approval: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return agentbus.ErrNotFound
	}
	return nil
}

// Approvals implements agentbus.Storer.
func (s *Store) Approvals(ctx context.Context, tenantID, runID uuid.UUID) ([]agentbus.Approval, error) {
	const q = `SELECT ` + approvalColumns + ` FROM agent_approvals WHERE tenant_id = $1 AND run_id = $2 ORDER BY created_at, id`
	rows, err := s.q.Query(ctx, q, tenantID, runID)
	if err != nil {
		return nil, fmt.Errorf("agentdb: approvals: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (agentbus.Approval, error) {
		var a agentbus.Approval
		var args []byte
		var status string
		var decidedBy *uuid.UUID
		var decidedAt *time.Time
		err := row.Scan(&a.ID, &a.TenantID, &a.RunID, &a.ToolCallID, &a.Tool, &args, &status, &decidedBy, &decidedAt, &a.Applied, &a.CreatedAt)
		a.Arguments = jsontext.Value(args)
		a.Status = agentbus.ApprovalStatus(status)
		if decidedBy != nil {
			a.DecidedBy = *decidedBy
		}
		if decidedAt != nil {
			a.DecidedAt = *decidedAt
		}
		return a, err
	})
}

// EnqueueTurn implements agentbus.Storer on the same transaction, so the
// turn job commits or rolls back with the messages.
func (s *Store) EnqueueTurn(ctx context.Context, tenantID, runID uuid.UUID) error {
	return jobs.Enqueue(ctx, s.q, tenantID, agentbus.TurnJob, agentbus.TurnPayload{RunID: runID}, time.Now())
}

// ActiveRuns implements agentbus.Storer.
func (s *Store) ActiveRuns(ctx context.Context, tenantID uuid.UUID) (int, error) {
	if _, err := s.q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('agent_runs.start:' || $1::text, 0))`, tenantID); err != nil {
		return 0, fmt.Errorf("agentdb: lock active runs: %w", err)
	}
	const q = `SELECT count(*) FROM agent_runs WHERE tenant_id = $1 AND status IN ('queued', 'running')`
	var n int
	if err := s.q.QueryRow(ctx, q, tenantID).Scan(&n); err != nil {
		return 0, fmt.Errorf("agentdb: active runs: %w", err)
	}
	return n, nil
}

const feedbackColumns = `tenant_id, run_id, user_id, rating, comment, corrected_output, created_at, updated_at`

// UpsertFeedback implements agentbus.Storer. A second rating keeps the first created_at.
func (s *Store) UpsertFeedback(ctx context.Context, f agentbus.Feedback) (agentbus.Feedback, error) {
	const q = `INSERT INTO agent_feedback (` + feedbackColumns + `) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tenant_id, run_id, user_id) DO UPDATE
		SET rating = EXCLUDED.rating, comment = EXCLUDED.comment, corrected_output = EXCLUDED.corrected_output, updated_at = EXCLUDED.updated_at
		RETURNING ` + feedbackColumns
	rows, err := s.q.Query(ctx, q, f.TenantID, f.RunID, f.UserID, string(f.Rating), f.Comment, f.CorrectedOutput, f.CreatedAt, f.UpdatedAt)
	if err != nil {
		return agentbus.Feedback{}, fmt.Errorf("agentdb: upsert feedback: %w", err)
	}
	return pgx.CollectExactlyOneRow(rows, scanFeedback)
}

// Feedback implements agentbus.Storer.
func (s *Store) Feedback(ctx context.Context, tenantID, runID uuid.UUID) ([]agentbus.Feedback, error) {
	const q = `SELECT ` + feedbackColumns + ` FROM agent_feedback WHERE tenant_id = $1 AND run_id = $2 ORDER BY created_at, user_id`
	rows, err := s.q.Query(ctx, q, tenantID, runID)
	if err != nil {
		return nil, fmt.Errorf("agentdb: feedback: %w", err)
	}
	return pgx.CollectRows(rows, scanFeedback)
}

func scanFeedback(row pgx.CollectableRow) (agentbus.Feedback, error) {
	var f agentbus.Feedback
	var rating string
	err := row.Scan(&f.TenantID, &f.RunID, &f.UserID, &rating, &f.Comment, &f.CorrectedOutput, &f.CreatedAt, &f.UpdatedAt)
	f.Rating = agentbus.Rating(rating)
	return f, err
}
