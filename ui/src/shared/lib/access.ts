import type { GroupNode, SystemVocabulary } from "@/shared/api/types";

/**
 * The vocabulary, in one module.
 *
 * warrant and Keycloak name the same things differently, and this file is the
 * translation. Keycloak has realm ROLES and a tree of groups; warrant calls a
 * realm role an **access**, calls a `` node a **group** and an `role-` node a
 * **role in a group** — because "role" in a sentence about people means the hat
 * somebody wears in a team, and using it for the grant as well made every
 * screen ambiguous. The wire keeps Keycloak's words (`/api/roles`, the `role`
 * field); everything a person reads uses warrant's.
 *
 * An access is still spelled the way the realm spells it:
 *
 *   <system>:<selector>:<access>
 *   selector := system | user | group[.<name>[.<name>…]] | project.<name> | app.<name>
 *
 * A group selector NAMES A GROUP, and group names are unique by convention, so
 * the name alone is the spelling: `group.devtools` is the devtools group even
 * though it lives at `/acme/ops/devtools`. Formally the dotted
 * segments match a SUFFIX of the path, so a name that stops being unique is
 * disambiguated by prepending its parent. Bare `group` is the tree root:
 * everybody. An access over a group covers the groups inside it.
 *
 * Which suffix is short enough is therefore a question about the TREE, not
 * about the string, and every function here that crosses between a path and a
 * selector takes the tree's paths for that reason. Given none — the tree has
 * not loaded yet — they resolve nothing and their callers render the selector
 * verbatim rather than draw a path that may be wrong.
 */
/**
 * The path a bare `group` selector names — the realm's root group, which every
 * account is under and which a new one is created in. It is a fact about THIS
 * DEPLOYMENT rather than about the grammar, so it is not compiled in: the
 * server answers it in /api/meta (`access.RootGroup` there) and App writes it
 * here once, before anything renders a selector. The default is only what the
 * module holds until that first answer arrives.
 */
let root = "/acme";

/** The realm's root group. */
export const rootGroup = (): string => root;

/** Called once with /api/meta's answer — see App. */
export function setRootGroup(path: string): void {
  if (path) root = path;
}

/**
 * A system is a NAME, and which names exist is the server's answer —
 * GET /api/vocabulary (useVocabulary), which serves the realm's own
 * declaration plus the two built-in systems. There used to be a SYSTEMS
 * const here, and it is gone with the compiled list it mirrored: adding a
 * system used to cost a release of this SPA.
 */
export type System = string;

/**
 * How much an access opens. Called a LEVEL and not an "access", which is the
 * whole grant: `wiki:group.web:write` is an access, and `write` is its
 * level. The five are DISJOINT — `write` does not contain `read`, `admin`
 * contains nothing at all — so a person who both reads and writes holds two
 * accesses, and a rule meaning "manage or better" names every level it accepts.
 */
export const LEVELS = ["guest", "read", "write", "manage", "admin"] as const;
export type Level = (typeof LEVELS)[number];

/**
 * The two accesses that are an ACT rather than a level: onboarding and
 * offboarding an account. They are org's alone and take the `system` selector
 * only, and they sit outside the ladder — "at least user.create" is not a
 * question anybody asks.
 */
export const ACTIONS = ["user.create", "user.delete"] as const;
export type Action = (typeof ACTIONS)[number];

/**
 * The last segment, whichever kind it is. One type because it is one slot: the
 * chain fills `<system>:<selector>:_` once, and what may go in it is a question
 * about the system and the scope — see `accessesFor`.
 */
export type Access = Level | Action;

/** What an access reaches — the kind of the middle segment. */
export type Scope = "system" | "user" | "group" | "project" | "app";

// The label is the SELECTOR ITSELF, not a sentence about it. It is what the
// chip shows and what the built string contains, so `system` reads as `system`
// — a picker that offered "the whole system" and produced `wiki:system:admin`
// made somebody translate between the two on every screen.
const SCOPES: { id: Scope; label: string; hint: string }[] = [
  { id: "system", label: "system", hint: "everything that system has" },
  { id: "group", label: "group", hint: "a group and everything under it" },
  { id: "project", label: "project", hint: "one AppProject's apps" },
  { id: "app", label: "app", hint: "one ArgoCD application" },
  { id: "user", label: "user", hint: "the subject's own things" },
];

/**
 * Which scopes a system's objects can even be named by — the server's answer
 * (its Role.Validate, enumerated into /api/vocabulary), joined with the hints
 * only this side has words for. This used to be a hand-written mirror of the
 * server's rules; now an empty vocabulary — still loading — offers nothing,
 * never a guess.
 */
