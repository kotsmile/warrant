import { useEffect, useRef, useState } from "react";

import type { ChainChip, ChainSlot } from "./ChainInput";
import { ChainInput } from "./ChainInput";

/** One realm account, as `GET /api/directory` offers it. */
export interface SubjectUser {
  username: string;
  name?: string;
  email?: string;
}

/**
 * One node of the group tree, as the directory offers it.
 *
 * `kind` is the server's word for what this node IS, and the picker takes it
 * from here and NEVER from the depth or the name: today a role lives in the
 * tree as an ordinary nested group and arrives without a kind, so it draws one
 * chip; the day the tree reports `role`, the same node draws two. That is the
 * whole reason the field exists — the migration must cost no UI change.
 */
export interface SubjectGroup {
  path: string;
  name: string;
  kind?: "group" | "role";
  /** kind === "role": the path of the group the role lives in. */
  group?: string;
  /** kind === "role": that group's bare name. Derived from the path if absent. */
  groupName?: string;
}

export interface SubjectSuggestions {
  users: SubjectUser[];
  groups: SubjectGroup[];
}

/** Where the suggestions come from — the app's own `GET /api/directory`. */
export type SubjectDirectory = (
  query: string,
  signal: AbortSignal,
) => Promise<SubjectSuggestions>;

export interface SubjectPickerProps {
  /**
   * The CANONICAL subject: a username, or the full path of the node. It is what
   * the form submits and what a link carries, so it survives being copied out
   * of the address bar; the chips are how it is read, never what it is.
   */
  value: string;
  onChange: (value: string) => void;
  directory: SubjectDirectory;
  /** Offer people. */
  users?: boolean;
  /** Offer groups, and the roles inside them. */
  groups?: boolean;
  placeholder?: string;
  inputClassName?: string;
}

/** One resolved subject. `group` is filled only for a role. */
interface Node {
  kind: "user" | "group" | "role";
  value: string;
  text: string;
  hint?: string;
  group?: { text: string; value: string };
  unresolved?: boolean;
}

const leafOf = (path: string) => path.slice(path.lastIndexOf("/") + 1);
const parentOf = (path: string) => path.slice(0, path.lastIndexOf("/"));
// A role node carries a `role-` prefix; a group is the ordinary node and
// carries its bare name. The prefix is the wire's spelling of what the label
// already says, so it is stripped for display and kept in the value.
const display = (text: string) => text.replace(/(^|\/)role-/g, "$1");

const userNode = (user: SubjectUser): Node => ({
  kind: "user",
  value: user.username,
  text: user.username,
  hint: user.name || user.email,
});

const groupNode = (group: SubjectGroup): Node => {
  if (group.kind !== "role") {
    return {
      kind: "group",
      value: group.path,
      text: display(group.name || leafOf(group.path)),
      hint: display(group.path),
    };
  }
  const path = group.group ?? parentOf(group.path);
  return {
    kind: "role",
    value: group.path,
    text: display(group.name || leafOf(group.path)),
    hint: display(group.path),
    group: { value: path, text: display(group.groupName || leafOf(path)) },
  };
};

/**
 * The chips for one node: a user is one, a group is one, a role is two — the
 * group it lives in, then its leaf. The value is the same string either way,
 * because the two chips are one node read aloud.
 */
const chipsOf = (node: Node | undefined): ChainChip[] => {
  if (!node) return [];
  if (node.kind === "role" && node.group) {
    return [
      { label: "Group", text: node.group.text, value: node.group.value },
      { label: "Role", text: node.text, value: node.value, unresolved: node.unresolved },
    ];
  }
  return [
    {
      label: node.kind === "user" ? "User" : "Group",
      text: node.text,
      name: node.kind === "user" ? node.hint : undefined,
      value: node.value,
      unresolved: node.unresolved,
    },
  ];
};

const row = (node: Node) => (
  <span className="flex items-baseline gap-2">
    <span className="font-mono">{node.text}</span>
    <span className="shrink-0 rounded bg-elevated px-1 text-caption text-muted-foreground">
      {node.kind}
    </span>
    {node.hint && <span className="truncate text-caption text-muted-foreground">{node.hint}</span>}
  </span>
);

/**
 * What a value MEANS, asked of the directory rather than guessed. A value the
 * directory does not know comes back unresolved — a link whose group was
 * renamed away must say so, not drop half of itself and submit the rest.
 *
 * The query is the node's NAME, never its path: the directory searches Keycloak
 * by name and then keeps whatever branch came back whose path matches, so a
 * full path as the query matches nothing at all.
 */
const resolve = async (
  value: string,
  directory: SubjectDirectory,
  signal: AbortSignal,
): Promise<Node> => {
  const answer = await directory(leafOf(value), signal);
  if (!value.startsWith("/")) {
    const user = answer.users.find((u) => u.username === value);
    return user ? userNode(user) : { kind: "user", value, text: value, unresolved: true };
  }
  const group = answer.groups.find((g) => g.path === value);
  // An unresolved chip shows the WHOLE path: it is the only thing left that
  // says which node was meant.
  return group ? groupNode(group) : { kind: "group", value, text: display(value), unresolved: true };
};

