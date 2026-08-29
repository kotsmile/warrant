import { StatusBadge, XIcon } from "@/components";
import { useState } from "react";

import { useApprove, useGroupPaths, useMeta, useReject, useRequest } from "@/features/queries";
import { ApiError } from "@/shared/api/client";
import type { AccessRequest } from "@/shared/api/types";
import { Button, TextInput } from "@/shared/ui/Form";
import { Card, Note, Page, Section } from "@/shared/ui/Page";
import { approval, type Verdict } from "@/shared/lib/approval";
import { describeSelector, parseAccess, rootGroup } from "@/shared/lib/access";
import { AccessTokens, GroupTokens } from "@/widgets/Identifier";
import { formatTime } from "@/shared/lib/format";
import {
  accountAddress,
  actionLabel,
  KIND_LABEL,
  requestBadge,
  requestSummary,
} from "@/shared/lib/request";

/**
 * One request, with the decision on it.
 *
 * The screen is built around a single fact: the person reading it is either the
 * one who asked or the one who decides, and those two want opposite things from
 * it. So the verdict — may you decide this, and why not — is drawn as a sentence
 * above the buttons rather than left implicit in a disabled control.
 */
export function RequestView({ id, onUser }: { id: string; onUser: (username: string) => void }) {
  const request = useRequest(id);
  const meta = useMeta();
  const paths = useGroupPaths();

  if (request.error) {
    return (
      <Page title="Request" subtitle={id}>
        <p className="text-sm text-destructive">{(request.error as ApiError).message}</p>
      </Page>
    );
  }
  if (!request.data) {
    return (
      <Page title="Request" subtitle={id}>
        <Note>Loading…</Note>
      </Page>
    );
  }

  const data = request.data;
  const badge = requestBadge(data);
  const verdict = approval(data, meta.data?.user);

  return (
    <Page
      title={requestSummary(data)}
      subtitle={
        <>
          {KIND_LABEL[data.kind]} · author{" "}
          <button
            onClick={() => onUser(data.author)}
            className="cursor-pointer underline-offset-2 hover:underline"
          >
            {data.author}
          </button>{" "}
          · {formatTime(data.createdAt)}
        </>
      }
      actions={<StatusBadge status={badge.status} paused={badge.paused} label={badge.label} />}
    >
      {data.reason && (
        <Section title="Why">
          <Card>
            <p className="text-sm text-foreground">{data.reason}</p>
          </Card>
        </Section>
      )}

      <Section title="What approval does">
        <Card>
          <dl className="grid grid-cols-[8rem_1fr] gap-x-3 gap-y-1 text-sm">
            {data.role && (
              <>
                <dt className="text-muted-foreground">Access</dt>
                <dd>
                  <AccessTokens access={data.role} paths={paths} />
                </dd>
              </>
            )}
            {data.role && <Line label="Covers" value={describeSelector(parseAccess(data.role).selector, paths)} />}
            {data.subject && <Subject label="Subject" value={data.subject} />}
            {data.group && <Subject label="Group" value={data.group} />}
            {data.user && <Line label="User" mono value={data.user} />}
            {/* Who the account is FOR. An approver deciding an onboarding is
                recognising a person, and a nickname is not one. */}
            {(data.firstName || data.lastName) && (
              <Line
                label="Name"
                value={[data.firstName, data.lastName].filter(Boolean).join(" ")}
              />
            )}
            {/* What approval MAKES, rather than what was typed: the address and
                the group are warrant's to derive, and they are the half of a
                user.create nobody filled in. */}
            {data.kind === "user.create" && data.user && (
              <>
                <Line label="Address" mono value={accountAddress(data.user)} />
                <Subject label="Group" value={rootGroup()} />
              </>
            )}
            {data.path && <Subject label="Path" value={data.path} />}
            {/* Every approver, not the first one: they are additive, and a
                screen naming only the group admin sends people chasing one
                person when the system's admin could have decided it. */}
            {data.approvers && data.approvers.length > 0 && (
              <>
                <dt className="text-muted-foreground">Decided by</dt>
                <dd className="flex flex-col gap-1">
                  {data.approvers.map((role) => (
                    <AccessTokens key={role} access={role} paths={paths} />
                  ))}
                </dd>
              </>
            )}
          </dl>
          {/* The routing narrowed and said why — a stale manifest, not a
              failure, so it is a warning next to the approver rather than an
              error. Without it the fallback reads as an unexplained "only
              system admins can decide this". */}
          {data.approverNote && (
            <p className="mt-2 rounded-lg bg-warning/10 px-2 py-1 text-meta text-warning">
              {data.approverNote}
            </p>
          )}
          <p className="mt-2 text-meta text-muted-foreground">
            Warrant rewrites the realm part files from its model, commits as bot-warrant and then
            asks Keycloak whether the change landed.
          </p>
        </Card>
      </Section>

      {data.status === "pending" ? (
        <Decision request={data} verdict={verdict} />
      ) : (
        <Section title="Decision">
          <Card>
            <p className="text-sm text-foreground">
              {data.status === "rejected" ? "Rejected" : "Approved"} by{" "}
              {data.decidedBy ?? "somebody"} · {formatTime(data.decidedAt)}
            </p>
            {data.decisionNote && (
              <p className="mt-1 text-sm text-muted-foreground">{data.decisionNote}</p>
            )}
            {/* Decided yes and not applied. The decision stands, so it is not a
                rejection — the error is what somebody has to act on. */}
            {data.status === "failed" && data.error && (
              <p className="mt-1 rounded-lg bg-destructive/10 px-2 py-1 text-meta text-destructive">
                The change did not land: {data.error}
              </p>
            )}
            {data.commit && (
              <p className="mt-1 font-mono text-meta text-muted-foreground">
                {data.commitUrl ? (
                  <a
                    href={data.commitUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="underline-offset-2 hover:underline"
                  >
                    {data.commit}
                  </a>
                ) : (
                  data.commit
                )}
              </p>
            )}
          </Card>
        </Section>
      )}

      {data.events && data.events.length > 0 && (
        <Section title="History">
          <div className="space-y-1">
            {data.events.map((event, i) => (
              <div
                key={`${event.at}-${i}`}
                className="flex flex-wrap items-baseline gap-2 rounded-card border border-border bg-card px-3 py-1.5 text-xs"
              >
                <span className="w-36 shrink-0 text-muted-foreground">{formatTime(event.at)}</span>
                <span className="text-foreground">{event.actor}</span>
                <span className="text-muted-foreground">{actionLabel(event.action)}</span>
                {event.note && <span className="text-muted-foreground">· {event.note}</span>}
              </div>
            ))}
          </div>
        </Section>
      )}
    </Page>
  );
}

/** A subject is a path when it names a node and a handle when it names a person. */
function Subject({ label, value }: { label: string; value: string }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd>{value.startsWith("/") ? <GroupTokens path={value} /> : <span className="font-mono">{value}</span>}</dd>
    </>
  );
}

