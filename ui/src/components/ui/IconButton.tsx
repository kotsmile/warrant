import type { ReactNode } from "react";

// The icon-only action buttons every devtools console shares. The label the
// glyph replaced is REQUIRED and survives as the tooltip and the accessible
// name — a glyph is a reminder, not an explanation. While a mutation is
// pending the button just disables: "Saving…" is not information, it is a
// state, and the spinner-in-a-button never earned its pixels here.

export type IconButtonTone = "subtle" | "primary" | "danger";

const TONES: Record<IconButtonTone, string> = {
  subtle: "border border-border text-foreground hover:bg-muted",
  primary: "bg-primary text-primary-foreground hover:opacity-90",
  danger: "border border-destructive/50 text-destructive hover:bg-destructive/10",
};

/** SubtleButton-sized square: page-header action bars, toolbars. */
export function IconButton({
  label,
  onClick,
  disabled = false,
  tone = "subtle",
  children,
}: {
  label: string;
  onClick: () => void;
  disabled?: boolean;
  tone?: IconButtonTone;
  children: ReactNode;
}) {
  return (
    <button
      onClick={onClick}
      disabled={disabled}
      title={label}
      aria-label={label}
      className={`cursor-pointer rounded-lg p-1.5 disabled:cursor-not-allowed disabled:opacity-50 ${TONES[tone]}`}
    >
      {children}
    </button>
  );
}

/** The compact sibling that lives at the end of a table row. */
export function RowIconButton({
  label,
  onClick,
  destructive = false,
  children,
}: {
  label: string;
  onClick: () => void;
  destructive?: boolean;
  children: ReactNode;
}) {
  return (
    <button
      onClick={onClick}
      title={label}
      aria-label={label}
      className={`ml-2 cursor-pointer rounded-lg border border-border p-1 hover:bg-muted ${
        destructive ? "text-destructive" : "text-foreground"
      }`}
    >
      {children}
    </button>
  );
}
