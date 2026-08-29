import { useState } from "react";

import { useCreateRequest, useGroupPaths, useVocabulary } from "@/features/queries";
import { ApiError } from "@/shared/api/client";
import type { RequestKind } from "@/shared/api/types";
import { Button, Field, Select, TextInput } from "@/shared/ui/Form";
import { Card, Note, Page, Section } from "@/shared/ui/Page";
import {
  accessString,
  approversFor,
  describeSelector,
  parseAccess,
  patternFromParams,
  patternParams,
  type AccessPattern,
  type PatternParams,
} from "@/shared/lib/access";
import { AccessPicker } from "@/widgets/AccessPicker";
import { SubjectField } from "@/widgets/SubjectField";

type GrantKind = Extract<RequestKind, "role.grant" | "role.revoke">;

const KINDS: { value: GrantKind; label: string }[] = [
  { value: "role.grant", label: "Grant" },
  { value: "role.revoke", label: "Revoke" },
];

/**
 * Asking for an access: what to do, which access, and to whom.
 *
 * The access is built with the SAME chain the Accesses page filters with, which
 * is the whole reason that page has a Request button beside the chain — you find
 * what you need, press it, and the chain arrives here already made. Two
 * different inputs would have meant retyping it.
 *
 * Group membership and new groups are requested from the Groups screen, where
 * the tree they are about is on the same page.
 */
export function NewRequest({
  pattern: params,
  subject,
  onChange,
  onCreated,
}: {
  /**
   * The access and the subject, from the address bar — a half-made request is
   * exactly what somebody sends with "ask for this". Only the reason stays
   * local: it is prose about why, and a link to somebody's unfinished sentence
   * is not a link to anything.
   */
  pattern: PatternParams;
  subject: string;
  onChange: (pattern: PatternParams, subject: string) => void;
  onCreated: (id: string) => void;
}) {
  const [kind, setKind] = useState<GrantKind>("role.grant");
  const [reason, setReason] = useState("");
  const vocabulary = useVocabulary();
  const pattern = patternFromParams(params, vocabulary);
  const setPattern = (next: AccessPattern) => onChange(patternParams(next), subject);
  const create = useCreateRequest();
  const paths = useGroupPaths();

  const access = accessString(pattern);
  const who = subject.trim();
  const ready = Boolean(access) && who.length > 0;

  const submit = () => {
    if (!access || !who) return;
    create.mutate(
      { kind, role: access, subject: who, reason: reason.trim() || undefined },
      { onSuccess: (request) => onCreated(request.id) },
    );
  };

  return (
    <Page
      title="New request"
      subtitle="An access, and who it is about. Nothing changes until somebody approves it."
    >
      <Card className="mb-4">
        <div className="flex flex-wrap items-start gap-3">
          <Field label="Action" className="w-32">
            <Select
              value={kind}
              onChange={(value) => setKind((value || "role.grant") as GrantKind)}
              options={KINDS}
            />
          </Field>
          <Field
            label={kind === "role.grant" ? "To whom" : "From whom"}
            className="min-w-96 flex-1"
            hint="a user, a group, or a role in a group"
          >
            <SubjectField
              value={subject}
              onChange={(next) => onChange(params, next)}
              placeholder="alice or web"
            />
          </Field>
        </div>

        <div className="mt-3">
          <Field label="Access" hint="each step offers only what the one before it allows">
            <AccessPicker value={pattern} onChange={setPattern} />
          </Field>
        </div>

        <div className="mt-3">
          <Field label="Why" hint="the approver reads this">
            <TextInput
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="deploying web-api this week"
            />
          </Field>
        </div>
      </Card>

      <Section title="Preview">
        <Card>
          {access ? (
            <>
              <p className="text-sm text-foreground">
                {kind === "role.grant" ? "Grant" : "Revoke"}{" "}
                <span className="font-mono">{access}</span>{" "}
                {kind === "role.grant" ? "to" : "from"}{" "}
                <span className="font-mono">{who || "…"}</span>
              </p>
              <p className="mt-1 text-meta text-muted-foreground">
                Covers {describeSelector(parseAccess(access).selector, paths)}.
              </p>
              {/* Approvers are additive — any one of these decides it — which
                  is worth saying before somebody goes looking for the first
                  name on the list and finds them on holiday. */}
              <p className="mt-1 text-meta text-muted-foreground">
                Decided by any one of{" "}
                <span className="font-mono">{approversFor(access).join(", ")}</span>. On approval
                warrant edits the realm files, commits as bot-warrant and then confirms with
                Keycloak that it landed.
              </p>
            </>
          ) : (
            <Note>Finish the chain — a request is one exact access, never a pattern.</Note>
          )}
        </Card>
      </Section>

      {create.error && (
        <p className="mb-2 text-sm text-destructive">{(create.error as ApiError).message}</p>
      )}

      <Button onClick={submit} disabled={!ready || create.isPending}>
        {create.isPending ? "Requesting…" : "Request"}
      </Button>
    </Page>
  );
}
