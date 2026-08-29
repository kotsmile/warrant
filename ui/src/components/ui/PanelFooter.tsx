import type { ReactNode } from "react";

import { AccountBadge, type AccountBadgeProps } from "./AccountBadge";
import { releaseVersion } from "../lib/releaseVersion";
import { ThemeToggle } from "./ThemeToggle";

export interface PanelVersions {
  /** `import.meta.env.VITE_UI_VERSION` — the tag baked into the bundle. */
  ui?: string;
  /** `/api/meta`'s `version` — the tag the backend pod is running. */
  api?: string;
}

export interface PanelFooterProps {
  /** The panel's own rows, above the settings block — billing's Environment,
   *  wiki's Audit log. Whatever this panel is, rather than what every panel
   *  has. */
  children?: ReactNode;
  account?: AccountBadgeProps;
  version?: PanelVersions;
}

/**
 * What sits under every navigation panel, in ONE order.
 *
 * The order is the whole point, and it is: what this tool has, then the
 * appearance switch, then who you are, then what is deployed. Each app used to
 * decide for itself and each decided differently — ci and billing put the
 * account above the theme toggle, wiki put the toggle on the version line —
 * so moving between two tools moved the sign-out button.
 *
 * Deepest last: the theme is a preference of the browser, the account is a
 * property of the session, the version is a property of the deployment. Reading
 * down the footer is reading outwards from the thing you are using.
 *
 * The account only appears here for a panel with NO app dock. A panel that has
 * one draws it at the foot of the dock instead (`DockAccount`) — the session
 * belongs to the platform, and on the dock it survives the panel folding.
 * `SidePanel` decides; nothing here has to know which case it is in.
 */
export function PanelFooter({ children, account, version }: PanelFooterProps) {
  const ui = releaseVersion(version?.ui ?? "");
  const api = releaseVersion(version?.api ?? "");

  return (
    <div className="p-1.5">
      {children}
      <ThemeToggle />
      {account && <AccountBadge {...account} />}
      {version && (
        <div
          className="truncate px-2.5 pb-0.5 text-caption text-muted-foreground"
          // The release numbers are what people say out loud; the commit hashes
          // behind them are a hover away rather than four unreadable words in
          // the corner of a sidebar.
          title={`ui ${version.ui || "?"} · api ${version.api || "?"}`}
        >
          UI {ui} · API {api}
        </div>
      )}
    </div>
  );
}
