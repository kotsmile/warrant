import { useEffect, useState } from "react";

const PREFIX = "devtools-panel-width-";

/**
 * The width of a resizable SidePanel, remembered across reloads.
 *
 * The sibling of `usePanelState`, and persisted for the same reason: a panel
 * somebody widened to read a long value should still be that width tomorrow.
 * Re-dragging it on every reload is the fastest way to make a layout feel
 * hostile.
 *
 * Storage can be unavailable (private mode, a locked-down browser); that is a
 * preference not being saved, never a broken panel, so every access is guarded
 * and a stored value that is not a positive number is ignored rather than
 * trusted.
 */
export function usePanelWidth(key: string, defaultWidth: number): [number, (width: number) => void] {
  const [width, setWidth] = useState<number>(() => {
    try {
      const stored = Number(localStorage.getItem(PREFIX + key));
      if (Number.isFinite(stored) && stored > 0) return stored;
    } catch {
      /* storage unavailable — fall through to the default */
    }
    return defaultWidth;
  });

  useEffect(() => {
    try {
      localStorage.setItem(PREFIX + key, String(width));
    } catch {
      /* storage unavailable — the panel still resizes, it just forgets */
    }
  }, [key, width]);

  return [width, setWidth];
}