export function scopesFor(
  system: System | undefined,
  vocabulary: SystemVocabulary[],
): typeof SCOPES {
  const entry = vocabulary.find((v) => v.system === system);
  if (!entry) return [];
  return SCOPES.filter((s) => entry.scopes.some((declared) => declared.scope === s.id));
}

/**
 * Which accesses the last slot may offer — the same server answer, for one
 * (system, scope) cell. The strings are the server's: an access this build has
 * no hint for is still offered, because it is still grantable.
 */
export function accessesFor(
  system: System | undefined,
  scope: Scope | undefined,
  vocabulary: SystemVocabulary[],
): Access[] {
  const entry = vocabulary.find((v) => v.system === system);
  const declared = entry?.scopes.find((s) => s.scope === scope);
  return (declared?.accesses ?? []) as Access[];
}

/**
 * Every path in the tree, depth first — what the selector helpers resolve against.
 *
 * It refuses anything that is not a list rather than throwing. Nearly every
 * screen resolves a selector, so this walk runs everywhere: when /api/groups
 * once answered `{groups: […]}` instead of the array, the `for … of` threw and
 * the error boundary took out the whole console over one endpoint's shape.
 * Returning nothing degrades that to selectors printed verbatim.
 */
export function flattenPaths(nodes: GroupNode[]): string[] {
  const out: string[] = [];
  const walk = (list: GroupNode[]) => {
    if (!Array.isArray(list)) return;
    for (const node of list) {
      out.push(node.path);
      walk(node.children ?? []);
    }
  };
  walk(nodes);
  return out;
}

/** The prefix that marks a role node. A group is the ordinary node and carries
 *  its bare name (access.NodeRolePrefix, on the server). */
export const ROLE_PREFIX = "role-";

/** A path segment without its kind prefix — the name a selector spells it with. */
export function nodeName(segment: string): string {
  return segment.startsWith(ROLE_PREFIX) ? segment.slice(ROLE_PREFIX.length) : segment;
}

/** Whether a path segment names a role in a group rather than a group. */
export function isRoleNode(segment: string): boolean {
  return segment.startsWith(ROLE_PREFIX);
}

/** What a node IS, in warrant's words — for a label beside a path. */
export function nodeKind(path: string): "group" | "role in group" {
  return isRoleNode(leafOf(path)) ? "role in group" : "group";
}

export function leafOf(path: string): string {
  const parts = path.split("/").filter(Boolean);
  return parts[parts.length - 1] ?? "";
}

/** A path with the kind prefixes stripped — how it is read aloud. */
export function displayPath(path: string): string {
  return path
    .split("/")
    .map((segment) => nodeName(segment))
    .join("/");
}

function segments(path: string): string[] {
  return path.split("/").filter(Boolean);
}

// A selector spells NAMES, the tree spells kinds: `group.devtools` names
// /acme/ops/devtools, so every suffix comparison strips the
// prefixes first — the server's pathNames, mirrored.
function names(path: string): string[] {
  return segments(path).map(nodeName);
}

function endsWith(parts: string[], suffix: string[]): boolean {
  if (suffix.length > parts.length) return false;
  const offset = parts.length - suffix.length;
  return suffix.every((segment, i) => parts[offset + i] === segment);
}

/**
 * A group's path as the shortest selector that can only mean it: the leaf while
 * the leaf is unique in the tree, and one more parent segment for every
 * collision after that.
 *
 * With no tree to check against it falls back to the leaf, which is what the
 * convention promises; a path the tree does not contain falls back the same way.
 */
export function pathToSelector(path: string, paths: string[] = []): string {
  const parts = names(path);
  if (parts.length <= 1) return "group";
  // The root is spelled `group`, never as a suffix, so it never competes.
  const others = paths.map(names).filter((p) => p.length > 1);
  for (let take = 1; take < parts.length; take += 1) {
    const suffix = parts.slice(parts.length - take);
    if (others.filter((p) => endsWith(p, suffix)).length === 1) {
      return `group.${suffix.join(".")}`;
    }
  }
  return `group.${parts[parts.length - 1]}`;
}

/**
 * The group a selector names, by suffix lookup in the same tree. Undefined when
 * the tree is not loaded, when nothing matches, or when the suffix is ambiguous
 * — all three are "do not draw a path", never "guess one".
 */
export function selectorToPath(selector: string, paths: string[] = []): string | undefined {
  if (selector === "group") {
    const roots = paths.filter((p) => segments(p).length === 1);
    return roots.length === 1 ? roots[0] : undefined;
  }
  if (!selector.startsWith("group.")) return undefined;
  const suffix = selector.slice("group.".length).split(".");
  const matches = paths.filter((p) => endsWith(names(p), suffix));
  return matches.length === 1 ? matches[0] : undefined;
}

