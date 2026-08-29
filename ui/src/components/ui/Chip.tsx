import type { ReactNode } from "react";

export type ChipTone = "muted" | "success" | "warning" | "plain";

const TONE: Record<ChipTone, string> = {
  muted: "bg-elevated text-muted-foreground",
  success: "bg-success/15 font-semibold text-success",
  warning: "bg-warning/15 font-semibold text-warning",
  // No chip at all, just the text — a value that is always there and never
  // remarkable (ci's current release number) should not carry a box.
  plain: "text-muted-foreground",
};

/**
 * The small qualifier on the end of a row: a platform id, a release number, a
 * delegated-key count.
 *
 * One component because there were four, each spelling its own `text-[10px]`,
 * differing in whether they were pills or boxes and in which of `bg-elevated` /
 * `bg-success/15` / nothing they used for the same meaning.
 *
 * `mono` for anything you would read character by character — a version, an id,
 * a platform name. Prose ("2 keys") stays in the UI font.
 */
export function Chip({
  tone = "muted",
  mono = false,
  title,
  children,
}: {
  tone?: ChipTone;
  mono?: boolean;
  title?: string;
  children: ReactNode;
}) {
  return (
    <span
      title={title}
      className={`shrink-0 rounded-full px-1.5 text-caption ${mono ? "font-mono" : ""} ${TONE[tone]}`}
    >
      {children}
    </span>
  );
}
