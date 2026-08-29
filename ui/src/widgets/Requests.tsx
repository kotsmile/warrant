import { Chip, StatusBadge } from "@/components";
import { useState } from "react";

import { useMeta, useRequests } from "@/features/queries";
import type { AccessRequest, RequestKind, RequestStatus } from "@/shared/api/types";
import { Field, Select } from "@/shared/ui/Form";
import { Card, Note, Page } from "@/shared/ui/Page";
import { approval } from "@/shared/lib/approval";
import { formatTime } from "@/shared/lib/format";
import { KIND_LABEL, requestBadge, requestSummary } from "@/shared/lib/request";

const STATUSES: { value: RequestStatus; label: string }[] = [
  { value: "pending", label: "pending" },
  { value: "approved", label: "approved" },
  { value: "rejected", label: "rejected" },
];

const KINDS = (Object.keys(KIND_LABEL) as RequestKind[]).map((kind) => ({
  value: kind,
  label: KIND_LABEL[kind],
}));

type Whose = "" | "mine" | "decide";

/**
 * Every request, filtered three ways: what state it is in, what kind it is, and
 * whose problem it is. "Waiting on me" is the one people actually open the
 * screen for — and it deliberately excludes their own requests, because those
 * are never waiting on them.
 */
export function Requests({ onOpen }: { onOpen: (id: string) => void }) {
  const [status, setStatus] = useState<RequestStatus | "">("pending");
  const [kind, setKind] = useState<RequestKind | "">("");
  const [whose, setWhose] = useState<Whose>("");
  const meta = useMeta();

  const requests = useRequests({
    status: status || undefined,
    kind: kind || undefined,
    mine: whose === "mine" || undefined,
  });

  const rows = (requests.data ?? []).filter(
    (request) => whose !== "decide" || approval(request, meta.data?.user).allowed,
  );

  return (
    <Page title="Requests" subtitle="What has been asked for, and what is waiting on a decision.">
      <Card className="mb-4">
        <div className="flex flex-wrap items-start gap-3">
          <Field label="Status">
            <Select value={status} onChange={setStatus} placeholder="Any" options={STATUSES} />
          </Field>
          <Field label="Kind">
            <Select value={kind} onChange={setKind} placeholder="Any" options={KINDS} />
          </Field>
          <Field label="Whose">
            <Select<Exclude<Whose, "">>
              value={whose}
              onChange={setWhose}
              placeholder="Everyone's"
              options={[
                { value: "mine", label: "Mine" },
                { value: "decide", label: "Waiting on me" },
              ]}
            />
          </Field>
        </div>
      </Card>

      {requests.isLoading && <Note>Loading…</Note>}
      {requests.error && (
        <p className="text-sm text-destructive">{(requests.error as Error).message}</p>
      )}
      {!requests.isLoading && rows.length === 0 && (
        <Note>
          {whose === "decide"
            ? "Nothing is waiting on you."
            : "Nothing matches those filters."}
        </Note>
      )}

      <div className="space-y-2">
        {rows.map((request) => (
          <Row
            key={request.id}
            request={request}
            mine={request.author === meta.data?.user}
            onOpen={() => onOpen(request.id)}
          />
        ))}
      </div>
    </Page>
  );
}

function Row({
  request,
  mine,
  onOpen,
}: {
  request: AccessRequest;
  mine: boolean;
  onOpen: () => void;
}) {
  const badge = requestBadge(request);
  return (
    <Card>
      <button onClick={onOpen} className="flex w-full cursor-pointer flex-col text-left">
        <span className="flex flex-wrap items-baseline gap-2">
          <span className="text-sm text-foreground">{requestSummary(request)}</span>
          <span className="text-meta text-muted-foreground">{KIND_LABEL[request.kind]}</span>
          <span className="flex-1" />
          {/* The queue carries the fact, the detail screen carries the
              sentence: a row has no space for a paragraph, and a tooltip is
              read after somebody wondered why. */}
          {request.approverNote && (
            <Chip tone="warning" title={request.approverNote}>
              approvers narrowed
            </Chip>
          )}
          <StatusBadge status={badge.status} paused={badge.paused} label={badge.label} />
        </span>
        <span className="mt-0.5 text-meta text-muted-foreground">
          author {mine ? "you" : request.author} · {formatTime(request.createdAt)}
          {request.status === "pending" && request.approver ? ` · ${request.approver}` : ""}
          {request.decidedBy ? ` · decided by ${request.decidedBy}` : ""}
        </span>
      </button>
    </Card>
  );
}
