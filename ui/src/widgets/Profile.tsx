import { Chip, StatusBadge } from "@/components";

import { useGroupPaths, useRequests, useUser } from "@/features/queries";
import type { AccessRequest, HeldRole } from "@/shared/api/types";
import { Card, Note, Page, Section, Table, Td, Th } from "@/shared/ui/Page";
import { AccessTokens, GroupTokens } from "@/widgets/Identifier";
import { formatTime } from "@/shared/lib/format";
import { requestSummary } from "@/shared/lib/request";

/**
 * One person's access: the groups they are in, every access they hold and WHERE
 * each one comes from, and what they have asked for that is still open.
 *
 * The same component serves "me" and `/u/<somebody>`, deliberately: the question
 * is identical, and a separate my-access screen is how the two drift until one
 * of them stops answering "why do I have this".
 */
export function Profile({
  username,
  self,
  onRequest,
}: {
  username: string;
  self: boolean;
  onRequest: (id: string) => void;
}) {
  const paths = useGroupPaths();
  const user = useUser(username);
  const requests = useRequests({ status: "pending", mine: self || undefined });

  const profile = user.data;
  const open = (requests.data ?? []).filter((r) => self || r.author === username);

  return (
    <Page
      title={self ? "Me" : profile?.name || username}
      subtitle={
        profile
          ? `${profile.username}${profile.email ? ` · ${profile.email}` : ""}`
          : "Loading…"
      }
    >
      {user.error && <p className="text-sm text-destructive">{(user.error as Error).message}</p>}

      <Section title="Groups">
        {profile && profile.groups.length === 0 && (
          <Note>
            In no group — every access below, if there is one, is on the account itself.
          </Note>
        )}
        <div className="flex flex-col gap-1">
          {(profile?.groups ?? []).map((path) => (
            <GroupTokens key={path} path={path} />
          ))}
        </div>
      </Section>

      <Section title="Accesses">
        {profile && profile.roles.length === 0 && <Note>No access in any system yet.</Note>}
        {profile && profile.roles.length > 0 && (
          <Table columns="minmax(0,1fr) minmax(0,1fr)">
            <Th>access</Th>
            {/* SOURCE, not "via": what the column holds is where the access
                comes from, and a two-word header does not need a preposition
                repeated on every row under it. */}
            <Th>source</Th>
            {(profile?.roles ?? []).map((held) => (
              <RoleRow key={`${held.role}:${held.via}`} held={held} paths={paths} />
            ))}
          </Table>
        )}
      </Section>

      <Section title={self ? "My open requests" : "Open requests"}>
        {open.length === 0 && <Note>Nothing waiting on a decision.</Note>}
        <div className="space-y-2">
          {open.map((request) => (
            <RequestLine key={request.id} request={request} onOpen={() => onRequest(request.id)} />
          ))}
        </div>
      </Section>
    </Page>
  );
}

/**
 * One access and where it comes from, as two cells of one table.
 *
 * The SOURCE column is the whole reason this screen exists: an access that
 * arrived through a group is taken away by leaving the group, and one on the
 * account by a request against the account — never the same answer to "remove
 * this". Side by side, the two read as the sentence they are.
 */
function RoleRow({ held, paths }: { held: HeldRole; paths: string[] }) {
  return (
    <>
      <Td className="min-w-0">
        <AccessTokens access={held.role} paths={paths} nowrap code={false} />
      </Td>
      <Td className="min-w-0">
        {held.via === "direct" ? (
          <Chip tone="warning" title="Assigned to the account itself, not through a group">
            the account itself
          </Chip>
        ) : (
          <GroupTokens path={held.via} nowrap code={false} />
        )}
      </Td>
    </>
  );
}

function RequestLine({ request, onOpen }: { request: AccessRequest; onOpen: () => void }) {
  return (
    <Card>
      <button onClick={onOpen} className="flex w-full cursor-pointer flex-col text-left">
        <span className="flex flex-wrap items-baseline gap-2">
          <span className="text-sm text-foreground">{requestSummary(request)}</span>
          <span className="flex-1" />
          <StatusBadge status="in_progress" paused />
        </span>
        <span className="mt-0.5 text-meta text-muted-foreground">
          author {request.author} · {formatTime(request.createdAt)}
          {request.approver ? ` · waiting on ${request.approver}` : ""}
        </span>
      </button>
    </Card>
  );
}
