import { useState } from "react";
import { ChevronDownIcon, ChevronRightIcon, PlusIcon, XIcon } from "@/components";

import type { GroupMember, GroupNode } from "@/shared/api/types";
import type { FormAction } from "@/shared/lib/route";
import { Button } from "@/shared/ui/Form";
import { isRoleNode, leafOf, nodeName } from "@/shared/lib/access";

/**
 * One node of the group tree.
 *
 * A GROUP is a row that opens; a ROLE IN A GROUP is not a row at all — it is a
 * delimiter inside its parent's list of people. That asymmetry is the tree's
 * own: a role is a leaf that carries members and accesses and never contains
 * another node, so drawing it with the full chrome of a container (its own
 * card, its own chevron, its own nesting step) said it might. What people
 * actually read down this screen is a roster, and a role is a heading in it.
 *
 * What a row shows is WHO IS IN IT; the accesses are behind the fold, because
 * "who is in the platform team" is asked constantly and "what does this node
 * grant" is asked once somebody is already looking at one node.
 */
export function GroupTree({
  node,
  depth = 0,
  highlight,
  onAction,
  onUser,
}: {
  node: GroupNode;
  depth?: number;
  /** Handles the search matched. A branch holding one opens itself. */
  highlight: Set<string>;
  /** Every button on the tree opens a form, and every form files a request. */
  onAction: (action: FormAction, prefill: { group?: string; user?: string }) => void;
  onUser: (username: string) => void;
}) {
  const [open, setOpen] = useState(depth === 0);
  const children = node.children ?? [];
  // Roles fold into this node's body; only groups nest as rows of their own.
  const roles = children.filter((c) => isRoleNode(leafOf(c.path)));
  const groups = children.filter((c) => !isRoleNode(leafOf(c.path)));
  const members = node.members ?? [];
  const anything = groups.length > 0 || roles.length > 0 || members.length > 0;
  // A search EXPANDS rather than filters: the answer to "where does he sit" is
  // the path plus what is beside it — the sibling role he is NOT in is half the
  // answer, and a filtered tree cuts it out at the moment it is wanted.
  const shown = open || contains(node, highlight);

  return (
    <>
      <div
        style={{ marginLeft: depth * 16 }}
        className="flex flex-wrap items-center gap-2 rounded-card border border-border bg-card px-2 py-1.5"
      >
        <button
          onClick={() => setOpen((was) => !was)}
          aria-label={shown ? `Collapse ${node.name}` : `Expand ${node.name}`}
          aria-expanded={shown}
          className="w-4 shrink-0 cursor-pointer text-muted-foreground hover:text-foreground"
        >
          {anything ? shown ? <ChevronDownIcon size={11} /> : <ChevronRightIcon size={11} /> : null}
        </button>
        {/* The node's OWN name. The indentation is already the path, so
            repeating the whole thing on every row made the shape of the tree
            hard to see; the full path stays on the tooltip, because that is
            what a request carries. */}
        <button
          onClick={() => setOpen((was) => !was)}
          className="cursor-pointer font-mono text-sm text-foreground"
          title={node.path}
        >
          {nodeName(leafOf(node.path))}
        </button>
        <span className="text-meta text-muted-foreground">{count(node)}</span>

        <span className="flex-1" />
        {/* Always "add", never "leave": leaving is removing a person from a
            node, which is what the × on that person's own row does — a second
            button meaning the same thing about whoever happens to be looking
            was the odd one out. */}
        <Button
          tone="quiet"
          icon
          label={`Add somebody to ${node.path}`}
          onClick={() => onAction("group.join", { group: node.path })}
        >
          <PlusIcon size={12} />
        </Button>
        <DeleteButton node={node} onAction={onAction} />
      </div>

      {shown && (
        <div
          style={{ marginLeft: depth * 16 + 24 }}
          className="mt-1 mb-1 flex flex-col gap-1.5 border-l border-border pr-2 pl-3"
        >
          <Members
            members={members}
            path={node.path}
            highlight={highlight}
            onUser={onUser}
            onAction={onAction}
          />

          {roles.map((role) => (
            <div key={role.path} className="mt-1 flex flex-col gap-1">
              {/* The delimiter: wider than a person's row and at the same
                  level, so the roster reads as one column broken into named
                  runs rather than as a second tree. */}
              <div className="flex items-center gap-2 border-t border-border pt-1.5">
                <span className="font-mono text-row text-foreground" title={role.path}>
                  {nodeName(leafOf(role.path))}
                </span>
                <span className="text-caption text-muted-foreground">{count(role)}</span>
                <span className="flex-1" />
                <Button
                  tone="quiet"
                  icon
                  label={`Add somebody to ${role.path}`}
                  onClick={() => onAction("group.join", { group: role.path })}
                >
                  <PlusIcon size={12} />
                </Button>
                <DeleteButton node={role} onAction={onAction} />
              </div>
              <Members
                members={role.members ?? []}
                path={role.path}
                highlight={highlight}
                onUser={onUser}
                onAction={onAction}
              />
            </div>
          ))}
        </div>
      )}

      {shown &&
        groups.map((child) => (
          <GroupTree
            key={child.path}
            node={child}
            depth={depth + 1}
            highlight={highlight}
            onAction={onAction}
            onUser={onUser}
          />
        ))}
    </>
  );
}

