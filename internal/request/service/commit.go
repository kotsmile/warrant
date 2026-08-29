package service

import (
	"strings"

	"github.com/kotsmile/warrant/internal/request/entity"
)

// The commit message an approval writes.
//
// # Why there is a body at all
//
// Who asked, who approved and which request it was lived only in warrant's
// Postgres — a 4Gi PVC with no backup declared in the chart. Git is the durable artifact here: replicated in
// GitLab, in every clone and in every CI runner, and immutable once pushed. The
// database is a working copy. An access change whose "who authorised this"
// survives only in the working copy is precisely the record an audit asks for
// and nobody has.
//
// So the authorisation trail is written into the commit, where it outlives the
// database, and the two link BOTH ways: the request carries the sha, the commit
// carries the request id and a URL back to it.
//
// # Why trailers
//
// `Key: value` lines in a final paragraph are git's own mechanism. They are
// greppable without parsing prose —
//
//	git log --format='%(trailers:key=Warrant-Request,valueonly)'
//	git log --format='%(trailers:key=Warrant-Change,valueonly)' -- admin/argocd/charts/keycloak-realm
//
// — `git interpret-trailers` understands them, and everything that does not
// care simply ignores the paragraph. Inventing a format would have meant
// writing a parser for it too.
//
// # Why the subject is `auto:`
//
// `auto:` is already this repository's prefix for a machine-written commit —
// `.argocd-bump` writes `auto: <web-api> test -> 297.013031eef9` — and the
// prefix is what exempts such a commit from the "every commit names a Jira
// ticket" rule. warrant's commits are the same kind of thing, so they use the
// same marker rather than borrowing a ticket number that describes none of them.
//
// What the subject gives up is the description: `git log --oneline` no longer
// says WHAT changed. That is why Warrant-Change carries it — the same
// Request.Describe() that used to be the subject — so
// `git log --format='%(trailers:key=Warrant-Change,valueonly)' | grep wiki:group.web`
// still finds the grant.

// Trailer keys. Namespaced with `Warrant-` so a repository-wide
// `git log --format='%(trailers)'` can tell warrant's rows from anything else
// that starts using trailers later.
const (
	// trailerChange is what changed, in the words the subject used to carry.
	// First in the block because it is what a person greps for.
	trailerChange      = "Warrant-Change"
	trailerRequest     = "Warrant-Request"
	trailerRequestURL  = "Warrant-Request-Url"
	trailerRequestedBy = "Warrant-Requested-By"
	trailerApprovedBy  = "Warrant-Approved-By"
	// trailerReason is the requester's justification, and trailerNote the
	// approver's. Both are optional on a request, and an absent one is OMITTED
	// rather than written blank: a `Warrant-Reason:` with nothing after it reads
	// as "they gave no reason", which is a claim, where no line at all is
	// simply the absence of one.
	trailerReason = "Warrant-Reason"
	trailerNote   = "Warrant-Approval-Note"
)

// commitSubject is the one-line summary: who authorised this change, marked
// `auto:` as a machine-written commit.
//
// It names the REQUEST and the two people rather than the change itself,
// because that is the part `git log --oneline` cannot get anywhere else — the
// description is a trailer (Warrant-Change) and the diff is right there.
func commitSubject(r entity.Request) string {
	return "auto: " + oneLine(r.ID.String()) +
		" by @" + oneLine(r.Author) +
		"; approved by @" + oneLine(r.DecidedBy)
}

// commitMessage is the subject plus the audit trailer block.
//
// requestBase is warrant's own public origin (https://warrant.acme.test);
// empty simply omits the URL trailer, which is the local-dev case — a link to a
// laptop is worse than no link.
func commitMessage(r entity.Request, requestBase string) string {
	trailers := [][2]string{
		{trailerChange, r.Describe()},
		{trailerRequest, r.ID.String()},
		{trailerRequestURL, requestURL(requestBase, r)},
		{trailerRequestedBy, r.Author},
		{trailerApprovedBy, r.DecidedBy},
		{trailerReason, r.Reason},
		{trailerNote, r.Note},
	}

	var b strings.Builder
	b.WriteString(commitSubject(r))
	// The blank line is what makes the rest a BODY rather than a runaway
	// subject, and the trailer paragraph has to be the last one for git to
	// recognise it. Since the body is nothing but trailers, both hold.
	b.WriteString("\n\n")
	for _, t := range trailers {
		value := oneLine(t[1])
		if value == "" {
			continue
		}
		b.WriteString(t[0])
		b.WriteString(": ")
		b.WriteString(value)
		b.WriteByte('\n')
	}
	return b.String()
}

// requestURL is the link back from a commit to the request that authorised it.
func requestURL(base string, r entity.Request) string {
	if base == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/requests/" + r.ID.String()
}

// oneLine flattens a value to a single line and collapses its whitespace.
//
// This is not tidiness, it is the integrity of the block. A reason or a note is
// free text somebody typed into a form: a newline in one would end the trailer
// paragraph and turn everything after it into body prose — silently dropping
// the approver's handle from `git log --format='%(trailers)'` and, worse, a
// pasted line of the form `Warrant-Approved-By: somebody-else` would be READ AS
// a trailer. The input is sanitised rather than trusted, and the value is
// truncated so one person's essay cannot push the block past what any tool will
// read.
func oneLine(s string) string {
	const maxTrailerValue = 500
	s = strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', '\v', '\f':
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxTrailerValue {
		s = strings.TrimSpace(s[:maxTrailerValue]) + "…"
	}
	return s
}
