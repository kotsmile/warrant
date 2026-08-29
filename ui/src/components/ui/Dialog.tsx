import { useEffect, useRef, type ReactNode } from "react";

import { XIcon } from "./icons";

/**
 * A modal over the whole window: a backdrop, one panel, and the three ways out
 * every dialog is expected to have.
 *
 * It exists because two apps had already written the same thing by hand —
 * wiki's `CreateDialog` and billing's `SimulateDialog` open with the identical
 * `fixed inset-0 z-50 … bg-black/40` line — and the copies had already drifted:
 * one closed on a backdrop click and the other did not, neither answered
 * Escape, and neither told a screen reader it was a dialog at all. A third copy
 * was the alternative to this file.
 *
 * What it deliberately does NOT do is own the content. A dialog here is a frame
 * with a title and a close; the form inside is the app's, because what varies
 * between five overlays is entirely the form.
 */
export function Dialog({
  title,
  subtitle,
  onClose,
  children,
  footer,
  size = "md",
}: {
  title: string;
  /** One line under the title — what this dialog is for, when the title cannot say it. */
  subtitle?: ReactNode;
  onClose: () => void;
  children: ReactNode;
  /** The actions row. Separate from the body so every dialog puts them in the same place. */
  footer?: ReactNode;
  size?: "sm" | "md" | "lg";
}) {
  const panel = useRef<HTMLDivElement>(null);

  useEffect(() => {
    // The focus that opened this is usually a row's button in a long list, and
    // scrolling back to it by hand is the cost of closing without this.
    const opener = document.activeElement as HTMLElement | null;
    panel.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("keydown", onKey);
      opener?.focus?.();
    };
  }, [onClose]);

  return (
    // The backdrop closes, and the panel stops the click from reaching it —
    // without that, every click INSIDE the dialog would dismiss it.
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4"
      onClick={onClose}
    >
      <div
        ref={panel}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        onClick={(e) => e.stopPropagation()}
        className={`max-h-full w-full ${WIDTH[size]} overflow-y-auto rounded-card border border-border bg-card p-4 shadow-lg outline-none`}
      >
        <div className="flex items-baseline justify-between gap-3">
          <h2 className="text-sm font-semibold text-foreground">{title}</h2>
          <button
            onClick={onClose}
            aria-label="Close"
            className="shrink-0 cursor-pointer rounded-lg px-1.5 text-muted-foreground transition-colors hover:text-foreground"
          >
            <XIcon size={12} />
          </button>
        </div>
        {subtitle && <p className="mt-1 text-meta text-muted-foreground">{subtitle}</p>}
        <div className="mt-3">{children}</div>
        {footer && <div className="mt-4 flex items-center justify-end gap-2">{footer}</div>}
      </div>
    </div>
  );
}

const WIDTH: Record<"sm" | "md" | "lg", string> = {
  sm: "max-w-md",
  md: "max-w-xl",
  lg: "max-w-3xl",
};
