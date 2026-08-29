import { Chip, NavGroup, NavItem, PlusIcon, SidePanel, usePanelState } from "@/components";
import { useState } from "react";

import { useMeta, useRequests } from "@/features/queries";
import { approval } from "@/shared/lib/approval";
import { requestSummary } from "@/shared/lib/request";
import type { Route } from "@/shared/lib/route";

/**
 * The navigation, and under it the working set: every request still waiting on
 * a decision, with the ones waiting on YOU marked.
 *
 * A pending request is the only thing in warrant that is anybody's to-do, so it
 * is what the panel lists — a second copy of the group tree here would just be
 * the Groups page in a narrower column.
 */
export function Sidebar({
  route,
  go,
}: {
  route: Route;
  go: (route: Route) => void;
}) {
  const [open, toggle] = usePanelState("warrant-nav");
  const [filter, setFilter] = useState("");
  const meta = useMeta();
  const pending = useRequests({ status: "pending" });

  const needle = filter.trim().toLowerCase();
  const rows = (pending.data ?? []).filter((request) => {
    if (!needle) return true;
    return (
      requestSummary(request).toLowerCase().includes(needle) ||
      request.author.toLowerCase().includes(needle)
    );
  });
  const mine = rows.filter((request) => approval(request).allowed);

  return (
    <SidePanel
      side="left"
      open={open}
      onToggle={toggle}
      title="warrant"
      search={{ value: filter, onChange: setFilter, placeholder: "Filter open requests…" }}
      actions={
        <button
          onClick={() => go({ view: "new", pattern: {} })}
          title="New request"
          className="cursor-pointer rounded-lg px-1.5 py-0.5 text-row text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
        >
          <PlusIcon size={12} />
        </button>
      }
      footer={
        <NavItem active={route.view === "audit"} onClick={() => go({ view: "audit" })}>
          Audit
        </NavItem>
      }
      version={
        meta.data ? { ui: import.meta.env.VITE_UI_VERSION, api: meta.data.version } : undefined
      }
    >
      <div className="px-1.5 pb-2">
        <NavGroup label="access">
          <NavItem active={route.view === "me"} onClick={() => go({ view: "me" })}>
            Me
          </NavItem>
          <NavItem
            active={route.view === "search"}
            onClick={() => go({ view: "search", filters: {} })}
          >
            Accesses
          </NavItem>
          <NavItem active={route.view === "tree"} onClick={() => go({ view: "tree" })}>
            Tree
          </NavItem>
          <NavItem
            active={route.view === "requests"}
            onClick={() => go({ view: "requests" })}
            trailing={
              mine.length > 0 ? (
                <Chip tone="warning" title="Waiting on your decision">
                  {mine.length}
                </Chip>
              ) : undefined
            }
          >
            Requests
          </NavItem>
        </NavGroup>

        <NavGroup label="open">
          {pending.isLoading && (
            <p className="px-2.5 py-1 text-row text-muted-foreground">Loading…</p>
          )}
          {!pending.isLoading && rows.length === 0 && (
            <p className="px-2.5 py-1 text-row text-muted-foreground">
              {(pending.data ?? []).length === 0
                ? "Nothing is waiting on a decision."
                : "Nothing matches that filter."}
            </p>
          )}
          {rows.map((request) => (
            <NavItem
              key={request.id}
              active={route.view === "request" && route.id === request.id}
              onClick={() => go({ view: "request", id: request.id })}
              title={`${requestSummary(request)} — author ${request.author}`}
              trailing={
                approval(request).allowed ? (
                  <Chip tone="warning" title="You may decide this one">
                    you
                  </Chip>
                ) : undefined
              }
            >
              {requestSummary(request)}
            </NavItem>
          ))}
        </NavGroup>
      </div>
    </SidePanel>
  );
}
