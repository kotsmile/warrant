import { WarrantMark } from "./marks";

// The corner radius the tile is drawn with (rx 14 of 64). A percentage, not a
// rem: the ring has to follow the SVG's own corners at every size the mark is
// rendered at, and a fixed radius only matches at one of them.
const RADIUS = "rounded-[22%]";

/**
 * The app's tile: a 64×64 rounded square with the mark knocked out of a brand
 * gradient. This component is what keeps the frame identical wherever the tile
 * is drawn; the drawing itself is in marks.tsx, and `public/warrant.svg` is the
 * same drawing as a static file for the favicon — keep the two in step.
 */
export function AppMark({ size = 22, className = "" }: { size?: number; className?: string }) {
  return (
    <WarrantMark
      size={size}
      title="Warrant"
      className={`shrink-0 ${RADIUS} shadow-sm ring-1 ring-black/10 dark:ring-white/10 ${className}`}
    />
  );
}
