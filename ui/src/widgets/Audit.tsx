import { useAudit } from "@/features/queries";
import { Note, Page } from "@/shared/ui/Page";
import { formatTime } from "@/shared/lib/format";
import { actionLabel } from "@/shared/lib/request";
import { CopyCode } from "@/widgets/Identifier";

// How loudly each action reads. A grant is the line worth finding on this
// screen — it is the one that widened somebody's access — so it is coloured
// rather than left as grey text among the reads.
const ACTION: Record<string, string> = {
  requested: "text-foreground",
  created: "text-foreground",
  approved: "text-success",
  rejected: "text-muted-foreground",
  granted: "text-warning",
  revoked: "text-accent-light",
  provisioned: "text-accent-light",
  failed: "text-destructive",
};

/**
 * Every decision warrant has made, newest first. It is the answer to "when did
 * this become possible" — the question asked while lining an incident up
 * against a permission that was not there last week.
 */
export function Audit() {
  const audit = useAudit(true);
  const entries = audit.data ?? [];

  return (
    <Page
      title="Audit"
      subtitle="Every request, decision and provisioning run. The commit is the other half — this is who asked for it."
    >
      {audit.isLoading && <Note>Loading…</Note>}
      {audit.error && <p className="text-sm text-destructive">{(audit.error as Error).message}</p>}
      {!audit.isLoading && entries.length === 0 && <Note>Nothing has happened yet.</Note>}

      <div className="space-y-1">
        {entries.map((entry) => (
          <div
            key={entry.id}
            className="flex flex-wrap items-baseline gap-2 rounded-card border border-border bg-card px-3 py-1.5 text-xs"
          >
            <span className="w-36 shrink-0 text-muted-foreground">{formatTime(entry.at)}</span>
            <span className="text-foreground">{entry.actor}</span>
            <span className={ACTION[actionLabel(entry.action)] ?? "text-muted-foreground"}>
              {actionLabel(entry.action)}
            </span>
            {entry.role && <CopyCode text={entry.role} />}
            {entry.subject && (
              <span className="text-muted-foreground">
                → <CopyCode text={entry.subject} />
              </span>
            )}
            {entry.note && <span className="text-muted-foreground">· {entry.note}</span>}
          </div>
        ))}
      </div>
    </Page>
  );
}
