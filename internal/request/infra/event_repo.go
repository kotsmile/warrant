package infra

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	"github.com/kotsmile/warrant/internal/request/entity"
)

// EventRepo is the append-only trail behind one request's history and the
// global audit feed.
//
// Append-only by use, not by a trigger: nothing in this package updates or
// deletes a row, and there is no method that could. An audit log with an update
// path is one whose contents are an opinion.
type EventRepo struct{ db *sqlx.DB }

// NewEventRepo wires the repository to a database handle.
func NewEventRepo(db *sqlx.DB) *EventRepo { return &EventRepo{db: db} }

type eventRow struct {
	ID        int64     `db:"id"`
	RequestID uuid.UUID `db:"request_id"`
	At        time.Time `db:"at"`
	Actor     string    `db:"actor"`
	Action    string    `db:"action"`
	Summary   string    `db:"summary"`
	Note      string    `db:"note"`
	Detail    string    `db:"detail"`
}

const eventCols = `id, request_id, at, actor, action, summary, note, detail`

func (e eventRow) toEntity() entity.Event {
	return entity.Event{
		ID: e.ID, RequestID: e.RequestID, At: e.At, Actor: e.Actor,
		Action: e.Action, Summary: e.Summary, Note: e.Note, Detail: e.Detail,
	}
}

// Append writes one line of the trail.
func (r *EventRepo) Append(ctx context.Context, e entity.Event) error {
	const q = `
		insert into request_events (request_id, at, actor, action, summary, note, detail)
		values ($1, $2, $3, $4, $5, $6, $7)`
	if _, err := r.db.ExecContext(ctx, q,
		e.RequestID, e.At, e.Actor, e.Action, e.Summary, e.Note, e.Detail,
	); err != nil {
		return fmt.Errorf("append event: %w", err)
	}
	return nil
}

// ForRequest is one request's history, oldest first — the order it happened in,
// which is the order it reads in.
func (r *EventRepo) ForRequest(ctx context.Context, id uuid.UUID) ([]entity.Event, error) {
	const q = `select ` + eventCols + ` from request_events where request_id = $1 order by id`
	return r.query(ctx, q, id)
}

// Feed is everything, newest first.
func (r *EventRepo) Feed(ctx context.Context, limit int) ([]entity.Event, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	const q = `select ` + eventCols + ` from request_events order by at desc, id desc limit $1`
	return r.query(ctx, q, limit)
}

func (r *EventRepo) query(ctx context.Context, q string, args ...any) ([]entity.Event, error) {
	var rows []eventRow
	if err := r.db.SelectContext(ctx, &rows, q, args...); err != nil {
		return nil, fmt.Errorf("select events: %w", err)
	}
	out := make([]entity.Event, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toEntity())
	}
	return out, nil
}
