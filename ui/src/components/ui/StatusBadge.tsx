// Status is the CI/release pipeline status vocabulary shared across devtools
// UIs. Domain payloads (e.g. ci's api/types) re-export this so the badge and
// the wire type never drift.
export type Status =
  | "finished"
  | "failed"
  | "cancelled"
  | "skipped"
  | "in_progress"
  | "none"
  | "never_built";

interface Meta {
  label: string;
  dot: string; // tailwind bg-* for the status dot
  text: string; // tailwind text-* for the label
  pulse?: boolean;
}

const META: Record<Status, Meta> = {
  finished: { label: "finished", dot: "bg-success", text: "text-success" },
  failed: { label: "failed", dot: "bg-destructive", text: "text-destructive" },
  cancelled: { label: "cancelled", dot: "bg-muted-foreground", text: "text-muted-foreground" },
  skipped: { label: "skipped", dot: "bg-muted-foreground", text: "text-muted-foreground" },
  in_progress: { label: "in progress", dot: "bg-accent", text: "text-accent-light", pulse: true },
  none: { label: "no pipeline", dot: "bg-muted-foreground", text: "text-muted-foreground" },
  // An aged "no pipeline": the tag is past the window in which one could still
  // appear (e.g. a bulk tag push past GitLab's 4-pipelines-per-push limit).
  // Struck through so a dead release cannot read as one about to start.
  never_built: {
    label: "never built",
    dot: "bg-muted-foreground",
    text: "text-muted-foreground line-through",
  },
};

// `paused` (in-progress blocked on a manual gate) overrides the plain blue
// "in progress" with a yellow "awaiting approval", matching the ring — otherwise
// a release waiting on manual approval reads as actively running.
//
// `label` renames the state without inventing a second badge for it. The
// vocabulary above is the pipeline's, and a tool whose states MEAN the same
// things under other names — warrant's approved / rejected requests — should
// borrow the colours rather than grow its own green tick beside this one. It
// overrides the text and nothing else: a caller that recolours as well is
// describing a different state and wants a `Status`.
export function StatusBadge({
  status,
  paused,
  label: override,
}: {
  status: Status;
  paused?: boolean;
  label?: string;
}) {
  const m = META[status];
  const dot = paused ? "bg-warning" : m.dot;
  const text = paused ? "text-warning" : m.text;
  const label = override ?? (paused ? "awaiting approval" : m.label);
  const pulse = status === "in_progress";
  return (
    <span className="inline-flex items-center gap-1.5 text-meta font-medium">
      <span className={`h-2 w-2 rounded-full ${dot} ${pulse ? "animate-pulse" : ""}`} />
      <span className={text}>{label}</span>
    </span>
  );
}

// Ring literals — kept as full class strings so Tailwind's static scanner emits
// them (dynamically built `bg-${x}` names are never generated). `dot` is the
// solid centre; `halo` is the same colour at low opacity for the outer circle.
const RING: Record<Status, { dot: string; halo: string }> = {
  finished: { dot: "bg-success", halo: "bg-success/25" },
  failed: { dot: "bg-destructive", halo: "bg-destructive/25" },
  cancelled: { dot: "bg-muted-foreground", halo: "bg-muted-foreground/25" },
  skipped: { dot: "bg-muted-foreground", halo: "bg-muted-foreground/25" },
  in_progress: { dot: "bg-accent", halo: "bg-accent/25" },
  none: { dot: "bg-muted-foreground", halo: "bg-muted-foreground/25" },
  never_built: { dot: "bg-muted-foreground", halo: "bg-muted-foreground/25" },
};
const RING_PAUSED = { dot: "bg-warning", halo: "bg-warning/25" };

// StatusRing is the round status marker: a solid dot inside a same-colour halo.
// `paused` (in-progress blocked on a manual gate) recolours to yellow; an
// in-progress release blinks to read as live, unless `blink` is disabled (e.g.
// the dense sidebar list, where a pulsing dot per project reads as flicker).
export function StatusRing({
  status,
  paused,
  blink = true,
}: {
  status: Status;
  paused?: boolean;
  blink?: boolean;
}) {
  const r = paused ? RING_PAUSED : RING[status];
  const pulse = blink && status === "in_progress";
  return (
    <span
      className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-full ${r.halo} ${
        pulse ? "animate-pulse" : ""
      }`}
    >
      <span className={`h-2 w-2 rounded-full ${r.dot}`} />
    </span>
  );
}
