import { useEffect, useRef, useState } from "react";

import { AccountBadge, SignOutIcon, type AccountBadgeProps } from "./AccountBadge";
import { Avatar } from "./Avatar";

/**
 * Who you are signed in as, in the shell's header strip.
 *
 * Closed it is one circle, so the strip stays quiet. Open it is the three
 * things there are to do with a session: read the name, read the address,
 * leave. Not a settings menu — anything that is a preference of the browser
 * (the theme) stays in the panel footer, because it is not part of the session
 * and putting it here would make this a menu people have to search.
 */
export function AccountMenu({ account }: { account: AccountBadgeProps }) {
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);

  // A popover that only closes by clicking its own button is a popover left
  // open over the app; both doors out are the ones a menu is expected to have.
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setOpen(false);
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", away);
    document.addEventListener("keydown", key);
    return () => {
      document.removeEventListener("mousedown", away);
      document.removeEventListener("keydown", key);
    };
  }, [open]);

  return (
    <div ref={box} className="relative flex items-center">
      <button
        onClick={() => setOpen(!open)}
        aria-haspopup="menu"
        aria-expanded={open}
        aria-label={`Account — ${account.name}`}
        title={account.name}
        className={`cursor-pointer rounded-full ring-1 transition-colors ${
          open ? "ring-primary" : "ring-border hover:ring-muted-foreground"
        }`}
      >
        <Avatar name={account.name} src={account.avatar} size={26} />
      </button>

      {open && (
        <div
          role="menu"
          className="absolute top-full right-0 z-50 mt-2 w-64 rounded-card border border-border bg-card p-1.5 shadow-lg"
        >
          <AccountBadge
            name={account.name}
            email={account.email}
            avatar={account.avatar}
            note={account.note}
          />
          {account.signOutHref && (
            <a
              href={account.signOutHref}
              role="menuitem"
              // Geometry from ThemeToggle: the rows of a menu and the rows of a
              // panel footer are the same kind of thing and line up as one.
              className="mt-1 flex w-full cursor-pointer items-center gap-2 rounded-lg border-t border-border px-2.5 py-1.5 pt-2 text-left text-row text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            >
              <span className="flex w-4 shrink-0 justify-center">
                <SignOutIcon />
              </span>
              <span>Sign out</span>
            </a>
          )}
        </div>
      )}
    </div>
  );
}
