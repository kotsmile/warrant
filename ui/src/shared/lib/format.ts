// Timestamps here are absolute, never "3 days ago". Warrant is an audit trail as
// much as a console: "who approved this and when" is a question asked while
// lining a decision up against a commit, a deploy or somebody's account of their
// afternoon, and a relative label cannot be lined up against any of them.
const FORMAT = new Intl.DateTimeFormat(undefined, {
  year: "numeric",
  month: "short",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
});

export function formatTime(iso?: string): string {
  if (!iso) return "—";
  const at = new Date(iso);
  return Number.isNaN(at.getTime()) ? "—" : FORMAT.format(at);
}
