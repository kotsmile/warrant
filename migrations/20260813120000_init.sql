-- +goose Up
-- +goose StatementBegin

-- warrant's whole schema: the workflow, and nothing else.
--
-- What it deliberately does NOT hold is the access model. Who is in which
-- group, which group grants which role, what a role means — all of that lives
-- in git (the Keycloak realm parts and ArgoCD's policy.csv), because access in
-- this platform is a reviewed commit. A copy here would be a second source of
-- truth that drifts, and the drift would be invisible: the console would show
-- one thing and the cluster would enforce another.
--
-- So these two tables answer only "who asked for what, who decided, and which
-- commit carried it out".

create table requests (
    id uuid primary key,
    -- kind and payload are the ask. payload is jsonb rather than columns
    -- because the four kinds share almost no fields, and a table with a
    -- nullable column per kind cannot express "a group.join has no role" — it
    -- can only leave it null, which is also what a lost value looks like.
    -- The shape IS checked, in entity.Request.Validate, before anything is
    -- written; this column is the storage, not the contract.
    kind text not null,
    payload jsonb not null default '{}'::jsonb,

    state text not null,
    requester text not null,
    reason text not null default '',

    decided_by text not null default '',
    note text not null default '',
    decided_at timestamptz,

    -- commit is the sha that applied it. Empty on a rejected request, and on an
    -- approved one whose push has not landed — the state the UI reads as
    -- "decided, not yet applied".
    commit_sha text not null default '',
    -- error is why a failed request failed, in the provisioner's own words.
    error text not null default '',

    created_at timestamptz not null default now()
);

-- The queue view: every screen that matters opens on the pending requests,
-- newest first, and that is the one query worth an index here. The table is
-- small by construction — one row per access decision this organisation makes.
create index requests_state_created_at_idx on requests (state, created_at desc);
create index requests_requester_idx on requests (requester);

-- The trail. Filed, approved, applied and failed are separate ROWS rather than
-- columns on the request above, because they happen at different times to
-- different people — and the question an incident asks is "what happened, in
-- order", which a row with three timestamps stops being able to answer the
-- moment anything goes round twice (an approval that failed to push and was
-- retried is the ordinary case, not the exotic one).
--
-- It is append-only by convention and by use: nothing in the service updates or
-- deletes a row here.
create table request_events (
    id bigserial primary key,
    request_id uuid not null references requests (id) on delete cascade,
    at timestamptz not null default now(),
    -- actor is the handle that did it, or 'warrant' for the steps the service
    -- takes on its own (applying a change, recording a failure).
    actor text not null,
    action text not null,
    -- summary is the request's description AT THE TIME, copied rather than
    -- joined: the audit feed reads without a join, and it stays legible after
    -- the request has become something else.
    summary text not null default '',
    note text not null default '',
    -- detail is the commit sha for an applied event, the error for a failed one.
    detail text not null default ''
);

create index request_events_request_id_idx on request_events (request_id, id);
-- The global feed is "everything, newest first".
create index request_events_at_idx on request_events (at desc);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
drop table if exists request_events;
drop table if exists requests;
-- +goose StatementEnd