function Line({ label, value, mono = false }: { label: string; value: string; mono?: boolean }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className={`text-foreground ${mono ? "font-mono" : ""}`}>{value}</dd>
    </>
  );
}

function Decision({ request, verdict }: { request: AccessRequest; verdict: Verdict }) {
  const { allowed, canReject, reason } = verdict;
  const [note, setNote] = useState("");
  const approve = useApprove(request.id);
  const reject = useReject(request.id);
  const busy = approve.isPending || reject.isPending;
  const error = (approve.error ?? reject.error) as ApiError | null;

  return (
    <Section title="Decision">
      <Card>
        {/* Why the buttons are what they are, in words rather than as a
            mystery disabled state. */}
        <p className="mb-3 text-sm text-muted-foreground">{reason}</p>

        <div className="flex flex-wrap items-center gap-2">
          <TextInput
            value={note}
            onChange={(e) => setNote(e.target.value)}
            placeholder="note (optional)"
            disabled={(!allowed && !canReject) || busy}
            className="min-w-64 flex-1"
          />
          <Button
            onClick={() => approve.mutate(note.trim() || undefined)}
            disabled={!allowed || busy}
            title={allowed ? undefined : reason}
          >
            {approve.isPending ? "Approving…" : "Approve"}
          </Button>
          {/* Rejecting is a WIDER door than approving: the author may withdraw
              their own ask whatever they hold. Sharing one `allowed` flag left
              them with a dead button on the one request they are entitled to
              close, while the server would have accepted it. */}
          <Button
            tone="danger"
            icon
            onClick={() => reject.mutate(note.trim() || undefined)}
            disabled={!canReject || busy}
            title={canReject ? (allowed ? "Reject this request" : "Withdraw your request") : reason}
            label={allowed ? "Reject this request" : "Withdraw your request"}
          >
            {reject.isPending ? "…" : <XIcon size={13} />}
          </Button>
        </div>

        {error && <p className="mt-2 text-sm text-destructive">{error.message}</p>}
      </Card>
    </Section>
  );
}