/** An access being built, one slot of the chain at a time. */
export interface AccessPattern {
  system?: System;
  scope?: Scope;
  /**
   * The thing the scope names: a group's selector tail (`devtools`,
   * `web.developer`), an AppProject's name, an application's name. Empty for
   * `system` and `user` — and for the ROOT group, which is why `objectPicked`
   * exists.
   */
  object: string;
  /**
   * Whether the object slot has been answered. Only a group can be answered
   * with nothing (bare `group` is the tree root, deliberately spellable), so
   * "not chosen yet" and "chose everything" would otherwise be one state.
   */
  objectPicked?: boolean;
  /**
   * The last segment. Typed as the whole vocabulary rather than as `Level`
   * because org's two account actions occupy the same slot — what may go in it
   * is `accessesFor(system, scope)`, never the type alone.
   */
  level?: Access;
}

export function emptyPattern(): AccessPattern {
  return { object: "" };
}

/** The `<selector>` segment, or undefined while it is still being decided. */
export function selectorOf(p: AccessPattern): string | undefined {
  const name = p.object.trim().replace(/^\.+|\.+$/g, "");
  switch (p.scope) {
    case "system":
      return "system";
    case "user":
      return "user";
    case "group":
      if (name) return `group.${name}`;
      return p.objectPicked ? "group" : undefined;
    case "project":
      return name ? `project.${name}` : undefined;
    case "app":
      return name ? `app.${name}` : undefined;
    default:
      return undefined;
  }
}

/** The exact access, or undefined while the pattern still names more than one. */
export function accessString(p: AccessPattern): string | undefined {
  const selector = selectorOf(p);
  if (!p.system || !selector || !p.level) return undefined;
  return `${p.system}:${selector}:${p.level}`;
}

/**
 * The pattern as it reads while incomplete — `wiki:group.web:*`. Scope and
 * level are optional on the Accesses page, so what the field shows has to be
 * legible half-built.
 */
export function patternString(p: AccessPattern): string {
  return `${p.system ?? "*"}:${selectorOf(p) ?? "*"}:${p.level ?? "*"}`;
}

export interface ParsedAccess {
  system: string;
  selector: string;
  level: string;
}

/**
 * Tolerant on purpose: an access the realm carries that this build cannot parse
 * must still be SHOWN rather than dropped — this screen is where somebody finds
 * out one is still there.
 */
export function parseAccess(access: string): ParsedAccess {
  const parts = access.split(":");
  if (parts.length >= 3) {
    return {
      system: parts[0],
      selector: parts.slice(1, parts.length - 1).join(":"),
      level: parts[parts.length - 1],
    };
  }
  if (parts.length === 2) return { system: parts[0], selector: "", level: parts[1] };
  return { system: access, selector: "", level: "" };
}

/**
 * What a selector means, in words — and for a group, its PATH, because
 * `group.devtools` only becomes recognisable as a place in the tree once it is
 * spelled `/acme/ops/devtools`. Unresolvable (tree still loading, or
 * a selector naming no group we know) keeps the selector's own words.
 */
export function describeSelector(selector: string, paths: string[] = []): string {
  if (selector === "system") return "the whole system";
  if (selector === "user") return "their own things";
  const path = selectorToPath(selector, paths);
  if (selector === "group") return path ? `every group (${path} and below)` : "every group";
  if (selector.startsWith("group.")) {
    const name = selector.slice("group.".length);
    // A role is a leaf: "and below" would promise groups it cannot contain.
    if (path && isRoleNode(leafOf(path))) return `the ${path} role`;
    return path ? `${path} and below` : `the ${name} group and below`;
  }
  if (selector.startsWith("project.")) {
    return `the apps of the ${selector.slice("project.".length)} project`;
  }
  if (selector.startsWith("app.")) return `the ${selector.slice("app.".length)} application`;
  return selector || "an older spelling";
}

/**
 * Which accesses decide a request for this one — the approval map, for the
 * preview.
 *
 * Approvers are ADDITIVE, so this is a list: the owner of that part of the
 * group tree, the admin of the system the access belongs to, and the
 * organization's own. It mirrors policy.yml, which is a duplication with a
 * bounded cost — it is shown BEFORE anything is submitted, and the request
 * itself carries the server's own answer the moment it exists.
 */