/**
 * The subject of a delegation or a request: a user, a group, or a role in a
 * group — one chip, one chip, two chips. Both consoles use this, so the
 * grammar is written once; `ChainInput` underneath it stays ignorant of it.
 *
 * Free text is still legal while nothing is picked, exactly as the old field
 * was: the value is what is typed until a suggestion is accepted, and the
 * server is what decides.
 */
export function SubjectPicker({
  value,
  onChange,
  directory,
  users = true,
  groups = true,
  placeholder,
  inputClassName,
}: SubjectPickerProps) {
  const [node, setNode] = useState<Node | undefined>();
  const [query, setQuery] = useState("");
  // The picked node, synchronously: ChainInput reports a pick and then clears
  // the query, and the second callback must not overwrite what the first said.
  const nodeRef = useRef<Node | undefined>(undefined);
  // The fetcher, held so that an inline arrow — the natural way to pass one —
  // cannot re-fire the resolution effect on every render.
  const dirRef = useRef(directory);
  dirRef.current = directory;

  const pick = (next: Node | undefined) => {
    nodeRef.current = next;
    setNode(next);
  };

  const current = node ? node.value : query.trim();

  // The value arrived from OUTSIDE — a link, a paste, a form reset — so it has
  // to be read back into chips. A value the field itself produced is already
  // current and never re-fetches.
  useEffect(() => {
    if (value === current) return;
    if (!value) {
      pick(undefined);
      setQuery("");
      return;
    }
    const ctrl = new AbortController();
    resolve(value, dirRef.current, ctrl.signal)
      .then((next) => {
        if (ctrl.signal.aborted) return;
        // A HANDLE that matches no account is not a pick — it is text somebody
        // typed, or a prefill nothing confirmed. Left as a chip it locked the
        // field: a chip closes the slot, so the only way to name a different
        // person was to find the × first. So it goes back into the query, where
        // it can be typed over.
        //
        // A PATH is the opposite and keeps its chip: `/acme/sales` that
        // resolves to nothing is a link whose group was renamed away, and that
        // has to SAY so rather than look like something half-typed.
        if (next.unresolved && !value.startsWith("/")) {
          pick(undefined);
          setQuery(value);
          return;
        }
        pick(next);
        setQuery("");
      })
      .catch(() => undefined);
    return () => ctrl.abort();
  }, [value, current]);

  const label = users && groups ? "Subject" : users ? "User" : "Group";

  const subjectSlot: ChainSlot<Node> = {
    label,
    placeholder,
    minLength: 1,
    itemKey: (item) => `${item.kind}:${item.value}`,
    renderItem: row,
    fetchItems: async (q, signal) => {
      const answer = await dirRef.current(q, signal);
      return [
        ...(users ? answer.users.map(userNode) : []),
        ...(groups ? answer.groups.map(groupNode) : []),
      ];
    },
  };

  // What is inside a group. An empty query asks the directory by the group's
  // PATH — the route that answers the node and its direct children (a NAME
  // query cannot: since Keycloak 23 a search result never carries a match's
  // children) — and a typed word searches by name, narrowing to the child
  // named that. Either way only DIRECT children survive, since a grandchild is
  // reached by picking its parent first.
  const insideSlot = (group: Node): ChainSlot<Node> => ({
    label: "Group or Role",
    placeholder: "inside",
    minLength: 0,
    emptyHint: `nothing inside ${group.text} — the group itself is the whole subject`,
    itemKey: (item) => `${item.kind}:${item.value}`,
    renderItem: row,
    fetchItems: async (q, signal) => {
      const answer = await dirRef.current(q || group.value, signal);
      return answer.groups
        .filter(
          (g) =>
            g.path.startsWith(`${group.value}/`) &&
            !g.path.slice(group.value.length + 1).includes("/"),
        )
        .map(groupNode);
    },
  });

  const open = node && node.kind === "group" && !node.unresolved ? insideSlot(node) : undefined;

  return (
    <ChainInput
      chips={chipsOf(node)}
      slot={node ? open : subjectSlot}
      query={query}
      onQueryChange={(next) => {
        setQuery(next);
        // Nothing picked yet: what is typed IS the value, as it was before
        // this field had chips at all.
        if (!nodeRef.current) onChange(next.trim());
      }}
      onPick={(item) => {
        pick(item);
        onChange(item.value);
      }}
      onRemoveFrom={(index) => {
        // Dropping the role of a pair leaves its group — and its list opens on
        // what else is inside it, which is the edit this exists for.
        const back = index > 0 && node?.kind === "role" && node.group
          ? { kind: "group" as const, value: node.group.value, text: node.group.text }
          : undefined;
        pick(back);
        onChange(back?.value ?? "");
      }}
      // A pasted PATH is a whole value and is resolved as one; a pasted word is
      // somebody typing faster, and lands in the query where it suggests.
      onPaste={(text) => {
        const next = text.trim();
        if (!next.startsWith("/")) return false;
        onChange(next);
        return true;
      }}
      inputClassName={inputClassName}
    />
  );
}
