import { useState } from "react";

import { leafOf, nodeName, parseAccess, selectorToPath, isRoleNode } from "@/shared/lib/access";

/**
 * How warrant writes down an identifier: what it MEANS first, then the string
 * itself, and the string is copyable.
 *
 * Both halves are load-bearing and neither replaces the other.
 * `wiki:group.ops:read` and `/acme/ops/role-keeper` are exact —
 * they are what a request carries and what a realm file holds — and they are
 * also unreadable at a glance, which is how a screen full of them turns into a
 * screen nobody reads. So the tokens carry the meaning and the code carries the
 * identity, and clicking the code puts it on the clipboard, because the reason
 * anybody wants the raw form is to paste it somewhere.
 *
 * The tokens deliberately look like the ones the pickers build. Reading an
 * access and writing one are the same grammar, and drawing them differently
 * would make somebody learn it twice.
 */
function Token({ label, value }: { label: string; value: string }) {
  return (
    <span className="flex shrink-0 items-baseline gap-1 rounded-md bg-elevated px-1.5 py-0.5 text-row text-foreground">
      <span className="text-caption text-muted-foreground">{label}:</span>
      {value}
    </span>
  );
}

/** The exact string, on the clipboard when clicked. */
export function CopyCode({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      onClick={() => {
        void navigator.clipboard?.writeText(text);
        setCopied(true);
        window.setTimeout(() => setCopied(false), 1200);
      }}
      title={copied ? "Copied" : `Copy ${text}`}
      className="cursor-pointer rounded font-mono text-caption text-muted-foreground transition-colors hover:text-foreground"
    >
      {copied ? "copied" : text}
    </button>
  );
}

/**
 * An access, as `[System: wiki][Scope: group][Group: ops][Access: read]`
 * followed by `wiki:group.ops:read`.
 *
 * A string this cannot parse is drawn as the code alone — a realm role somebody
 * added by hand is exactly the one worth SEEING, and inventing tokens for it
 * would be inventing a meaning it does not have.
 */
export function AccessTokens({
  access,
  paths = [],
  nowrap = false,
  code = true,
}: {
  access: string;
  paths?: string[];
  /** Keep it on ONE line and let the tail clip — what a table row wants. */
  nowrap?: boolean;
  /**
   * Show the raw string after the tokens. False in the TABLES, where the same
   * identifier appears on every row and the code form doubled each one's width
   * for a string nobody was reading there. It stays wherever an identifier is
   * the subject rather than a cell — a request's detail, the audit feed — which
   * is also where somebody actually wants to copy one.
   */
  code?: boolean;
}) {
  const { system, selector, level } = parseAccess(access);
  const tokens: { label: string; value: string }[] = [];
  if (system && selector && level) {
    tokens.push({ label: "System", value: system });
    const [scope, ...rest] = selector.split(".");
    tokens.push({ label: "Scope", value: scope });
    const qualifier = rest.join(".");
    if (scope === "group") {
      // The group's own name, resolved against the tree — `web.developer` is
      // a disambiguating spelling, not a thing anybody calls it.
      const path = selectorToPath(selector, paths);
      tokens.push({
        label: "Group",
        value: path ? nodeName(leafOf(path)) : qualifier || "every group",
      });
    } else if (qualifier) {
      tokens.push({ label: scope === "project" ? "Project" : "App", value: qualifier });
    }
    tokens.push({ label: "Access", value: level });
  }

  return (
    <span className={row(nowrap)}>
      {tokens.map((t) => (
        <Token key={t.label + t.value} {...t} />
      ))}
      {/* An access this cannot parse has no tokens, so the code is all there
          is — it is shown whatever `code` says, or the row would be blank. */}
      {(code || tokens.length === 0) && <CopyCode text={access} />}
    </span>
  );
}

const row = (nowrap: boolean) =>
  `flex items-baseline gap-1 ${
    nowrap ? "min-w-0 flex-nowrap overflow-hidden whitespace-nowrap" : "flex-wrap"
  }`;

/**
 * A node of the tree, as `[Group: ops][Role: keeper]` followed by its path.
 *
 * Two tokens for a role and one for a group, which is the grammar the subject
 * picker draws — a role is read as "keeper, in ops", and the root above them
 * is not part of how anybody says it.
 */
export function GroupTokens({
  path,
  nowrap = false,
  code = true,
}: {
  path: string;
  nowrap?: boolean;
  code?: boolean;
}) {
  const leaf = leafOf(path);
  const parent = path.slice(0, path.lastIndexOf("/"));
  const tokens = isRoleNode(leaf)
    ? [
        { label: "Group", value: nodeName(leafOf(parent)) },
        { label: "Role", value: nodeName(leaf) },
      ]
    : [{ label: "Group", value: nodeName(leaf) }];

  return (
    <span className={row(nowrap)}>
      {tokens.map((t) => (
        <Token key={t.label + t.value} {...t} />
      ))}
      {code && <CopyCode text={path} />}
    </span>
  );
}
