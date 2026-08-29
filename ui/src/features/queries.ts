import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, type RequestFilter, type AccessFilter } from "@/shared/api/client";
import type { ArgoProject, NewRequest, SystemVocabulary } from "@/shared/api/types";
import { flattenPaths } from "@/shared/lib/access";

export const keys = {
  meta: ["meta"] as const,
  groups: ["groups"] as const,
  projects: ["projects"] as const,
  vocabulary: ["vocabulary"] as const,
  user: (username: string) => ["users", username] as const,
  accesses: (filter: AccessFilter) => ["roles", filter] as const,
  requests: (filter: RequestFilter) => ["requests", filter] as const,
  request: (id: string) => ["requests", id] as const,
  audit: ["audit"] as const,
};

export function useMeta() {
  return useQuery({ queryKey: keys.meta, queryFn: api.meta, staleTime: Infinity });
}

// The group tree changes when a request lands, not while somebody reads it.
export function useGroups() {
  return useQuery({ queryKey: keys.groups, queryFn: api.groups, staleTime: 5 * 60_000 });
}

/**
 * Every group path in the tree, flat. A group selector is the shortest suffix
 * of a path that is unambiguous, so anything rendering or building one needs
 * the tree — and this is the one cached query all of them share (an empty list
 * while it loads means "resolve nothing", never "guess").
 */
export function useGroupPaths(): string[] {
  const groups = useGroups();
  return flattenPaths(groups.data ?? []);
}

/**
 * The declared ArgoCD AppProjects — what a `project.<name>` crumb offers. They
 * change with a merge request rather than with anything warrant does, so they
 * are cached like the tree.
 */
export function useProjects(): ArgoProject[] {
  const projects = useQuery({
    queryKey: keys.projects,
    queryFn: api.projects,
    staleTime: 5 * 60_000,
  });
  return projects.data ?? [];
}

/**
 * The role grammar, from the server: which systems exist, what each may reach
 * and how much. It changes with a merge request (keycloak-realm/systems.yaml),
 * so it is cached like the tree — and the empty list while it loads means the
 * picker offers nothing yet, never a stale compiled copy.
 */
export function useVocabulary(): SystemVocabulary[] {
  const vocabulary = useQuery({
    queryKey: keys.vocabulary,
    queryFn: api.vocabulary,
    staleTime: 5 * 60_000,
  });
  return vocabulary.data ?? [];
}

/**
 * The directory, searched by hand rather than through an autosuggest.
 *
 * The tree's search asks it — and not just the members it already holds —
 * because "he is in no group at all" is the answer people come here for, and a
 * name that appears nowhere in the tree is indistinguishable from a typo
 * without it.
 */
export function useDirectory(q: string) {
  return useQuery({
    queryKey: ["directory", q],
    queryFn: ({ signal }) => api.directory(q, signal),
    enabled: q.length > 1,
    staleTime: 60_000,
  });
}

export function useUser(username: string | undefined) {
  return useQuery({
    queryKey: keys.user(username ?? ""),
    queryFn: () => api.user(username!),
    enabled: Boolean(username),
  });
}

/**
 * The role search. `enabled` is the search screen's own gate: with no system
 * chosen there is no pattern yet, and asking for every role in the realm to
 * fill a screen nobody has narrowed is a slow answer to a question not asked.
 */
export function useAccesses(filter: AccessFilter, enabled = true) {
  return useQuery({
    queryKey: keys.accesses(filter),
    queryFn: () => api.accesses(filter),
    enabled,
  });
}

export function useRequests(filter: RequestFilter) {
  return useQuery({ queryKey: keys.requests(filter), queryFn: () => api.requests(filter) });
}

export function useRequest(id: string | undefined) {
  return useQuery({
    queryKey: keys.request(id ?? ""),
    queryFn: () => api.requestById(id!),
    enabled: Boolean(id),
  });
}

export function useCreateRequest() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: NewRequest) => api.create(body),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["requests"] });
      void qc.invalidateQueries({ queryKey: keys.audit });
    },
  });
}

/**
 * Deciding invalidates almost everything, and that is not laziness: an approval
 * provisions the grant, so the roles a person holds, the group tree and the
 * audit feed are all downstream of it — and the screen that shows the result is
 * usually not the one the button was on.
 */
function useDecision(decide: (note?: string) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: decide,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["requests"] });
      void qc.invalidateQueries({ queryKey: ["roles"] });
      void qc.invalidateQueries({ queryKey: ["users"] });
      void qc.invalidateQueries({ queryKey: keys.groups });
      void qc.invalidateQueries({ queryKey: keys.audit });
    },
  });
}

export function useApprove(id: string) {
  return useDecision((note?: string) => api.approve(id, note));
}

export function useReject(id: string) {
  return useDecision((note?: string) => api.reject(id, note));
}

export function useAudit(enabled: boolean) {
  return useQuery({ queryKey: keys.audit, queryFn: () => api.audit(), enabled });
}
