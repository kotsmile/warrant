// The wire types, mirroring devtools/warrant's HTTP contract (the brief's
// section 4). Nothing here is invented by the SPA: a field that is not in the
// Go struct is a field the server will not send.

export interface Meta {
  version: string;
  /** The realm's root group — every group path hangs off it. */
  rootGroup: string;
  /** The organisation's mail domain: `<nickname>@<mailDomain>`. */
  mailDomain: string;
  user: string;
  name: string;
  email?: string;
  /** Avatar URL — the realm's `picture` attribute; absent when none is set. */
  picture?: string;
  roles: string[];
  groups: string[];
  /** Holds org:system:admin — may approve anything, including group.create. */
  canApproveSystem: boolean;
  /** The groups this caller holds org:group.<g>:admin for. */
  canApproveGroups: string[];
  /**
   * The systems this caller holds <system>:system:admin for. The third tier of
   * the additive approval rule: holding wiki:system:admin decides every
   * wiki role, whatever group it is scoped to.
   */
  canApproveSystems: string[];
}

export interface DirectoryUser {
  username: string;
  name?: string;
  email?: string;
}

export interface DirectoryGroup {
  path: string;
  name: string;
}

export interface DirectorySuggestions {
  users: DirectoryUser[];
  groups: DirectoryGroup[];
}

/**
 * Where a role reached a person: the path of the group that carries it, or
 * "direct" for one assigned to the account itself. It is the whole point of the
 * user page — "you have it because you are in /acme/web/developer" is the
 * answer, "you have it" is not.
 */
export type Via = string;

export interface HeldRole {
  role: string;
  via: Via;
}

export interface UserProfile {
  username: string;
  name?: string;
  email?: string;
  groups: string[];
  roles: HeldRole[];
}

/** One account in a group: the handle, and the name a person reads. */
export interface GroupMember {
  username: string;
  name?: string;
}

export interface GroupNode {
  path: string;
  name: string;
  /** The accesses this node grants — inherited by everything inside it. */
  roles: string[];
  /**
   * The accounts whose OWN membership names this node. Membership does not
   * expand upwards — somebody in /a/b is not a member of /a — so this is the
   * exact set, and a count drawn from it means the same thing on a parent as on
   * a leaf.
   */
  members: GroupMember[];
  children?: GroupNode[];
}

/**
 * An ArgoCD AppProject a `project.<name>` role may name — read out of the
 * checkout's manifest, so this is the DECLARED set. warrant cannot create one,
 * and `owner` is the group whose admin decides grants against it.
 */
export interface ArgoProject {
  name: string;
  description?: string;
  namespace?: string;
  owner?: string;
}

/**
 * One system of GET /api/vocabulary — the role grammar as data. The server
 * enumerates it through its own Role.Validate, and the list of systems is the
 * realm's declaration (keycloak-realm/systems.yaml) plus the two built-in
 * ones, so the picker offers what the realm declares instead of shipping a
 * compiled copy of the list.
 */
export interface SystemVocabulary {
  system: string;
  /** What a generated role description opens with — "Soap", "ArgoCD". */
  title: string;
  scopes: VocabularyScope[];
}

export interface VocabularyScope {
  scope: "system" | "group" | "project" | "app" | "user";
  accesses: string[];
}

export interface RoleHolders {
  groups: string[];
  users: string[];
}

export interface AccessEntry {
  role: string;
  description?: string;
  holders: RoleHolders;
  /**
   * Where the access reaches the subject the list was filtered by — a group
   * path, or "direct". Present only when that filter was applied, and it is
   * what the filter is asked for: the holders column names a GROUP, so without
   * this the row never mentions the person who was searched for.
   */
  via?: Via;
}

export type RequestKind =
  | "role.grant"
  | "role.revoke"
  | "group.join"
  | "group.leave"
  | "group.create"
  | "group.delete"
  // The account lifecycle. `user.create` makes the account, its address and its
  // membership of the root group in one act; `user.delete` DISABLES one rather
  // than removing it, so what it held stays readable afterwards.
  | "user.create"
  | "user.delete";
/**
 * `failed` is approved-but-not-applied — the decision was taken and the commit
 * or the provisioning did not go through. It is a real state the server serves
 * and not a fourth colour: leaving it out of this union is how it used to be
 * drawn as "pending", which is the one reading that is actively wrong.
 */
export type RequestStatus = "pending" | "approved" | "rejected" | "failed";

export interface RequestEvent {
  at: string;
  actor: string;
  action: string;
  note?: string;
}

/**
 * One request, in the shape every kind shares. The payload fields are optional
 * because which of them is filled is the kind's business: role.grant/revoke
 * carry `role` + `subject`, group.join/leave carry `group` + `user`,
 * group.create carries `path`, user.create carries `user` + `firstName` +
 * `lastName`, and user.delete carries `user` alone.
 */
export interface AccessRequest {
  id: string;
  kind: RequestKind;
  status: RequestStatus;
  /** Who asked. The approver is who decides — see `approvers`. */
  author: string;
  createdAt: string;
  /** Why the REQUESTER asked. `decisionNote` is the approver's half. */
  reason?: string;
  role?: string;
  subject?: string;
  group?: string;
  user?: string;
  path?: string;
  /**
   * The person a new account is for — `user.create`'s alone. They are separate
   * fields and not one `name` because Keycloak stores them separately, and a
   * single string would have to be split back somewhere.
   */
  firstName?: string;
  lastName?: string;
  /** Why an approved request did not land, in the provisioner's words. */
  error?: string;
  /** The role that decides this one, as the approval map computed it. */
  approver?: string;
  /** Every role that may decide it — "or ask one of these" on the detail screen. */
  approvers?: string[];
  /**
   * Why the approver is the one it is, when the routing NARROWED — an ArgoCD
   * project whose owning-group annotation is missing or names a group that no
   * longer resolves falls back to system admins only. Nothing is broken, so it
   * reads as a warning: somebody should correct a manifest. Absent on almost
   * every request.
   */
  approverNote?: string;
  /** Whether THIS caller may decide it — the server's own verdict. */
  canApprove: boolean;
  /**
   * And why not, in the server's words. The SPA shows this rather than
   * restating the rule: the reason a decision is refused depends on the
   * approval map, and a second copy of it in a browser is a second copy to get
   * out of step.
   */
  cannotApproveReason?: string;
  decidedAt?: string;
  decidedBy?: string;
  decisionNote?: string;
  /** What approval produced: the bot-warrant commit, and a link to its diff. */
  commit?: string;
  commitUrl?: string;
  events?: RequestEvent[];
}

export interface NewRequest {
  kind: RequestKind;
  role?: string;
  subject?: string;
  group?: string;
  user?: string;
  path?: string;
  /** user.create's: the person the new account is for. */
  firstName?: string;
  lastName?: string;
  /** Why — the sentence the approver reads. `reason` on the way back. */
  reason?: string;
}

export interface AuditEntry {
  id: string;
  at: string;
  actor: string;
  action: string;
  request?: string;
  role?: string;
  subject?: string;
  note?: string;
}
