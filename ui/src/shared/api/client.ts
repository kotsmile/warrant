import type {
  AccessRequest,
  ArgoProject,
  AuditEntry,
  DirectorySuggestions,
  GroupNode,
  Meta,
  NewRequest,
  AccessEntry,
  SystemVocabulary,
  UserProfile,
} from "@/shared/api/types";

// ApiError carries the backend's own message, which for a 400 is the text the
// user needs to see ("group /acme/web/developer does not exist") rather
// than a generic failure.
export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.status = status;
    this.name = "ApiError";
  }
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    ...init,
    headers: { Accept: "application/json", "Content-Type": "application/json", ...init?.headers },
  });
  if (res.status === 401) {
    // Session expired — back to the sign-in PAGE, not straight into Keycloak.
    // A bounce nobody can interrupt can only ever offer the SSO door, and the
    // password one is what is wanted on the day Keycloak is the problem.
    const back = window.location.pathname + window.location.search;
    window.location.href = `/login?return=${encodeURIComponent(back)}`;
    throw new ApiError(401, "unauthorized");
  }
  if (res.status === 204) {
    return undefined as T;
  }
  const body = await res.text();
  if (!res.ok) {
    // A 403 from the role gate is plain text, not the JSON the handlers write —
    // it comes from the middleware, before any handler runs.
    throw new ApiError(res.status, parseError(body) ?? body.trim() ?? `${url}: ${res.status}`);
  }
  return (body ? JSON.parse(body) : undefined) as T;
}

function parseError(body: string): string | undefined {
  try {
    const parsed = JSON.parse(body) as { error?: string };
    return parsed.error;
  } catch {
    return undefined;
  }
}

export interface AccessFilter {
  system?: string;
  /**
   * The middle segment of a role, as one dotted token (`group.web.developer`,
   * `app.web-api`, `system`, `user`) — the convention's selector, which is
   * also what the query parameter is called.
   */
  selector?: string;
  access?: string;
  q?: string;
  /**
   * A user or a group path, filtered SERVER-side: resolving which groups a
   * person is in is the server's answer, and a browser holding only the holders
   * of each role could match a username against a direct grant and nothing else.
   * A group path starts with a slash and a username cannot, so one parameter
   * carries both.
   */
  heldBy?: string;
  /** Held by the subject itself — leave out what a group above it grants. */
  direct?: boolean;
}

export interface RequestFilter {
  status?: string;
  kind?: string;
  mine?: boolean;
}

function query(params: Record<string, string | boolean | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === "" || value === false) continue;
    search.set(key, String(value));
  }
  const q = search.toString();
  return q ? `?${q}` : "";
}

export const api = {
  meta: () => request<Meta>("/api/meta"),

  // Object autosuggest for every picker in the app: the realm's users and
  // groups matching q, from oidcx.Directory — by nickname, by display name and
  // by group name or path. Takes the caller's AbortSignal because the caller is
  // a keystroke: a newer query kills the older request.
  directory: (q: string, signal?: AbortSignal) =>
    request<DirectorySuggestions>(`/api/directory?q=${encodeURIComponent(q)}`, { signal }),

  user: (username: string) => request<UserProfile>(`/api/users/${encodeURIComponent(username)}`),
  groups: () => request<GroupNode[]>("/api/groups"),
  // The declared AppProjects a `project.<name>` role may name.
  projects: () => request<ArgoProject[]>("/api/projects"),
  // The role grammar as data: which systems exist and what each may carry —
  // what the picker's system, scope and access slots offer.
  vocabulary: () => request<SystemVocabulary[]>("/api/vocabulary"),
  // `direct` goes over the wire as `1`, the spelling the address bar already
  // uses for it — one flag, one canonical form on both sides.
  accesses: (filter: AccessFilter) =>
    request<AccessEntry[]>(
      `/api/roles${query({ ...filter, direct: filter.direct ? "1" : undefined })}`,
    ),

  requests: (filter: RequestFilter) =>
    request<AccessRequest[]>(`/api/requests${query({ ...filter })}`),
  requestById: (id: string) => request<AccessRequest>(`/api/requests/${encodeURIComponent(id)}`),
  create: (body: NewRequest) =>
    request<AccessRequest>("/api/requests", { method: "POST", body: JSON.stringify(body) }),

  // Deciding is a POST on the request, not a PUT of a status field: what it
  // does is provision the grant and commit it, and only the server knows
  // whether that succeeded.
  approve: (id: string, note?: string) =>
    request<AccessRequest>(`/api/requests/${encodeURIComponent(id)}/approve`, {
      method: "POST",
      body: JSON.stringify({ note }),
    }),
  reject: (id: string, note?: string) =>
    request<AccessRequest>(`/api/requests/${encodeURIComponent(id)}/reject`, {
      method: "POST",
      body: JSON.stringify({ note }),
    }),

  audit: (limit = 200) => request<AuditEntry[]>(`/api/audit?limit=${limit}`),
};
