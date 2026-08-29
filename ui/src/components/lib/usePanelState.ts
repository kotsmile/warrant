import { useEffect, useState } from "react";

const PREFIX = "devtools-panel-";

/**
 * Open/closed state for a SidePanel, remembered across reloads.
 *
 * A panel someone folded away should stay folded — re-folding the same three
 * panels on every reload is the fastest way to make a layout feel hostile. The
 * stored preference always wins over `defaultOpen`, which only decides the very
 * first visit (pass a function to look at the viewport width there).
 *
 * Storage can be unavailable (private mode, a locked-down browser); that is a
 * preference not being saved, never a broken panel, so every access is guarded.
 */
export function usePanelState(
  key: string,
  defaultOpen: boolean | (() => boolean) = true,
): [boolean, () => void] {
  const [open, setOpen] = useState<boolean>(() => {
    try {
      const stored = localStorage.getItem(PREFIX + key);
      if (stored !== null) return stored === "1";
    } catch {
      /* storage unavailable — fall through to the default */
    }
    return typeof defaultOpen === "function" ? defaultOpen() : defaultOpen;
  });

  useEffect(() => {
    try {
      localStorage.setItem(PREFIX + key, open ? "1" : "0");
    } catch {
      /* storage unavailable — the panel still works, it just forgets */
    }
  }, [key, open]);

  return [open, () => setOpen((v) => !v)];
}
