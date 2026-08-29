import { PlusIcon } from "@/components";

import { useAccesses, useGroupPaths, useVocabulary } from "@/features/queries";
import type { AccessEntry } from "@/shared/api/types";
import { Button, Field, TextInput } from "@/shared/ui/Form";
import { Card, Note, Page, Table, Td, Th } from "@/shared/ui/Page";
import {
  accessString,
  patternFromParams,
  patternOf,
  patternParams,
  selectorOf,
  type AccessPattern,
  type PatternParams,
} from "@/shared/lib/access";
import type { SearchFilters } from "@/shared/lib/route";
import { AccessPicker } from "@/widgets/AccessPicker";
import { AccessTokens, GroupTokens } from "@/widgets/Identifier";
import { SubjectField } from "@/widgets/SubjectField";

/**
 * The access catalogue, reached through the same chain the request page uses:
 * pick a system, then narrow by what it reaches and by level as far as you care
 * to, and see which accesses exist and who holds them.
 *
 * One picker on both screens is the point. This is the screen behind "how do I
 * get X" — you find the access, see that the people who can already do it hold
 * it through a group, and ask for the same thing; if the two screens took
 * different inputs, "the same thing" would have to be retyped.
 */
export function Search({
  filters,
  onFilters,
  onRequest,
  onUser,
}: {
  /** The whole screen, from the address bar: this page is one people send. */
  filters: SearchFilters;
  onFilters: (filters: SearchFilters) => void;
  onRequest: (pattern: PatternParams, subject?: string) => void;
  onUser: (username: string) => void;
}) {
  const vocabulary = useVocabulary();
  const pattern = patternFromParams(filters, vocabulary);
  const setPattern = (next: AccessPattern) => onFilters({ ...filters, ...patternParams(next) });
  const text = filters.q ?? "";
  const heldBy = filters.heldBy ?? "";

  const direct = filters.direct ?? false;
  const subject = heldBy.trim();
  const filter = {
    system: pattern.system,
    selector: selectorOf(pattern),
    access: pattern.level,
    q: text.trim() || undefined,
    heldBy: subject || undefined,
    direct: direct || undefined,
  };
  const accesses = useAccesses(filter);

  const paths = useGroupPaths();
  // With a subject in the filter the server has already answered per access,
  // and it says WHERE each one reaches them from — so the row is that answer,
  // not the access's full list of holders. Without one, a row is still a pair:
  // an access held by three groups is three rows.
  const rows = subject
    ? (accesses.data ?? []).map((entry) => ({ entry, subject: heldFrom(entry, subject) }))
    : pairs(accesses.data ?? []);
  // The chain as it stands, when it names exactly one access — what the button
  // beside the field would ask for.
  const exact = accessString(pattern);

  return (
    <Page
      title="Accesses"
      subtitle="What exists, and who holds it. Everything after the system is optional, and the chain reads as a floor: a level lists that level and above, a scope also lists the wider accesses that reach it."
    >
      <Card className="mb-4">
        <div className="flex flex-wrap items-start gap-2">
          <div className="min-w-96 flex-1">
            <AccessPicker value={pattern} onChange={setPattern} optional />
          </div>
          {/* The whole point of finding an access is asking for it. The button
              carries the chain over rather than making somebody rebuild it on
              the other screen, and it is disabled until the chain names ONE
              access — a request is never a pattern. */}
          <Button
            onClick={() => onRequest(patternParams(pattern))}
            disabled={!exact}
            title={exact ? `Request ${exact}` : "Finish the chain — a request is one exact access"}
          >
            Request
          </Button>
        </div>

        <div className="mt-3 flex flex-wrap items-start gap-3">
          <Field label="Text" className="w-56" hint="matches the access and its description">
            <TextInput
              value={text}
              onChange={(e) => onFilters({ ...filters, q: e.target.value || undefined })}
              placeholder="deploy…"
            />
          </Field>
          <Field
            label="Held by"
            className="min-w-96 flex-1"
            hint="a user, a group, or a role in a group — filters the results"
          >
            <SubjectField
              value={heldBy}
              onChange={(value) => onFilters({ ...filters, heldBy: value || undefined })}
              placeholder="nickname or group"
            />
            <label className="flex w-fit cursor-pointer items-center gap-1.5 text-meta text-muted-foreground">
              <input
                type="checkbox"
                checked={direct}
                onChange={(e) => onFilters({ ...filters, direct: e.target.checked || undefined })}
                className="accent-primary"
              />
              held directly — leave out what a group above it grants
            </label>
          </Field>
        </div>
      </Card>

      {accesses.isLoading && <Note>Loading…</Note>}
      {accesses.error && (
        <p className="text-sm text-destructive">{(accesses.error as Error).message}</p>
      )}

      {/* The subject is now part of the QUERY, so an empty result cannot be
          told apart from "the pattern matches nothing" without asking twice.
          Naming the subject — and `direct`, which is what most often explains
          an empty screen — is the useful half of that distinction anyway. */}
      {!accesses.isLoading && rows.length === 0 && (
        <Note>
          {subject
            ? `No access matching that reaches ${subject}${direct ? " directly" : ""}.`
            : "No access matches that yet. Requesting one creates it."}
        </Note>
      )}

      {rows.length > 0 && (
        // The same shape as a profile's table, and the same reading: an access
        // on the left, who holds it on the right. A profile answers it for one
        // person and this answers it for one access — the columns are the two
        // ends of the same fact.
        <Table columns="minmax(0,1fr) minmax(0,1fr) auto">
          <Th>access</Th>
          <Th>subject</Th>
          <Th />
          {rows.map(({ entry, subject }) => (
            <AccessRow
              key={`${entry.role}|${subject ?? ""}`}
              entry={entry}
              subject={subject}
              onRequest={() =>
                onRequest(patternParams(patternOf(entry.role, pattern, vocabulary)), subject)
              }
              onUser={onUser}
              paths={paths}
            />
          ))}
        </Table>
      )}
    </Page>
  );
}

