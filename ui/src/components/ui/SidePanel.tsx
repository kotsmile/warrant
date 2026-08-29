import { useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";

import { PanelFooter, type PanelVersions } from "./PanelFooter";
import { SearchBar } from "./SearchBar";
import { ChevronLeftIcon, ChevronRightIcon } from "./icons";
import type { AccountBadgeProps } from "./AccountBadge";

export interface SidePanelProps {
  /** Which edge the panel sits on — decides the border side and the chevrons. */
  side: "left" | "right";
  open: boolean;
  onToggle: () => void;
  /** Shown in the header, and along the rail while collapsed. */
  title: string;
  /**
   * Width while open: a number of pixels (default 256), or a Tailwind class.
   *
   * A number is what a resizable panel needs — a drag produces pixels, and a
   * class cannot carry them. Passing one does not by itself make the panel
   * resizable; that is onResize. A class also opts the fold animation out:
   * `w-64` cannot be interpolated towards the rail, a number can.
   */
  width?: string | number;
  /**
   * Enables the drag handle on the panel's inner edge and receives the new
   * width in pixels.
   *
   * The state stays the caller's, like `open` — see `usePanelWidth` for the
   * persisted version. Some panels want to remember a width, some want one
   * derived from a layout, and a component that insisted on owning it could
   * not do both.
   */
  onResize?: (width: number) => void;
  /** Bounds for the drag. Defaults are wide enough to be useful, narrow enough
   *  to keep the panel a panel. */
  minWidth?: number;
  maxWidth?: number;
  /** Rendered next to the title while open — a primary action for the panel. */
  actions?: ReactNode;
  /**
   * The filter over what the panel lists. Built in rather than passed as
   * children: all three devtools put a SearchBar at the top of their sidebar,
   * in three different insets, and its padding is panel chrome, not content.
   */
  search?: { value: string; onChange: (v: string) => void; placeholder?: string };
  /** The panel's own footer rows, above the theme/account/version block. */
  footer?: ReactNode;
  /**
   * The signed-in identity, drawn in the footer's shared position. Only for a
   * panel OUTSIDE the shell: inside one the account belongs at the foot of the
   * app dock — pass it to AppShell instead, or the identity is drawn twice.
   */
  account?: AccountBadgeProps;
  /** Draws the deployed versions under it. */
  version?: PanelVersions;
  children: ReactNode;
}

// Collapsed rails stay wide enough to be an easy click target and to fit the
// rotated title; anything narrower reads as a rendering artefact.
const RAIL = 36;

/**
 * A panel that folds away to a rail — and, for the one that is a tool's
 * navigation, the whole left-hand chrome: search, list, footer. (The app dock
 * is not the panel's any more: it belongs to the shell's back layer, drawn by
 * AppShell behind and beside the app window this panel is part of.)
 *
 * The split between this and the app is deliberate and it is not "layout here,
 * content there": everything a devtools sidebar has IN COMMON lives here, so
 * an app supplies only the part that is about its own domain — its rows, its
 * one or two extra footer buttons, its meta. Every app that filled a `footer`
 * prop by hand ended up with a different order in it, which is exactly the
 * class of drift a shared component is for.
 *
 * Collapsed it keeps its title, rotated, rather than becoming an anonymous
 * strip: a tool with three of these (navigation, palette, inspector) is
 * unusable if a folded one gives no clue what unfolds. The dock stays put while
 * it folds, so the way into another tool never disappears.
 *
 * The fold is animated, and that is why both states live in one element rather
 * than in two returns: only a single box can interpolate its width. Each state
 * is an absolutely-positioned layer pinned to the edge the panel sits on and
 * held at its own width, so the shrinking box CLIPS the content instead of
 * reflowing it — a 256px sidebar reflowing through every width down to 36 is
 * the jerk this replaced.
 *
 * State is the caller's — see `usePanelState` for the persisted version. That
 * split is deliberate: some panels want to remember, some are driven by a route
 * or a breakpoint, and a component that insisted on owning it could not do both.
 */
export function SidePanel({
  side,
  open,
  onToggle,
  title,
  width = 256,
  onResize,
  minWidth = 220,
  maxWidth = 760,
  actions,
  search,
  footer,
  account,
  version,
  children,
}: SidePanelProps) {
  const border = side === "left" ? "border-r" : "border-l";
  // The chevron always points the way the panel will move.
  const glyph =
    open === (side === "left") ? <ChevronLeftIcon size={12} /> : <ChevronRightIcon size={12} />;
  // Both layers hang off the edge the panel is anchored to, so the one that is
  // visible never moves while the box around it resizes.
  const edge = side === "left" ? "left-0" : "right-0";
  const px = typeof width === "number" ? width : undefined;
  const hasFooter = Boolean(footer || account || version);

  // A drag is a stream of deltas against where it started, not a stream of
  // absolute positions: the pointer is on the handle, the width is the panel's,
  // and the two differ by however far into the handle the press landed.
  const [dragging, setDragging] = useState(false);
  const body = useRef<HTMLDivElement>(null);

  const startResize = (e: ReactPointerEvent) => {
    if (!onResize || !body.current) return;
    e.preventDefault();
    const startX = e.clientX;
    const startWidth = body.current.getBoundingClientRect().width;
    setDragging(true);

    const move = (ev: PointerEvent) => {
      // A right-hand panel grows when the pointer moves LEFT.
      const delta = side === "right" ? startX - ev.clientX : ev.clientX - startX;
      onResize(Math.min(maxWidth, Math.max(minWidth, Math.round(startWidth + delta))));
    };
    const stop = () => {
      setDragging(false);
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", stop);
      window.removeEventListener("pointercancel", stop);
    };
    // On the window, not the handle: a fast drag outruns a 4px target, and
    // losing the pointer mid-resize would strand the panel at whatever width it
    // happened to reach.
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", stop);
    window.addEventListener("pointercancel", stop);
  };

  const toggle = (
    <button
      onClick={onToggle}
      aria-label={open ? `Hide ${title}` : `Show ${title}`}
      aria-expanded={open}
      className="cursor-pointer rounded-lg px-1.5 py-0.5 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
    >
      {glyph}
    </button>
  );

  return (
    <aside
      style={px ? { width: open ? px : RAIL } : undefined}
      className={`flex shrink-0 ${border} border-border bg-card ${
        // Never during a drag: the width is already following the pointer, and
        // easing it too turns a resize into a rubber band.
        px && !dragging ? "transition-[width] duration-300 ease-out" : ""
      } ${dragging ? "select-none" : ""}`}
    >
      <div
        ref={body}
        className={`relative min-w-0 overflow-hidden ${
          px ? "flex-1" : open ? width : "w-9"
        }`}
      >
        {onResize && (
          <div
            onPointerDown={startResize}
            role="separator"
            aria-orientation="vertical"
            aria-label={`Resize ${title}`}
            // Wider than the line it draws: a 1px target is a target you miss.
            className={`absolute inset-y-0 z-10 w-1.5 transition-colors hover:bg-primary/40 ${
              side === "right" ? "left-0 -translate-x-1/2" : "right-0 translate-x-1/2"
            } ${open ? "cursor-col-resize" : "pointer-events-none"} ${dragging ? "bg-primary/60" : ""}`}
          />
        )}

        {/* The rail. Kept mounted so the cross-fade has something to fade to —
            and `inert` because a layer faded to nothing must also be gone from
            the tab order and the accessibility tree, which opacity alone is not.

            No app tile on it any more: with a dock beside it, the current tool
            is already named, highlighted, one column to the left. */}
        <div
          inert={open}
          className={`absolute inset-y-0 ${edge} flex w-9 flex-col items-center gap-2 py-2 transition-opacity duration-200 ${
            open ? "opacity-0" : "opacity-100 delay-100"
          }`}
        >
          <button
            onClick={onToggle}
            aria-label={`Show ${title}`}
            aria-expanded={false}
            className="cursor-pointer rounded-lg px-1.5 py-1 text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
          >
            {glyph}
          </button>
          <button
            onClick={onToggle}
            tabIndex={-1}
            className="cursor-pointer select-none text-meta tracking-wide text-muted-foreground uppercase transition-colors hover:text-foreground [writing-mode:vertical-rl]"
          >
            {title}
          </button>
        </div>

        <div
          inert={!open}
          style={px ? { width: px } : undefined}
          className={`absolute inset-y-0 ${edge} flex flex-col transition-opacity duration-200 ${
            px ? "" : width
          } ${open ? "opacity-100 delay-100" : "opacity-0"}`}
        >
          <div className="flex items-center gap-2 border-b border-border px-2.5 py-1.5">
            {side === "right" && toggle}
            <span className="min-w-0 flex-1 truncate text-meta font-semibold tracking-wide text-muted-foreground uppercase">
              {title}
            </span>
            {actions}
            {side === "left" && toggle}
          </div>

          {search && (
            <div className="px-2 py-2">
              <SearchBar
                value={search.value}
                onChange={search.onChange}
                placeholder={search.placeholder}
              />
            </div>
          )}

          <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>

          {hasFooter && (
            <div className="border-t border-border">
              <PanelFooter account={account} version={version}>
                {footer}
              </PanelFooter>
            </div>
          )}
        </div>
      </div>
    </aside>
  );
}
