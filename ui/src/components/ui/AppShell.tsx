import type { ReactNode } from "react";

import { AccountMenu } from "./AccountMenu";
import { WarrantMark } from "./marks";
import type { AccountBadgeProps } from "./AccountBadge";

/**
 * The window the app draws itself in — two layers, told apart by depth rather
 * than by lines.
 *
 * The BACK layer fills the viewport and carries the mark and the identity; the
 * FRONT layer is the app itself — panel, content, everything — floating on it
 * as one rounded surface with a sliver of the back layer visible all the way
 * around. The gap is what makes it read as two layers: a flush edge is a
 * border, an inset edge is an object lying on top of another.
 *
 * The shell owns the identity, so a panel never has to draw it — see SidePanel,
 * which draws only the panel. An app wraps its root once:
 *
 *   <AppShell account={account}>…the whole UI…</AppShell>
 */
export function AppShell({
  account,
  children,
}: {
  account?: AccountBadgeProps;
  children: ReactNode;
}) {
  return (
    <div className="flex h-full flex-col bg-dock">
      <header className="flex shrink-0 items-center gap-2 px-3 py-2">
        <WarrantMark size={20} title="Warrant" />
        <span className="text-row font-medium text-foreground/80">Warrant</span>
        <div className="ml-auto">{account && <AccountMenu account={account} />}</div>
      </header>
      <div className="min-h-0 flex-1 px-1.5 pb-1.5">
        <div className="flex h-full min-h-0 overflow-hidden rounded-card border border-border bg-background shadow-sm">
          {children}
        </div>
      </div>
    </div>
  );
}
