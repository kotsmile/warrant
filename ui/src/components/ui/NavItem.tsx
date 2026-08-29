import type { ReactNode } from "react";

export interface NavItemProps {
  active?: boolean;
  /** Left of the label — a `StatusRing`, a dot, an icon. Sized 16px, always. */
  leading?: ReactNode;
  /** Right of the label, INSIDE the button — chips, counts, version numbers. */
  trailing?: ReactNode;
  /**
   * Right of the button, OUTSIDE it — ci's favourite star.
   *
   * A separate slot because a button inside a button is not markup a browser
   * will keep: the nested control is hoisted out and the row stops working.
   * Anything clickable in its own right goes here.
   */
  aside?: ReactNode;
  onClick?: () => void;
  title?: string;
  children: ReactNode;
}

/**
 * A row in a navigation panel.
 *
 * Every devtool grew its own: ci's projects, billing's workflows, wiki's
 * secrets, plus the odd one-off ("Environment", "Audit log"). They agreed on
 * what they were and disagreed on everything else — 14px against 13, `py-2`
 * against `py-1.5`, `bg-elevated` for active in two of them and `bg-muted` in
 * the third. Three lists that mean the same thing looked like three widgets.
 *
 * The height is the other half of that. At `py-2 text-sm` a row is ~36px, so a
 * sidebar shows a dozen; at `py-1 text-row` it is ~26px and shows eighteen,
 * which for a list whose whole job is "find the one you want" is the feature.
 */
export function NavItem({
  active = false,
  leading,
  trailing,
  aside,
  onClick,
  title,
  children,
}: NavItemProps) {
  return (
    <div
      className={`group flex items-center rounded-lg transition-colors ${
        active ? "bg-elevated" : "hover:bg-muted"
      }`}
    >
      <button
        onClick={onClick}
        title={title}
        aria-current={active ? "page" : undefined}
        className={`flex min-w-0 flex-1 cursor-pointer items-center gap-2 px-2.5 py-1 text-left text-row transition-colors ${
          active ? "font-medium text-foreground" : "text-muted-foreground group-hover:text-foreground"
        }`}
      >
        {leading}
        <span className="min-w-0 flex-1 truncate">{children}</span>
        {trailing}
      </button>
      {aside}
    </div>
  );
}

/**
 * The heading over a run of `NavItem`s — ci's `.ci` group, billing's
 * source file, anything the rows below are grouped by.
 *
 * `mono` is for a heading that is an identifier rather than a word: a file path
 * is not a label to be shouted in small caps, it is a thing you compare
 * character by character.
 */
export function NavGroup({
  label,
  mono = false,
  title,
  children,
}: {
  label: string;
  mono?: boolean;
  title?: string;
  children: ReactNode;
}) {
  return (
    <div className="mb-1.5">
      <div
        title={title ?? label}
        className={`truncate px-2.5 py-1 text-caption text-muted-foreground ${
          // Built as one branch rather than as a base plus an override: two
          // text-transform utilities on one element are resolved by the order
          // Tailwind emits them in, not by the order they are written here.
          mono ? "font-mono" : "font-semibold tracking-wider uppercase"
        }`}
      >
        {label}
      </div>
      {children}
    </div>
  );
}
