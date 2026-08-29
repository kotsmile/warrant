import type { Status } from "@/components";

import type { AccessRequest, RequestKind } from "@/shared/api/types";

export const KIND_LABEL: Record<RequestKind, string> = {
  "role.grant": "grant a role",
  "role.revoke": "revoke a role",
  "group.join": "join a group",
  "group.leave": "leave a group",
  "group.create": "create a group",
  "group.delete": "delete a group",
  "user.create": "create an account",
  // DISABLE, not delete: the account stays, so the trail of what it did and
  // what it held still resolves to somebody.
  "user.delete": "disable an account",
};

/**
 * The address an account is minted at. DERIVED from the nickname and never
 * asked for or sent: warrant builds it the same way, and a second field to type
 * it in would be a second place for the two to disagree.
 */
let domain = "acme.test";

/** The organisation's mail domain, from /api/meta — see setAccountDomain. */
export const accountDomain = (): string => domain;

/** Called once with /api/meta's answer — see App. */
export function setAccountDomain(value: string): void {
  if (value) domain = value;
}

export const accountAddress = (nickname: string): string => `${nickname}@${accountDomain()}`;

/** The person a new account is for, when the request says. */
function fullName(request: AccessRequest): string {
  return [request.firstName, request.lastName].filter(Boolean).join(" ");
}

/**
 * What a request says in one line — the sentence, not the record. A list of
 * `role.grant · wiki:group.web:write · alice` needs reading twice before
 * it says who gets what; "grant wiki:group.web:write to alice" does not.
 */
export function requestSummary(request: AccessRequest): string {
  switch (request.kind) {
    case "role.grant":
      return `grant ${request.role ?? "?"} to ${request.subject ?? "?"}`;
    case "role.revoke":
      return `revoke ${request.role ?? "?"} from ${request.subject ?? "?"}`;
    case "group.join":
      return `add ${request.user ?? "?"} to ${request.group ?? "?"}`;
    case "group.leave":
      return `remove ${request.user ?? "?"} from ${request.group ?? "?"}`;
    case "group.create":
      return `create group ${request.path ?? "?"}`;
    case "group.delete":
      return `delete group ${request.path ?? "?"}`;
    // The NAME is in the sentence: a nickname is what the account is called and
    // says nothing about who it is for, which is the one thing an approver has
    // to recognise before deciding.
    case "user.create": {
      const name = fullName(request);
      return `create account ${request.user ?? "?"}${name ? ` (${name})` : ""}`;
    }
    case "user.delete":
      return `disable account ${request.user ?? "?"}`;
  }
}

/**
 * What an audit action reads as.
 *
 * `filed` is what `requested` was called until 2026-08-14, and rows written
 * before then still carry it. Mapping it here rather than migrating the column
 * keeps the trail append-only — the row says what the code said at the time,
 * and the screen says one word for one act.
 */
export function actionLabel(action: string): string {
  return action === "filed" ? "requested" : action;
}

/**
 * The status badge, in the pipeline vocabulary the other consoles use — a
 * pending request is the same state as a release waiting on a manual gate, so
 * it is drawn as one rather than as a fourth colour nobody has seen before.
 */
export function requestBadge(request: AccessRequest): {
  status: Status;
  paused?: boolean;
  label?: string;
} {
  switch (request.status) {
    case "approved":
      return { status: "finished", label: "approved" };
    case "rejected":
      return { status: "failed", label: "rejected" };
    // Decided yes, and the change did not land. Drawn as a failure rather than
    // as "pending", which is what it looked like while the SPA had no word for
    // it — the one reading that sends somebody off to wait for nothing.
    case "failed":
      return { status: "failed", label: "not applied" };
    default:
      return { status: "in_progress", paused: true };
  }
}
