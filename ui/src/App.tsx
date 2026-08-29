import { AppShell, NoAccess } from "@/components";
import { useEffect, useState } from "react";

import { useMeta } from "@/features/queries";
import { setRootGroup } from "@/shared/lib/access";
import { setAccountDomain } from "@/shared/lib/request";
import { ApiError } from "@/shared/api/client";
import { parseRoute, routePath, type Route } from "@/shared/lib/route";
import { Audit } from "@/widgets/Audit";
import { NewRequest } from "@/widgets/NewRequest";
import { Profile } from "@/widgets/Profile";
import { RequestView } from "@/widgets/RequestView";
import { Requests } from "@/widgets/Requests";
import { Search } from "@/widgets/Search";
import { Sidebar } from "@/widgets/Sidebar";
import { Tree } from "@/widgets/Tree";

// What this caller may decide, for the account badge — the answer to "why is
// there no Approve button on my screen" before anybody has to ask it.
function roleNote(groups: string[]): string {
  return groups.length > 0 ? `admin of ${groups.join(", ")}` : "read";
}

/**
 * The router. Every screen has an address somebody can paste: `/u/<nickname>`
 * is a person's access, `/requests/<id>` is one decision, `/search` is the role
 * catalogue. Nothing that matters lives in component state alone.
 */
export function App() {
  const meta = useMeta();

  // The realm's two organisation-wide facts come from the server, not from a
  // constant compiled into this bundle: one deployment's root group and mail
  // domain are not another's. Applied before anything renders a selector.
  if (meta.data) {
    setRootGroup(meta.data.rootGroup);
    setAccountDomain(meta.data.mailDomain);
  }
  const [route, setRoute] = useState<Route>(() =>
    parseRoute(window.location.pathname, window.location.search),
  );

  useEffect(() => {
    const onPop = () => setRoute(parseRoute(window.location.pathname, window.location.search));
    window.addEventListener("popstate", onPop);
    return () => window.removeEventListener("popstate", onPop);
  }, []);

  // One address per screen. `/groups?...` is read as the tree (the forms moved
  // onto it), and this is what turns that reading into a real redirect: the
  // canonical path replaces the one that was opened, so an old link out of a
  // chat lands on `/tree?...` with its prefill and can be copied again from
  // there. It is a no-op on every address that is already canonical.
  const canonical = routePath(route);
  useEffect(() => {
    if (canonical !== window.location.pathname + window.location.search) {
      window.history.replaceState({}, "", canonical);
    }
  }, [canonical]);

  const go = (next: Route) => {
    setRoute(next);
    window.history.pushState({}, "", routePath(next));
  };

  // Filling a field is not a navigation: the address keeps up so the link can
  // be copied, and the back button still leaves the form rather than undoing
  // it a keystroke at a time.
  const replace = (next: Route) => {
    setRoute(next);
    window.history.replaceState({}, "", routePath(next));
  };

  const openUser = (username: string) => go({ view: "user", username });
  const openRequest = (id: string) => go({ view: "request", id });

  // Signed in but holding no warrant role: every /api answer is a 403, so the
  // app cannot render — what the person needs is the door out (see NoAccess).
  if (meta.error instanceof ApiError && meta.error.status === 403) {
    return <NoAccess title="Warrant" detail={meta.error.message} />;
  }

  return (
    <AppShell
      account={
        meta.data && {
          name: meta.data.name,
          email: meta.data.email,
          avatar: meta.data.picture,
          signOutHref: "/auth/logout",
          note: meta.data.canApproveSystem ? (
            <span className="text-warning">system admin</span>
          ) : (
            <span className="text-muted-foreground">{roleNote(meta.data.canApproveGroups)}</span>
          ),
        }
      }
    >
      <Sidebar route={route} go={go} />

      <main className="flex min-w-0 flex-1 flex-col overflow-hidden">
        {route.view === "me" && (
          <Profile
            key={meta.data?.user}
            username={meta.data?.user ?? ""}
            self
            onRequest={openRequest}
          />
        )}

        {route.view === "user" && (
          <Profile
            key={route.username}
            username={route.username}
            self={route.username === meta.data?.user}
            onRequest={openRequest}
          />
        )}

        {route.view === "search" && (
          <Search
            filters={route.filters}
            onFilters={(filters) => replace({ view: "search", filters })}
            onRequest={(pattern, subject) => go({ view: "new", pattern, subject })}
            onUser={openUser}
          />
        )}

        {route.view === "tree" && (
          <Tree
            action={route.action}
            group={route.group ?? ""}
            user={route.user ?? ""}
            // Opening a form is a NAVIGATION — it is what a link does — so Back
            // undoes the opening. Closing replaces, so Back after a dismissal
            // leaves the screen instead of reopening what was just dismissed.
            onOpen={(action, prefill) => go({ view: "tree", action, ...prefill })}
            onEdit={(action, prefill) => replace({ view: "tree", action, ...prefill })}
            onClose={() => replace({ view: "tree" })}
            onCreated={openRequest}
            onUser={openUser}
          />
        )}
        {route.view === "requests" && <Requests onOpen={openRequest} />}
        {route.view === "request" && <RequestView key={route.id} id={route.id} onUser={openUser} />}
        {route.view === "new" && (
          <NewRequest
            pattern={route.pattern}
            subject={route.subject ?? ""}
            onChange={(pattern, subject) => replace({ view: "new", pattern, subject })}
            onCreated={openRequest}
          />
        )}
        {route.view === "audit" && <Audit />}
      </main>
    </AppShell>
  );
}
