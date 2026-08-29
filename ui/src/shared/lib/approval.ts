import type { AccessRequest } from "@/shared/api/types";

export interface Verdict {
  allowed: boolean;
  /**
   * Whether this caller may REJECT it, which is a wider door than approving:
   * the author may withdraw their own ask whatever they hold, because closing
   * it grants nobody anything. A stranger may do neither — the server enforces
   * exactly this (TestOnlyTheAuthorOrAnApproverMayReject).
   */
  canReject: boolean;
  /** Why, in one sentence — drawn next to the buttons whichever way it went. */
  reason: string;
}

/**
 * May THIS caller decide THIS request, and what the screen says about it.
 *
 * The server is the whole authority, and this restates none of its rules. It
 * used to: it carried its own copy of the two-person rule, so that a requester
 * saw "someone else has to decide it" — and when that rule was replaced by
 * "holding an approver role decides your own too", the SPA went on greying out
 * buttons the server would have accepted. A client that re-derives an access
 * decision is a second place for it to be out of date, and the browser is the
 * copy nobody redeploys on a policy change.
 *
 * So the flag decides, and `cannotApproveReason` — written by the server, which
 * knows the approval map — is the sentence. Everything below is wording.
 */
export function approval(request: AccessRequest, viewer?: string): Verdict {
  const mine = Boolean(viewer) && request.author === viewer;
  if (request.status !== "pending") {
    const by = request.decidedBy ? ` by ${request.decidedBy}` : "";
    return {
      allowed: false,
      canReject: false,
      reason:
        request.status === "failed"
          ? `Approved${by}, and the change did not land.`
          : `Already ${request.status}${by}.`,
    };
  }

  if (!request.canApprove) {
    return {
      allowed: false,
      // Withdrawing is not deciding, so the author keeps it.
      canReject: mine,
      reason: mine
        ? `You asked for this — you can withdraw it. Deciding it needs ${
            request.approver ?? "somebody else"
          }.`
        : (request.cannotApproveReason ??
          (request.approver
            ? `Waiting on ${request.approver}.`
            : "Waiting on someone who may decide it.")),
    };
  }

  return {
    allowed: true,
    canReject: true,
    reason: request.approver ? `You hold ${request.approver}.` : "You may decide this one.",
  };
}