export function approversFor(access: string): string[] {
  const { system, selector } = parseAccess(access);
  const owner = system && system !== "org" ? `${system}:system:admin` : undefined;
  const out: string[] = [];
  if (selector === "group" || selector.startsWith("group.")) {
    out.push(`org:${selector}:admin (or an admin of a group above it)`);
  } else if (selector === "user") {
    out.push("org:group.<their group>:admin");
  } else if (selector.startsWith("project.")) {
    out.push("org:group.<the project's owner>:admin");
  }
  if (owner) out.push(owner);
  out.push("org:system:admin");
  return out;
}

/**
 * A pattern as it travels in a URL: the CANONICAL spellings, so a link says
 * `selector=group.web.developer` — a query string is plain text with no shape
 * to carry a picker's internal state, and the canonical selector is the one
 * thing that still means the same to whoever opens the link.
 */
export interface PatternParams {
  system?: string;
  selector?: string;
  level?: string;
}

export function patternParams(p: AccessPattern): PatternParams {
  return {
    system: p.system,
    // A scope chosen but not yet named (`project`, with the group or project
    // still to pick) is not a selector the picker can build, so the SCOPE
    // travels alone — dropping it would undo the click that chose it on the
    // next render.
    selector: selectorOf(p) ?? p.scope,
    level: p.level,
  };
}

/** …and back. Anything unknown falls back rather than throwing: a URL is typed by hand. */
export function patternFromParams(
  { system, selector = "", level }: PatternParams,
  vocabulary: SystemVocabulary[],
): AccessPattern {
  if (!vocabulary.some((v) => v.system === system)) return { object: "" };
  const known = system as System;
  // The grammar reads a bare `group` as the tree root, but the realm carries
  // no `<system>:group:<access>` role and the picker does not offer one — so
  // in a URL it means what `project` and `app` bare mean: scope chosen, the
  // object still to pick. `system` and `user` stay selectors, answered.
  if (selector === "project" || selector === "app" || selector === "group") {
    return fill(known, { scope: selector, object: "" }, level, vocabulary);
  }
  return fill(known, scopeOf(selector), level, vocabulary);
}

/** The pattern a found access came from, so a search result can prefill a request. */
export function patternOf(
  access: string,
  fallback: AccessPattern,
  vocabulary: SystemVocabulary[],
): AccessPattern {
  const { system, selector, level } = parseAccess(access);
  if (!vocabulary.some((v) => v.system === system)) return fallback;
  return fill(system, scopeOf(selector), level, vocabulary);
}

/**
 * A system and the words a link carried for the slots after it, kept only where
 * the chain would have offered them.
 *
 * The picker cannot build `org:user:write`, so neither may an address bar: a
 * scope this system does not have takes the object with it, and a level it does
 * not offer is dropped rather than shown as a made choice the server refuses.
 */
function fill(
  system: System,
  shape: Pick<AccessPattern, "scope" | "object" | "objectPicked">,
  level: string | undefined,
  vocabulary: SystemVocabulary[],
): AccessPattern {
  const scoped = scopesFor(system, vocabulary).some((s) => s.id === shape.scope)
    ? shape
    : { object: "" };
  const offered: Access[] = accessesFor(system, scoped.scope, vocabulary);
  return {
    system,
    ...scoped,
    level: offered.includes(level as Access) ? (level as Access) : undefined,
  };
}

/**
 * Whether a group selector's object names a ROLE BUNDLE rather than a group.
 *
 * It is decided by the number of segments and needs no tree, because group
 * names are unique across the whole tree: one segment can only ever mean a
 * group, and the longer form exists precisely to disambiguate the `role-` names
 * that repeat under every parent (`group.web.developer` vs
 * `group.ops.developer`). An access reaches a group; an `role-` node HOLDS
 * accesses, so this is a shape the realm has never carried — every
 * `group.` selector in it is one segment.
 */
function namesRoleBundle(object: string): boolean {
  return object.includes(".");
}

/** The scope and object a selector segment carries. One place, two callers. */
function scopeOf(selector: string): Pick<AccessPattern, "scope" | "object" | "objectPicked"> {
  if (selector === "system" || selector === "user") {
    return { scope: selector, object: "", objectPicked: true };
  }
  if (selector === "group") return { scope: "group", object: "", objectPicked: true };
  for (const prefix of ["group", "project", "app"] as const) {
    if (selector.startsWith(`${prefix}.`)) {
      const object = selector.slice(prefix.length + 1);
      // The picker cannot build this one any more, so it cannot show it either
      // — and a chain half-restored would be a link that silently means
      // something narrower than it says. An empty pattern is the honest
      // reading. The LIST is unaffected: rows come from the server and are
      // rendered from the role name itself.
      if (prefix === "group" && namesRoleBundle(object)) return { object: "" };
      return { scope: prefix, object, objectPicked: true };
    }
  }
  return { object: "" };
}
