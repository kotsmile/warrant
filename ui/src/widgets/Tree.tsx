import { Dialog, useDebouncedValue } from "@/components";
import { useState } from "react";

import { useDirectory, useGroups } from "@/features/queries";
import type { GroupNode } from "@/shared/api/types";
import type { FormAction } from "@/shared/lib/route";
import { Button, Field, TextInput } from "@/shared/ui/Form";
import { Card, Note, Page } from "@/shared/ui/Page";
import { CreateForm, DeleteForm, MembershipForm } from "@/widgets/GroupForms";
import { GroupTree } from "@/widgets/GroupTree";
import { CreateUserForm, DisableUserForm } from "@/widgets/UserForms";

export interface Prefill {
  group?: string;
  user?: string;
}

/**
 * The group tree: who exists, who is in what, and what each membership carries.
 *
 * The forms are OVERLAYS over it rather than a page of their own, because every
 * one of them starts at a node — the `+` on a group, the `×` on a person — and a
 * form whose value is entirely in being prefilled has nothing to offer anybody
 * who arrives at it with the fields empty. The two account forms are the
 * exception and sit in the header, since onboarding starts with nobody.
 *
 * Each overlay has an ADDRESS (`?action=group.join&user=…`), so "add this
 * person here" is a link somebody sends; the action's spelling is the request
 * kind it files, which is also what the queue calls it afterwards.
 */
export function Tree({
  action,
  group,
  user,
  onOpen,
  onEdit,
  onClose,
  onCreated,
  onUser,
}: {
  action?: FormAction;
  group: string;
  user: string;
  /** Opening one — a navigation, because it is what a link does. */
  onOpen: (action: FormAction, prefill: Prefill) => void;
  /** Typing in the open one — the address keeps up without an entry per keystroke. */
  onEdit: (action: FormAction, prefill: Prefill) => void;
  onClose: () => void;
  onCreated: (id: string) => void;
  onUser: (username: string) => void;
}) {
  const groups = useGroups();
  const [query, setQuery] = useState("");
  const needle = useDebouncedValue(query.trim(), 250);
  const directory = useDirectory(needle);

  const tree = groups.data ?? [];
  // The directory answers who EXISTS; the tree answers where they sit. The
  // difference between the two sets is the useful part: somebody the directory
  // knows and the tree has never heard of is in no group at all, which is the
  // answer behind "why does he have no access".
  const found = (directory.data?.users ?? []).map((u) => u.username);
  const placed = new Set(found.filter((username) => inTree(tree, username)));
  const elsewhere = found.filter((username) => !placed.has(username));

  return (
    <Page
      title="Tree"
      subtitle="Who exists, who is in what, and what each membership carries. Every change here is a request like any other."
    >
      <Card className="mb-4">
        <div className="flex flex-wrap items-end gap-3">
          <Field label="Find somebody" className="min-w-72 flex-1" hint="by handle, name or address">
            <TextInput
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="alice…"
            />
          </Field>
          <span className="flex-1" />
          {/* Open to everybody, like every other ask on this screen: filing a
              request is separate from deciding it, and hiding the button behind
              the approver's role meant the person who NOTICED something needed
              doing was the one who could not say so. */}
          <Button tone="quiet" onClick={() => onOpen("group.create", {})}>
            New group
          </Button>
          <Button tone="quiet" onClick={() => onOpen("user.create", {})}>
            New account
          </Button>
          <Button tone="quiet" onClick={() => onOpen("user.delete", {})}>
            Disable an account
          </Button>
        </div>

        {needle && elsewhere.length > 0 && (
          <div className="mt-3">
            <Note>
              {elsewhere.map((username) => (
                <button
                  key={username}
                  onClick={() => onUser(username)}
                  className="mr-2 cursor-pointer font-mono text-row text-accent-light underline-offset-2 hover:underline"
                >
                  @{username}
                </button>
              ))}
              — {elsewhere.length === 1 ? "exists but is" : "exist but are"} in no group at all.
            </Note>
          </div>
        )}
        {needle && directory.data && found.length === 0 && (
          <div className="mt-3">
            <Note>Nobody matches “{needle}”.</Note>
          </div>
        )}
      </Card>

      {groups.isLoading && <Note>Loading…</Note>}
      {groups.error && (
        <p className="text-sm text-destructive">{(groups.error as Error).message}</p>
      )}

      <div className="space-y-1">
        {tree.map((node) => (
          <GroupTree
            key={node.path}
            node={node}
            highlight={placed}
            onAction={onOpen}
            onUser={onUser}
          />
        ))}
      </div>

      {action && (
        <Dialog title={TITLE[action]} onClose={onClose} size={action === "group.delete" ? "sm" : "md"}>
          <Form
            action={action}
            group={group}
            user={user}
            onEdit={onEdit}
            onClose={onClose}
            onCreated={onCreated}
          />
        </Dialog>
      )}
    </Page>
  );
}

/** Which form the action names. One switch, so a new action fails to compile. */
function Form({
  action,
  group,
  user,
  onEdit,
  onClose,
  onCreated,
}: {
  action: FormAction;
  group: string;
  user: string;
  onEdit: (action: FormAction, prefill: Prefill) => void;
  onClose: () => void;
  onCreated: (id: string) => void;
}) {
  switch (action) {
    case "group.join":
    case "group.leave":
      return (
        <MembershipForm
          group={group}
          user={user}
          leaving={action === "group.leave"}
          // Editing a field keeps the overlay open and the address current, so
          // the link stays copyable while it is being filled in. It REPLACES:
          // an entry per keystroke would make Back undo the typing one letter
          // at a time instead of leaving the form.
          onChange={(nextGroup, nextUser, leaving) =>
            onEdit(leaving ? "group.leave" : "group.join", {
              group: nextGroup || undefined,
              user: nextUser || undefined,
            })
          }
          onCreated={onCreated}
        />
      );
    case "group.create":
      return <CreateForm onCreated={onCreated} />;
    case "group.delete":
      return <DeleteForm path={group} onCancel={onClose} onCreated={onCreated} />;
    case "user.create":
      return <CreateUserForm onCreated={onCreated} />;
    case "user.delete":
      return <DisableUserForm onCreated={onCreated} />;
  }
}

const TITLE: Record<FormAction, string> = {
  "group.join": "Add somebody to a group",
  "group.leave": "Take somebody out of a group",
  "group.create": "New group",
  "group.delete": "Delete a group",
  "user.create": "New account",
  "user.delete": "Disable an account",
};

/** Whether the tree holds this account anywhere. */
function inTree(nodes: GroupNode[], username: string): boolean {
  return nodes.some(
    (n) =>
      (n.members ?? []).some((m) => m.username === username) ||
      inTree(n.children ?? [], username),
  );
}
