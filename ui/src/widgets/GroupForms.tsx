import { useState } from "react";

import { useCreateRequest, useGroupPaths } from "@/features/queries";
import { ApiError } from "@/shared/api/client";
import { Button, Field, Select, TextInput } from "@/shared/ui/Form";
import { Card } from "@/shared/ui/Page";
import { displayPath, pathToSelector } from "@/shared/lib/access";
import { SubjectField } from "@/widgets/SubjectField";

/**
 * Membership, both ways round, and always on the screen.
 *
 * The group is an INPUT and not the row somebody happened to click. It was the
 * row once, which meant "add a colleague to my team" started with finding that
 * team in a tree and pressing a button on it — and could not be done from a
 * link or from memory at all.
 *
 * One form rather than two because it is one decision: a join and a leave are
 * answered by the same people, and access that can be granted faster than it
 * can be removed is the wrong way round.
 */
export function MembershipForm({
  group,
  user,
  leaving,
  onChange,
  onCreated,
}: {
  group: string;
  user: string;
  leaving: boolean;
  onChange: (group: string, user: string, leaving: boolean) => void;
  onCreated: (id: string) => void;
}) {
  const [reason, setReason] = useState("");
  const create = useCreateRequest();
  const paths = useGroupPaths();
  const selector = group ? pathToSelector(group, paths) : "";
  const ready = Boolean(user.trim()) && Boolean(group.trim());

  return (
    <Card>
      <div className="flex flex-wrap items-start gap-3">
        <Field label="Action" className="w-40">
          <Select
            value={leaving ? "leave" : "join"}
            onChange={(next) => onChange(group, user, next === "leave")}
            options={[
              { value: "join", label: "Add to" },
              { value: "leave", label: "Remove from" },
            ]}
          />
        </Field>
        <Field
          label="User"
          className="min-w-80 flex-1"
          hint="yourself, or somebody you are asking for"
        >
          <SubjectField
            value={user}
            onChange={(next) => onChange(group, next, leaving)}
            groups={false}
            placeholder="nickname"
          />
        </Field>
        <Field
          label="Group"
          className="min-w-96 flex-1"
          hint="a group, or a role in one — pick it here or press a row below"
        >
          <SubjectField
            value={group}
            onChange={(next) => onChange(next, user, leaving)}
            users={false}
            placeholder="/acme/web"
          />
        </Field>
      </div>

      {selector && (
        <p className="mt-2 text-meta text-muted-foreground">
          {`Decided by any one of org:${selector}:admin (or an admin of a group above it) and org:system:admin.`}
        </p>
      )}

      <div className="mt-3">
        <Field label="Why" hint="the approver reads this">
          <TextInput
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder={leaving ? "left the team last week" : "joining the team this sprint"}
          />
        </Field>
      </div>

      {create.error && (
        <p className="mt-2 text-sm text-destructive">{(create.error as ApiError).message}</p>
      )}

      <div className="mt-3">
        <Button
          disabled={!ready || create.isPending}
          onClick={() =>
            create.mutate(
              {
                kind: leaving ? "group.leave" : "group.join",
                group: group.trim(),
                user: user.trim(),
                reason: reason.trim() || undefined,
              },
              { onSuccess: (request) => onCreated(request.id) },
            )
          }
        >
          {create.isPending ? "Requesting…" : "Request"}
        </Button>
      </div>
    </Card>
  );
}

/**
 * Deleting a node. warrant refuses one that still contains anything — subgroups
 * or members — so the only deletions that reach an approver are the ones that
 * change nobody's access, and the diff says so.
 */
export function DeleteForm({
  path,
  onCancel,
  onCreated,
}: {
  path: string;
  onCancel: () => void;
  onCreated: (id: string) => void;
}) {
  const [reason, setReason] = useState("");
  const create = useCreateRequest();

  return (
    <Card>
      <p className="text-sm text-foreground">
        Delete <span className="font-mono">{displayPath(path)}</span>
      </p>
      <p className="mt-1 text-meta text-muted-foreground">
        Decided by org:system:admin. Any access this node granted goes with it — which is why
        warrant refuses to delete one that still has members or subgroups.
      </p>

      <div className="mt-3">
        <Field label="Why" hint="the approver reads this">
          <TextInput
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="the team was folded into ops last month"
          />
        </Field>
      </div>

      {create.error && (
        <p className="mt-2 text-sm text-destructive">{(create.error as ApiError).message}</p>
      )}

      <div className="mt-3 flex gap-2">
        <Button
          tone="danger"
          disabled={create.isPending}
          onClick={() =>
            create.mutate(
              { kind: "group.delete", path, reason: reason.trim() || undefined },
              { onSuccess: (request) => onCreated(request.id) },
            )
          }
        >
          {create.isPending ? "Requesting…" : "Request"}
        </Button>
        <Button tone="quiet" onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </Card>
  );
}

/**
 * Creating a group is `org:system:admin`'s alone; everyone else sees nothing.
 * It reshapes the tree every other rule is written against, including which
 * selectors exist at all.
 *
 * The PATH is the whole request. There used to be a `name` field beside it,
 * which the server has never had a field for and silently dropped: the leaf of
 * the path IS the name, and a second place to type it could only disagree.
 */
export function CreateForm({ onCreated }: { onCreated: (id: string) => void }) {
  const [path, setPath] = useState("");
  const [reason, setReason] = useState("");
  const create = useCreateRequest();
  const leaf = path.split("/").filter(Boolean).pop() ?? "";

  return (
    <Card>
      <div className="flex flex-wrap items-start gap-3">
        <Field
          label="Path"
          className="w-80"
          hint={leaf ? `the node will be called ${leaf}` : "the full path, parents first"}
        >
          <TextInput
            value={path}
            onChange={(e) => setPath(e.target.value)}
            placeholder="/acme/ops/platform"
          />
        </Field>
        <Field label="Why" className="min-w-64 flex-1" hint="the approver reads this">
          <TextInput
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="splitting the platform team out of ops"
          />
        </Field>
      </div>

      {create.error && (
        <p className="mt-2 text-sm text-destructive">{(create.error as ApiError).message}</p>
      )}

      <div className="mt-3">
        <Button
          disabled={!path.trim() || create.isPending}
          onClick={() =>
            create.mutate(
              { kind: "group.create", path: path.trim(), reason: reason.trim() || undefined },
              { onSuccess: (request) => onCreated(request.id) },
            )
          }
        >
          {create.isPending ? "Requesting…" : "Request"}
        </Button>
      </div>
    </Card>
  );
}
