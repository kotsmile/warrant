import type { ReactNode } from "react";

// The action glyphs. An icon-only button MUST carry the action as text too —
// title + aria-label — because a glyph is a reminder, not an explanation;
// the app-side icon-button primitives take a `label` for exactly that.
// 16×16 grid, stroked in currentColor so the button's text color is the
// icon's color, hover states included.

export interface IconProps {
  size?: number;
  className?: string;
}

function Svg({ size = 14, className, children }: IconProps & { children: ReactNode }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      className={className}
    >
      {children}
    </svg>
  );
}

export function PlayIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M5.5 3.5 L12.5 8 L5.5 12.5 Z" />
    </Svg>
  );
}

export function PauseIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M6 3.5v9M10 3.5v9" />
    </Svg>
  );
}

export function StopIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <rect x="4" y="4" width="8" height="8" rx="1" />
    </Svg>
  );
}

export function CopyIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <rect x="5.5" y="5.5" width="8" height="8" rx="1.5" />
      <path d="M10.5 3.5V3a1.5 1.5 0 0 0-1.5-1.5H3.5A1.5 1.5 0 0 0 2 3v5.5A1.5 1.5 0 0 0 3.5 10H4" />
    </Svg>
  );
}

export function TrashIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M2.5 4.5h11" />
      <path d="M5.5 4.5V3.5a1.5 1.5 0 0 1 1.5-1.5h2a1.5 1.5 0 0 1 1.5 1.5v1" />
      <path d="M4.5 4.5l.5 8a1.5 1.5 0 0 0 1.5 1.5h3a1.5 1.5 0 0 0 1.5-1.5l.5-8" />
    </Svg>
  );
}

export function ArchiveIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <rect x="2" y="3" width="12" height="3.5" rx="1" />
      <path d="M3.5 6.5v5A1.5 1.5 0 0 0 5 13h6a1.5 1.5 0 0 0 1.5-1.5v-5" />
      <path d="M6.5 9.25h3" />
    </Svg>
  );
}

export function UnarchiveIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <rect x="2" y="3" width="12" height="3.5" rx="1" />
      <path d="M3.5 6.5v5A1.5 1.5 0 0 0 5 13h6a1.5 1.5 0 0 0 1.5-1.5v-5" />
      <path d="M8 11.75v-3.5M6.5 9.5 8 8l1.5 1.5" />
    </Svg>
  );
}

export function DownloadIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M8 2.5V10M4.5 7 8 10.5 11.5 7" />
      <path d="M3 13.5h10" />
    </Svg>
  );
}

export function PencilIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M9.5 3.5l3 3L6.5 12.5H3.5v-3Z" />
    </Svg>
  );
}

export function RetryIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M13.5 8A5.5 5.5 0 1 1 8 2.5c1.53 0 3 .6 4.1 1.65L13.5 5.5" />
      <path d="M13.5 2v3.5H10" />
    </Svg>
  );
}

export function SunIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <circle cx="8" cy="8" r="2.75" />
      <path d="M8 1.5v1.75M8 12.75v1.75M1.5 8h1.75M12.75 8h1.75M3.4 3.4l1.24 1.24M11.36 11.36l1.24 1.24M12.6 3.4l-1.24 1.24M4.64 11.36 3.4 12.6" />
    </Svg>
  );
}

export function MoonIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M13 9.6A5.6 5.6 0 1 1 6.4 3a4.4 4.4 0 0 0 6.6 6.6Z" />
    </Svg>
  );
}

export function PlusIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M8 3v10M3 8h10" />
    </Svg>
  );
}

export function XIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="m4 4 8 8M12 4l-8 8" />
    </Svg>
  );
}

export function CheckIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="m3 8.5 3.5 3.5L13 4.5" />
    </Svg>
  );
}

export function SendIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M13.5 2.5 7 9" />
      <path d="M13.5 2.5 9 13.5 7 9 2.5 7Z" />
    </Svg>
  );
}

export function FlaskIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M6 2h4" />
      <path d="M6.5 2.5v4.2L3 12.6a1.4 1.4 0 0 0 1.2 2.1h7.6a1.4 1.4 0 0 0 1.2-2.1L9.5 6.7V2.5" />
      <path d="M4.6 10.5h6.8" />
    </Svg>
  );
}

// Two chasing arrows — sync/refresh. RetryIcon (one arrow) stays the glyph
// for re-running something that failed.
export function SyncIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M2.5 8a5.5 5.5 0 0 1 9.5-3.8L13.5 5.5" />
      <path d="M13.5 2v3.5H10" />
      <path d="M13.5 8a5.5 5.5 0 0 1-9.5 3.8L2.5 10.5" />
      <path d="M2.5 14v-3.5H6" />
    </Svg>
  );
}

export function ZapIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M8.7 1.5 3 9.3h4.2l-.9 5.2L13 6.7H8.8Z" />
    </Svg>
  );
}

// A pencil over a sheet — mail's "compose", distinct from the bare PencilIcon
// that means "edit what is already here".
export function ComposeIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M8 2.5H4A1.5 1.5 0 0 0 2.5 4v8A1.5 1.5 0 0 0 4 13.5h8a1.5 1.5 0 0 0 1.5-1.5V8" />
      <path d="M11.6 2.2a1.55 1.55 0 0 1 2.2 2.2L8.5 9.7 6 10.2l.5-2.5Z" />
    </Svg>
  );
}

export function StarIcon({ filled = false, ...props }: IconProps & { filled?: boolean }) {
  return (
    <Svg {...props}>
      <path
        d="M8 1.8l1.95 3.95 4.35.65-3.15 3.05.75 4.35L8 11.75 4.1 13.8l.75-4.35L1.7 6.4l4.35-.65Z"
        fill={filled ? "currentColor" : "none"}
      />
    </Svg>
  );
}

export function LinkIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M6.5 9.5a3 3 0 0 0 4.2.3l2-2a3 3 0 0 0-4.2-4.2l-1 1" />
      <path d="M9.5 6.5a3 3 0 0 0-4.2-.3l-2 2a3 3 0 0 0 4.2 4.2l1-1" />
    </Svg>
  );
}

export function ListIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="M6 4h7M6 8h7M6 12h7" />
      <path d="M3 4h.01M3 8h.01M3 12h.01" />
    </Svg>
  );
}

export function ChevronDownIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="m4 6.5 4 4 4-4" />
    </Svg>
  );
}

export function ChevronRightIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="m6.5 4 4 4-4 4" />
    </Svg>
  );
}

export function ChevronLeftIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <path d="m9.5 4-4 4 4 4" />
    </Svg>
  );
}

export function SearchIcon(props: IconProps) {
  return (
    <Svg {...props}>
      <circle cx="7" cy="7" r="4.5" />
      <path d="m13.5 13.5-3.3-3.3" />
    </Svg>
  );
}