/**
 * One row per (access, subject) PAIR — an access held by three groups is three
 * rows, and one nobody holds is a row with an empty subject.
 *
 * The alternative was one row per access with the holders packed into a cell,
 * and it broke the moment a row had to stay a single line: the second and third
 * holder were simply clipped. A pair per row is also what the column headings
 * promise, and it makes the `+` able to carry the subject as well as the
 * access.
 */
function pairs(entries: AccessEntry[]): { entry: AccessEntry; subject?: string }[] {
  return entries.flatMap((entry) => {
    const subjects = [...entry.holders.groups, ...entry.holders.users];
    if (subjects.length === 0) return [{ entry }];
    return subjects.map((subject) => ({ entry, subject }));
  });
}

/**
 * What to put in the subject column for a row the `heldBy` filter produced: the
 * group the access arrives through, or — when it was granted to the account
 * itself — the subject that was asked for. "direct" is the server's word for
 * the absence of a group, and printing it here would name nobody.
 */
function heldFrom(entry: AccessEntry, subject: string): string {
  return !entry.via || entry.via === "direct" ? subject : entry.via;
}

function AccessRow({
  entry,
  subject,
  onRequest,
  onUser,
  paths,
}: {
  entry: AccessEntry;
  /** The one holder this row is about, or none when nobody holds it. */
  subject?: string;
  onRequest: () => void;
  onUser: (username: string) => void;
  paths: string[];
}) {
  return (
    <>
      <Td className="min-w-0">
        <AccessTokens access={entry.role} paths={paths} nowrap code={false} />
      </Td>
      <Td className="flex min-w-0 items-baseline overflow-hidden whitespace-nowrap">
        {subject === undefined && <span className="text-meta text-muted-foreground">nobody</span>}
        {subject?.startsWith("/") && <GroupTokens path={subject} nowrap code={false} />}
        {subject !== undefined && !subject.startsWith("/") && (
          <button
            onClick={() => onUser(subject)}
            title={`What ${subject} holds, and where each of it comes from`}
            className="shrink-0 cursor-pointer rounded-full bg-elevated px-1.5 text-caption text-foreground transition-colors hover:text-accent-light"
          >
            {subject}
          </button>
        )}
      </Td>
      <Td>
        {/* The + carries the SUBJECT too: this row is a pair, so asking from it
            should arrive with both halves already filled in. */}
        <Button
          tone="quiet"
          icon
          label={subject ? `Request ${entry.role} for ${subject}` : `Request ${entry.role}`}
          onClick={onRequest}
        >
          <PlusIcon size={12} />
        </Button>
      </Td>
    </>
  );
}
