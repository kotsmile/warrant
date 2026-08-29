import { useState } from "react";

import { useCreateRequest } from "@/features/queries";
import { ApiError } from "@/shared/api/client";
import { Button, Field, TextInput } from "@/shared/ui/Form";
import { Card } from "@/shared/ui/Page";
import { rootGroup } from "@/shared/lib/access";
import { accountAddress, accountDomain } from "@/shared/lib/request";
import { SubjectField } from "@/widgets/SubjectField";

/**
 * The account lifecycle: onboarding somebody, and offboarding them.
 *
 * It is the ORGANIZATION's, not any application's — `org:system:user.create`
 * and `org:system:user.delete` — which is why the two forms sit beside the
 * group ones rather than inside a console for a tool. An account is what every
 * other request in warrant is eventually about.
 *
 * Filing stays open, as it is for every kind: anybody may ask for a colleague's
 * account, and the approval map decides. So neither form is hidden behind a
 * role the way the new-group one is.
 */

/**
 * A nickname is the account, the local half of the address and the name every
 * audit row will carry, so the shape is checked here rather than left to a 400.
 *
 * Lowercase, and separators only INSIDE: an address is compared
 * case-insensitively by everything that will ever read it, and a leading or
 * trailing dot is legal in neither Keycloak nor most mail.
 */
const NICKNAME = /^[a-z0-9][a-z0-9._-]*[a-z0-9]$/;

/**
 * The two prefixes a person's account may never take. `bot-` is the machine
 * identities, declared per stack in terraform, and `service-account-` is what
 * Keycloak names a client's own account — an account of either shape made here
 * would answer to a name something else already owns.
 */
const RESERVED = ["bot-", "service-account-"];

function nicknameError(nick: string): string | undefined {
  if (!nick) return undefined;
  if (nick.length < 3 || nick.length > 255) return "between 3 and 255 characters";
  if (!NICKNAME.test(nick)) {
    return "lowercase a-z and 0-9, with - . _ inside only";
  }
  const reserved = RESERVED.find((prefix) => nick.startsWith(prefix));
  return reserved ? `${reserved} is reserved — that is not a person's account` : undefined;
}

/**
 * Asking for a colleague's account.
 *
 * The preview is the whole point of the form: the request carries a nickname
 * and a name, and what approval PRODUCES — the address, the group — is derived
 * from them by warrant. Somebody about to ask for an account should be reading
 * the account, not the three fields it is computed from.
 */
export function CreateUserForm({ onCreated }: { onCreated: (id: string) => void }) {
  const [firstName, setFirstName] = useState("");
  const [lastName, setLastName] = useState("");
  const [user, setUser] = useState("");
  const [reason, setReason] = useState("");
  const create = useCreateRequest();

  const nick = user.trim().toLowerCase();
  const invalid = nicknameError(nick);
  const ready = Boolean(nick) && !invalid && Boolean(firstName.trim()) && Boolean(lastName.trim());

  return (
    <Card>
      <div className="flex flex-wrap items-start gap-3">
        <Field label="First name" className="w-48">
          <TextInput
            value={firstName}
            onChange={(e) => setFirstName(e.target.value)}
            placeholder="Ivan"
          />
        </Field>
        <Field label="Last name" className="w-48">
          <TextInput
            value={lastName}
            onChange={(e) => setLastName(e.target.value)}
            placeholder="Petrov"
          />
        </Field>
        <Field
          label="Nickname"
          className="min-w-64 flex-1"
          hint={invalid ?? "the account, and the address it is reachable at"}
        >
          <TextInput
            value={user}
            onChange={(e) => setUser(e.target.value)}
            placeholder="ivan.petrov"
          />
        </Field>
      </div>

      <p className="mt-2 text-meta text-muted-foreground">
        {nick && !invalid ? (
          <>
            The account will be <span className="font-mono">{nick}</span>, addressed{" "}
            <span className="font-mono">{accountAddress(nick)}</span>, in{" "}
            <span className="font-mono">{rootGroup()}</span> and no other group. Every access after
            that is a request of its own.
          </>
        ) : (
          "The account joins the root group and holds nothing else — access is asked for separately."
        )}
      </p>

      {/* The one way this request lands and still does not work. Sign-in is
          brokered to Google BY EMAIL: the broker links an existing Google
          account to this one and creates nothing, so an address the person's
          Google account does not carry is an account nobody can sign in to. */}
      <p className="mt-2 rounded-lg bg-warning/10 px-2 py-1 text-meta text-warning">
        {`Their Google account must be ${nick && !invalid ? accountAddress(nick) : `<nickname>@${accountDomain()}`} exactly. Sign-in is brokered to Google by address — the broker links an account that already exists and creates none, so a mismatch here is an account nobody can get into.`}
      </p>

      <p className="mt-2 text-meta text-muted-foreground">
        Decided by any one of org:system:user.create and org:system:admin.
      </p>

      <div className="mt-3">
        <Field label="Why" hint="the approver reads this">
          <TextInput
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="joining the platform team on Monday"
          />
        </Field>
      </div>

      {create.error && (
        <p className="mt-2 text-sm text-destructive">{(create.error as ApiError).message}</p>
      )}

      <div className="mt-3">
        <Button
          disabled={!ready || create.isPending}
          onClick={() =>
            create.mutate(
              {
                kind: "user.create",
                user: nick,
                firstName: firstName.trim(),
                lastName: lastName.trim(),
                reason: reason.trim() || undefined,
              },
              { onSuccess: (request) => onCreated(request.id) },
            )
          }
        >
          {create.isPending ? "Requesting…" : "Request"}
        </Button>
      </div>
    </Card>
  );
}

/**
 * Offboarding. The account is DISABLED and not removed, which is the whole
 * reason this is safe to ask for: everything the person did keeps resolving to
 * somebody, and what they held is still readable on their page afterwards.
 *
 * The field is the directory picker rather than a text box — an offboarding
 * typed from memory is the one request where a near-miss disables the wrong
 * colleague.
 */
export function DisableUserForm({ onCreated }: { onCreated: (id: string) => void }) {
  const [user, setUser] = useState("");
  const [reason, setReason] = useState("");
  const create = useCreateRequest();

  const nick = user.trim();

  return (
    <Card>
      <div className="flex flex-wrap items-start gap-3">
        <Field label="User" className="min-w-80 flex-1" hint="the account to disable">
          <SubjectField value={user} onChange={setUser} groups={false} placeholder="nickname" />
        </Field>
      </div>

      <p className="mt-2 text-meta text-muted-foreground">
        The account is disabled, not deleted: its groups, its accesses and everything it appears in
        stay as they are, and it can be turned back on. Removing what it holds is a request of its
        own.
      </p>

      <p className="mt-1 text-meta text-muted-foreground">
        Decided by any one of org:system:user.delete and org:system:admin.
      </p>

      <div className="mt-3">
        <Field label="Why" hint="the approver reads this">
          <TextInput
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            placeholder="left the company last Friday"
          />
        </Field>
      </div>

      {create.error && (
        <p className="mt-2 text-sm text-destructive">{(create.error as ApiError).message}</p>
      )}

      <div className="mt-3">
        <Button
          tone="danger"
          disabled={!nick || create.isPending}
          onClick={() =>
            create.mutate(
              { kind: "user.delete", user: nick, reason: reason.trim() || undefined },
              { onSuccess: (request) => onCreated(request.id) },
            )
          }
        >
          {create.isPending ? "Requesting…" : "Request"}
        </Button>
      </div>
    </Card>
  );
}
