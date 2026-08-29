import { useEffect, useState } from "react";

import { AppMark } from "./AppMark";

/** What `GET /auth/me` answers — the Session oidcx minted for this browser. */
interface Identity {
  user: string;
  name?: string;
  email?: string;
}

/**
 * The screen between the two gates: signed in, holding no role this tool
 * admits.
 *
 * Protect's answer to "who are you" was fine — it is RequireAnyRole's 403 that
 * landed here, and logging in again cannot change it. Without this screen the
 * app rendered its empty shell with no account and no sign-out button, which is
 * exactly the trap: roles are read when the session is minted, so the one thing
 * a person granted access mid-session needs is the door OUT, to come back in
 * with the new claims.
 *
 * The identity comes from /auth/me — public to any authenticated session, which
 * this caller by definition has — never from /api/meta, whose 403 is why this
 * screen is on. `detail` is that 403's own text, which names the missing roles
 * ("forbidden: this needs one of wiki:system:manage, wiki:user:write") better than a
 * second copy of the list here ever would.
 */
export function NoAccess({ title, detail }: { title: string; detail?: string }) {
  const [who, setWho] = useState<Identity | undefined>();

  useEffect(() => {
    fetch("/auth/me", { headers: { Accept: "application/json" } })
      .then((res) => (res.ok ? (res.json() as Promise<Identity>) : undefined))
      .catch(() => undefined)
      .then(setWho);
  }, []);

  return (
    <div className="flex h-full items-center justify-center bg-background px-6">
      <div className="w-full max-w-sm rounded-card border border-border bg-card p-8 shadow-sm">
        <div className="flex flex-col items-center gap-3">
          <AppMark size={56} />
          <h1 className="text-base font-medium text-foreground">{title}</h1>
        </div>

        <p className="mt-8 text-center text-row text-muted-foreground">
          {who ? (
            <>
              Signed in as <span className="text-foreground">{who.name || who.user}</span>
              {who.email ? <> ({who.email})</> : null}, but this account has no access to {title}.
            </>
          ) : (
            <>This account has no access to {title}.</>
          )}
        </p>

        {detail && (
          <p className="mt-3 text-center font-mono text-caption text-muted-foreground">{detail}</p>
        )}

        <p className="mt-3 text-center text-meta text-muted-foreground">
          Roles are read at sign-in — once an admin grants access, sign out and back in to pick
          them up.
        </p>

        <a
          className="mt-8 flex h-9 items-center justify-center rounded-card bg-primary px-4 text-row font-medium text-primary-foreground transition-opacity hover:opacity-90"
          href="/auth/logout"
        >
          Sign out
        </a>
      </div>
    </div>
  );
}
