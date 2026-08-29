import type { ReactNode } from "react";

import { Avatar } from "./Avatar";

export interface AccountBadgeProps {
  /** Display name — the realm's full name, or the handle when it has none. */
  name: string;
  /** The realm's address. Absent for a session whose realm entry carries none. */
  email?: string;
  /**
   * The avatar URL — the realm's `picture` attribute (Account Console, seeded
   * from Google). Absent, the badge draws initials.
   */
  avatar?: string;
  /**
   * A short qualifier on the name line — billing's `read-only`. It is a slot
   * rather than a string so the app owns the colour: what a role means is the
   * app's vocabulary, not this component's.
   */
  note?: ReactNode;
  /**
   * Where "sign out" goes — the backend's `/auth/logout`. An href rather than a
   * handler because logout IS a navigation: the server clears the cookie, ends
   * the Keycloak session and redirects, none of which an XHR can follow.
   * Absent, no button is drawn.
   */
  signOutHref?: string;
}

/**
 * Who you are signed in as: avatar, name, address.
 *
 * Shared because both devtools sit behind the same Keycloak session and answer
 * the same three fields from `/api/meta` — drawing them twice invites two
 * layouts for one identity, which reads as two accounts.
 *
 * The avatar is the realm's `picture` attribute, with initials as the fallback
 * — never Gravatar, which would leak the address to a third party for a badge.
 */
export function AccountBadge({ name, email, avatar, note, signOutHref }: AccountBadgeProps) {
  return (
    <div className="flex items-center gap-2 px-2.5 py-1.5">
      <Avatar name={name} src={avatar} size={24} />
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-baseline gap-1">
          <span className="truncate text-row font-medium text-foreground" title={name}>
            {name}
          </span>
          {note && <span className="shrink-0 text-caption">{note}</span>}
        </div>
        {email && (
          <div className="truncate text-caption text-muted-foreground" title={email}>
            {email}
          </div>
        )}
      </div>
      {signOutHref && (
        <a
          href={signOutHref}
          title="Sign out"
          className="shrink-0 rounded-lg p-1.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
        >
          <SignOutIcon />
        </a>
      )}
    </div>
  );
}

/** The door-with-an-arrow. Exported because the dock's account menu says the
 *  same thing in a different shape, and two drawings of one action is one too
 *  many. */
export function SignOutIcon() {
  return (
    <svg
      width="14"
      height="14"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4" />
      <polyline points="16 17 21 12 16 7" />
      <line x1="21" y1="12" x2="9" y2="12" />
    </svg>
  );
}
