import type { ReactElement, ReactNode } from "react";

/**
 * The frame every app tile shares.
 *
 * The icon language is the one `AppMark` enforces: a 64×64 rounded square
 * (rx 14) with the mark knocked out in white on a brand gradient. Only the
 * gradient and what is knocked out of it are decided per app — which is what
 * keeps ten tiles reading as one set in a narrow dock.
 *
 * The tiles are components rather than files because the dock draws TEN, most
 * of which belong to services with no bundle here at all; an `<img src>` can
 * only ever show the app's own. Each SPA's `public/<app>.svg` stays as the
 * FAVICON — a static file a browser can fetch — and is the same drawing; keep
 * the two in step when a mark changes.
 */
export interface TileProps {
  size: number;
  className?: string;
  title: string;
}

/** What every tile in `APPS` is: one drawing, one frame, no other knobs. */
export type MarkComponent = (props: TileProps) => ReactElement;

interface FrameProps extends TileProps {
  id: string;
  from: string;
  via: string;
  to: string;
  children: ReactNode;
}

export function Frame({ id, from, via, to, size, className, title, children }: FrameProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 64 64"
      fill="none"
      role="img"
      aria-label={title}
      className={className}
    >
      <title>{title}</title>
      <defs>
        <linearGradient id={id} x1="0" y1="0" x2="64" y2="64" gradientUnits="userSpaceOnUse">
          <stop stopColor={from} />
          <stop offset="0.55" stopColor={via} />
          <stop offset="1" stopColor={to} />
        </linearGradient>
      </defs>
      <rect width="64" height="64" rx="14" fill={`url(#${id})`} />
      {children}
    </svg>
  );
}
