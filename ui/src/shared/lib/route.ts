/**
 * What is on screen, addressed by the path. Every one of these is a link
 * somebody pastes into a chat — "here is why you cannot deploy" is a link to a
 * role, "please approve this" is a link to a request — so nothing that matters
 * lives in component state alone.
 */
import type { PatternParams } from "@/shared/lib/access";

/** The search screen's filters: a role pattern, plus the two text ones. */
export interface SearchFilters extends PatternParams {
  q?: string;
  heldBy?: string;
  /** Held by the subject itself — exclude what a group above it grants. */
  direct?: boolean;
}

/**
 * The forms the tree opens, named as the REQUEST each one files.
 *
 * One vocabulary for the link, the request body and the queue row: the value in
 * `?action=` is the `kind` that comes back out of the API, so nobody has to
 * translate between "leaving" on one screen and `group.leave` on the next. The
 * two account ones take no node — they are opened from the page's own header.
 */
export const FORM_ACTIONS = [
  "group.join",
  "group.leave",
  "group.create",
  "group.delete",
  "user.create",
  "user.delete",
] as const;
export type FormAction = (typeof FORM_ACTIONS)[number];

export type Route =
  | { view: "me" }
  | { view: "user"; username: string }
  | { view: "search"; filters: SearchFilters }
  // The tree, and — when `action` is set — the form open over it, PREFILLED
  // with the node and the person. Opening one is a navigation, so "add this
  // person here" is a link somebody sends; closing it replaces, so Back leaves
  // the screen instead of reopening what was just dismissed.
  | { view: "tree"; action?: FormAction; group?: string; user?: string }
  | { view: "requests" }
  | { view: "request"; id: string }
  | { view: "new"; pattern: PatternParams; subject?: string }
  | { view: "audit" };

/**
 * What a screen is FILLED IN with rides in the query string, in the CANONICAL
 * spellings — `?system=wiki&selector=group.web&level=admin`,
 * `?subject=/acme/web/role-developer`. A query string is plain text with
 * no chip or picker structure to carry a type, and the canonical form is the
 * one that still means the same thing to whoever opens the link.
 *
 * "Who holds wiki admin" and "let me into this group" are the links people
 * send each other, so the screens that answer them share their whole state:
 * half a screen in the address is worse than none of it. What stays out is
 * prose — a note, a group being invented — which names nothing anybody else
 * can open.
 */
export function parseRoute(pathname: string, search = ""): Route {
  const parts = pathname.split("/").filter(Boolean).map(decodeURIComponent);
  const params = new URLSearchParams(search);
  const get = (key: string) => params.get(key) || undefined;
  if (parts[0] === "u" && parts[1]) return { view: "user", username: parts[1] };
  if (parts[0] === "search") {
    return {
      view: "search",
      filters: {
        system: get("system"),
        selector: get("selector"),
        level: get("level"),
        q: get("q"),
        heldBy: get("heldBy"),
        direct: params.get("direct") === "1" || undefined,
      },
    };
  }
  // `/groups` was this screen's address until the tree moved out of the forms
  // page. It is not a second route — it is READ as the tree, and App
  // canonicalises the address, so links already in people's chats open the
  // right screen with their prefill intact. `leaving=1` was the old spelling of
  // one action and is understood the same way.
  if (parts[0] === "tree" || parts[0] === "groups") {
    const group = get("group");
    const user = get("user");
    const legacy = params.get("leaving") === "1" ? "group.leave" : undefined;
    const action = FORM_ACTIONS.find((a) => a === get("action")) ?? legacy;
    return {
      view: "tree",
      // An old link carried no action at all: a group or a person in it meant
      // the membership form, and a join is what that form defaulted to.
      action: action ?? (parts[0] === "groups" && (group || user) ? "group.join" : undefined),
      group,
      user,
    };
  }
  if (parts[0] === "new") {
    return {
      view: "new",
      pattern: { system: get("system"), selector: get("selector"), level: get("level") },
      subject: get("subject"),
    };
  }
  if (parts[0] === "audit") return { view: "audit" };
  if (parts[0] === "requests") {
    return parts[1] ? { view: "request", id: parts[1] } : { view: "requests" };
  }
  return { view: "me" };
}

const query = (params: Record<string, string | undefined>): string => {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value) search.set(key, value);
  }
  const text = search.toString();
  return text ? `?${text}` : "";
};

export function routePath(route: Route): string {
  switch (route.view) {
    case "user":
      return `/u/${encodeURIComponent(route.username)}`;
    case "request":
      return `/requests/${encodeURIComponent(route.id)}`;
    case "search": {
      const { direct, ...filters } = route.filters;
      return `/search${query({ ...filters, direct: direct ? "1" : undefined })}`;
    }
    case "tree":
      return `/tree${query({
        action: route.action,
        group: route.group,
        user: route.user,
      })}`;
    case "new":
      return `/new${query({ ...route.pattern, subject: route.subject })}`;
    case "me":
      return "/";
    default:
      return `/${route.view}`;
  }
}
