import { useEffect, useState } from "react";

import { AppMark } from "./AppMark";

/**
 * What `GET /auth/options` answers: which doors this deployment actually has.
 * Never anything secret — it says a password form exists, not what opens it.
 */
export interface AuthOptions {
  sso: boolean;
  admin: boolean;
  admin_user?: string;
}

/**
 * Where to go once signed in. Only a same-site path is honoured: `//evil.example`
 * is a URL a browser reads as another origin, and a login page that forwards to
 * one is an open redirect with a trustworthy address bar.
 */
function returnPath(): string {
  const raw = new URLSearchParams(window.location.search).get("return") ?? "/";
  return raw.startsWith("/") && !raw.startsWith("//") ? raw : "/";
}

/**
 * The sign-in page every devtool shows.
 *
 * It exists because there are two doors now. Until 2026-08-11 an unauthenticated
 * browser was redirected straight into Keycloak, which is the right thing when
 * Keycloak is the only way in and the wrong thing the moment there is a second —
 * a bounce nobody can interrupt can never offer the other door, and the other
 * door is the one that matters on the day Keycloak is what is broken.
 *
 * So it is one component in the shared library rather than three pages: the
 * order of the doors, the wording of a refusal and the handling of a lockout are
 * the same decision in all three tools, and three copies of it would answer
 * differently within a month.
 */
export function SignIn({ title }: { title: string }) {
  const [options, setOptions] = useState<AuthOptions | undefined>();
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    fetch("/auth/options", { headers: { Accept: "application/json" } })
      .then((res) => (res.ok ? (res.json() as Promise<AuthOptions>) : { sso: true, admin: false }))
      // A backend that cannot be reached still gets the SSO button: it is a link,
      // and the alternative is a page offering nothing at all.
      .catch(() => ({ sso: true, admin: false }))
      .then(setOptions);
  }, []);

  const signInAsAdmin = async (event: React.FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      const res = await fetch("/auth/admin", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ user: options?.admin_user ?? "admin", password }),
      });
      if (res.status === 204) {
        window.location.href = returnPath();
        return;
      }
      const body = (await res.json().catch(() => ({}))) as { error?: string; retry_after?: number };
      setError(
        res.status === 429
          ? `Too many attempts — try again in ${body.retry_after ?? 60}s.`
          : (body.error ?? "Sign-in failed."),
      );
    } catch {
      setError("Could not reach the server.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex h-full items-center justify-center bg-background px-6">
      <div className="w-full max-w-sm rounded-card border border-border bg-card p-8 shadow-sm">
        <div className="flex flex-col items-center gap-3">
          <AppMark size={56} />
          <h1 className="text-base font-medium text-foreground">{title}</h1>
        </div>

        {options === undefined ? (
          <p className="mt-8 text-center text-meta text-muted-foreground">Loading…</p>
        ) : (
          <>
            {options.sso && (
              <a
                className="mt-8 flex h-9 items-center justify-center rounded-card bg-primary px-4 text-row font-medium text-primary-foreground transition-opacity hover:opacity-90"
                href={`/auth/login?return=${encodeURIComponent(returnPath())}`}
              >
                Sign in with SSO
              </a>
            )}

            {options.admin && (
              <>
                <div className="my-6 flex items-center gap-3">
                  <span className="h-px flex-1 bg-border" />
                  <span className="text-caption uppercase tracking-wide text-muted-foreground">
                    or username/password
                  </span>
                  <span className="h-px flex-1 bg-border" />
                </div>

                <form className="flex flex-col gap-3" onSubmit={signInAsAdmin}>
                  <input
                    autoComplete="username"
                    className="h-9 rounded-card border border-border bg-background px-3 text-row text-muted-foreground"
                    disabled
                    name="username"
                    readOnly
                    value={options.admin_user ?? "admin"}
                  />
                  <input
                    autoComplete="current-password"
                    autoFocus
                    className="h-9 rounded-card border border-border bg-background px-3 text-row text-foreground outline-none focus:border-primary"
                    name="password"
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder="Password"
                    type="password"
                    value={password}
                  />
                  <button
                    className="h-9 rounded-card border border-border text-row font-medium text-foreground transition-colors hover:bg-muted disabled:opacity-50"
                    disabled={busy || password === ""}
                    type="submit"
                  >
                    {busy ? "Signing in…" : "Sign in"}
                  </button>
                </form>
              </>
            )}

            {!options.sso && !options.admin && (
              <p className="mt-8 text-center text-meta text-muted-foreground">
                This deployment has no sign-in configured — every request is already authorised.
              </p>
            )}

            {error !== "" && <p className="mt-4 text-center text-meta text-destructive">{error}</p>}
          </>
        )}
      </div>
    </div>
  );
}