/**
 * The header counts PEOPLE and nothing else. It used to carry the number of
 * accesses too, which is the fact the fold below already shows in full — and on
 * a line whose job is "how big is this team" a second number just made the
 * first one harder to find.
 */
/** Whether this node or anything under it holds one of the matched handles. */
function contains(node: GroupNode, handles: Set<string>): boolean {
  if (handles.size === 0) return false;
  if ((node.members ?? []).some((m) => handles.has(m.username))) return true;
  return (node.children ?? []).some((c) => contains(c, handles));
}

function count(node: GroupNode): string {
  const n = totalMembers(node);
  return `${n} user${n === 1 ? "" : "s"}`;
}

/**
 * Everybody in this node and everything under it, counted ONCE.
 *
 * Recursive, because a collapsed group would otherwise report the 0 people it
 * holds directly while containing four — the roles beneath it are where the
 * members actually live, so the direct count was 0 on exactly the nodes worth
 * summarising.
 *
 * Distinct, because the same account can be a member of a node AND of one
 * inside it, and adding the two would report a team of three as four. Handles
 * are what a person is, so they are what the set is keyed on.
 */
function totalMembers(node: GroupNode): number {
  const seen = new Set<string>();
  const walk = (n: GroupNode) => {
    for (const m of n.members ?? []) seen.add(m.username);
    for (const c of n.children ?? []) walk(c);
  };
  walk(node);
  return seen.size;
}

// There is no "you are in this one" marker on the header any more. It was a
// chip, then a dot, and both were a footnote about the reader sitting in the
// middle of a line about the node. Your own memberships are on your profile,
// and the roster below names you like anybody else.

/**
 * The roster: one person per row, read down a column. A run of chips stopped
 * being countable at about six.
 *
 * The row is a DIV with two buttons in it rather than one button carrying
 * another — a nested button does not survive the parser, and this row has two
 * separate acts on it: open the person, and take them out of this node.
 */
function Members({
  members,
  path,
  highlight,
  onUser,
  onAction,
}: {
  members: GroupMember[];
  /** The node these people are in — what a removal is about. */
  path: string;
  highlight: Set<string>;
  onUser: (username: string) => void;
  onAction: (action: FormAction, prefill: { group?: string; user?: string }) => void;
}) {
  if (members.length === 0) return null;
  return (
    <div className="flex flex-col">
      {members.map((member) => (
        <div
          key={member.username}
          className={`flex items-center gap-2 rounded-md pl-1.5 transition-colors hover:bg-muted ${
            highlight.has(member.username) ? "bg-elevated ring-1 ring-ring" : ""
          }`}
        >
          <button
            onClick={() => onUser(member.username)}
            title={`What ${member.username} holds, and where each of it comes from`}
            className="flex cursor-pointer items-baseline gap-2 text-left text-row"
          >
            {/* The name is what a person recognises and the handle is what every
                other field in warrant takes, so the row carries both — and they
                stay together, because pushed to opposite edges they stop
                reading as one person. No name falls back to the handle. */}
            <span className="w-40 shrink-0 text-foreground">{member.name || member.username}</span>
            <span className="font-mono text-caption text-muted-foreground">
              @{member.username}
            </span>
          </button>
          {/* Right-aligned into the same column as Delete on the node above, so
              the destructive action is in one place down the whole screen
              rather than wherever a name happened to end. */}
          <span className="flex-1" />
          <span>
            <Button
              tone="danger"
              icon
              title={`Request the removal of ${member.username} from ${path}`}
              label={`Remove ${member.username} from ${path}`}
              onClick={() => onAction("group.leave", { group: path, user: member.username })}
            >
              <XIcon size={12} />
            </Button>
          </span>
        </div>
      ))}
    </div>
  );
}

/**
 * Deleting is refused for anything that still contains something, and the
 * server says so on the request — but a button that is going to be refused is
 * better disabled with the reason on it than pressed and explained.
 */
function DeleteButton({
  node,
  onAction,
}: {
  node: GroupNode;
  onAction: (action: FormAction, prefill: { group?: string }) => void;
}) {
  const children = node.children ?? [];
  const members = node.members ?? [];
  const holds =
    children.length > 0
      ? `${node.name} still contains ${children.length} node(s)`
      : members.length > 0
        ? `${node.name} still has ${members.length} member(s)`
        : "";
  return (
    <Button
      tone="danger"
      icon
      disabled={Boolean(holds)}
      title={holds || `Request the deletion of ${node.path}`}
      label={`Delete ${node.path}`}
      onClick={() => onAction("group.delete", { group: node.path })}
    >
      <XIcon size={12} />
    </Button>
  );
}
