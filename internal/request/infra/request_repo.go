// Package ops is warrant's persistence: the requests and their trail.
//
// It is a small schema on purpose. The access model itself is in git — the
// realm parts and ArgoCD's policy.csv — so nothing here is a copy of who may do
// what. What these tables hold is the workflow: who asked, who decided, and
// which commit carried it out.
package infra

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/kotsmile/warrant/internal/request/entity"
)

// RequestRepo stores the asks.
type RequestRepo struct{ db *sqlx.DB }

// NewRequestRepo wires the repository to a database handle.
func NewRequestRepo(db *sqlx.DB) *RequestRepo { return &RequestRepo{db: db} }

// requestRow is the wire shape. payload is jsonb and decided_at is nullable;
// everything else is a not-null column with an empty-string default, so a
// scan never has to deal with a NULL that means "not yet".
type requestRow struct {
	ID        uuid.UUID  `db:"id"`
	Kind      string     `db:"kind"`
	Payload   []byte     `db:"payload"`
	State     string     `db:"state"`
	Author    string     `db:"requester"`
	Reason    string     `db:"reason"`
	DecidedBy string     `db:"decided_by"`
	Note      string     `db:"note"`
	DecidedAt *time.Time `db:"decided_at"`
	Commit    string     `db:"commit_sha"`
	Error     string     `db:"error"`
	CreatedAt time.Time  `db:"created_at"`
}

const requestCols = `id, kind, payload, state, requester, reason,
                     decided_by, note, decided_at, commit_sha, error, created_at`

func (r requestRow) toEntity() (entity.Request, error) {
	var payload entity.Payload
	if len(r.Payload) > 0 {
		if err := json.Unmarshal(r.Payload, &payload); err != nil {
			return entity.Request{}, fmt.Errorf("decode payload of %s: %w", r.ID, err)
		}
	}
	return entity.Request{
		ID:        r.ID,
		Kind:      entity.Kind(r.Kind),
		Payload:   payload,
		State:     entity.State(r.State),
		Author:    r.Author,
		Reason:    r.Reason,
		DecidedBy: r.DecidedBy,
		Note:      r.Note,
		DecidedAt: r.DecidedAt,
		Commit:    r.Commit,
		Error:     r.Error,
		CreatedAt: r.CreatedAt,
	}, nil
}

// Create writes a new pending request.
func (r *RequestRepo) Create(ctx context.Context, req entity.Request) error {
	payload, err := json.Marshal(req.Payload)
	if err != nil {
		return fmt.Errorf("encode payload: %w", err)
	}
	const q = `
		insert into requests (id, kind, payload, state, requester, reason, created_at)
		values ($1, $2, $3, $4, $5, $6, $7)`
	if _, err := r.db.ExecContext(ctx, q,
		req.ID, req.Kind, payload, req.State, req.Author, req.Reason, req.CreatedAt,
	); err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	return nil
}

// Get is one request.
func (r *RequestRepo) Get(ctx context.Context, id uuid.UUID) (entity.Request, error) {
	var row requestRow
	const q = `select ` + requestCols + ` from requests where id = $1`
	if err := r.db.GetContext(ctx, &row, q, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return entity.Request{}, fmt.Errorf("%s: %w", id, entity.ErrNotFound)
		}
		return entity.Request{}, fmt.Errorf("get request: %w", err)
	}
	return row.toEntity()
}

// List is the queue, newest first.
//
// The filters are optional and independent, expressed as `($n = ” or col = $n)`
// rather than as a string built per call: the query plan stays one plan, and
// there is no place for a caller's value to become SQL.
func (r *RequestRepo) List(ctx context.Context, f entity.Filter) ([]entity.Request, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	const q = `
		select ` + requestCols + `
		  from requests
		 where ($1 = '' or state = $1)
		   and ($2 = '' or kind = $2)
		   and ($3 = '' or requester = $3)
		 order by created_at desc, id
		 limit $4`

	var rows []requestRow
	if err := r.db.SelectContext(ctx, &rows, q, string(f.State), string(f.Kind), f.Mine, limit); err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}
	out := make([]entity.Request, 0, len(rows))
	for _, row := range rows {
		req, err := row.toEntity()
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, nil
}

// Decide moves a request out of pending, and is the ONLY way it leaves that
// state.
//
// The `and state = 'pending'` in the WHERE clause is the whole race resolution:
// two approvers pressing at the same moment both run this statement, Postgres
// serialises them on the row, the first changes it and the second matches
// nothing and is told the decision was already taken. A read-then-write — check
// the state, then update — would leave exactly the window this closes, and the
// symptom would be two audit lines claiming to have decided one request.
func (r *RequestRepo) Decide(
	ctx context.Context, id uuid.UUID, to entity.State, by, note string,
) (entity.Request, error) {
	const q = `
		update requests
		   set state = $2, decided_by = $3, note = $4, decided_at = now()
		 where id = $1 and state = $5
		returning ` + requestCols

	var row requestRow
	err := r.db.GetContext(ctx, &row, q, id, string(to), by, note, string(entity.StatePending))
	if errors.Is(err, sql.ErrNoRows) {
		// No row changed: either it is gone, or somebody else got there first.
		// The two are told apart with a plain read, because "already decided by
		// Ivan" and "no such request" need different words on a screen.
		if _, gerr := r.Get(ctx, id); gerr != nil {
			return entity.Request{}, gerr
		}
		return entity.Request{}, fmt.Errorf("%s: %w", id, entity.ErrNotPending)
	}
	if err != nil {
		return entity.Request{}, fmt.Errorf("decide request: %w", err)
	}
	return row.toEntity()
}

// Applied records the commit that carried an approval out.
func (r *RequestRepo) Applied(ctx context.Context, id uuid.UUID, commit string) error {
	const q = `update requests set commit_sha = $2, error = '' where id = $1`
	if _, err := r.db.ExecContext(ctx, q, id, commit); err != nil {
		return fmt.Errorf("record commit: %w", err)
	}
	return nil
}

// Failed records that an approved request did not reach the repository.
//
// The state moves to failed and the DECISION is left alone: the approval is a
// fact about a person, and un-deciding it would erase that somebody had said
// yes. What a retry needs is a new request, which is also the reviewable thing.
func (r *RequestRepo) Failed(ctx context.Context, id uuid.UUID, reason string) error {
	const q = `update requests set state = $2, error = $3 where id = $1`
	if _, err := r.db.ExecContext(ctx, q, id, string(entity.StateFailed), reason); err != nil {
		return fmt.Errorf("record failure: %w", err)
	}
	return nil
}

// PendingLike finds an open request for the same thing. jsonb equality is the
// comparison — the payload is normalised by entity.Validate before it is ever
// written, so two requests for one grant have byte-identical payloads.
func (r *RequestRepo) PendingLike(
	ctx context.Context, kind entity.Kind, payload entity.Payload,
) (entity.Request, error) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return entity.Request{}, fmt.Errorf("encode payload: %w", err)
	}
	const q = `
		select ` + requestCols + `
		  from requests
		 where state = $1 and kind = $2 and payload = $3::jsonb
		 limit 1`

	var row requestRow
	err = r.db.GetContext(ctx, &row, q, string(entity.StatePending), string(kind), encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return entity.Request{}, entity.ErrNotFound
	}
	if err != nil {
		return entity.Request{}, fmt.Errorf("find pending request: %w", err)
	}
	return row.toEntity()
}
