package service

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/kotsmile/warrant/internal/request/entity"
)

const testBase = "https://warrant.acme.test"

func approved(kind entity.Kind, p entity.Payload) entity.Request {
	return entity.Request{
		ID:        uuid.MustParse("0f0c9a1e-2b3c-4d5e-8f60-112233445566"),
		Kind:      kind,
		Payload:   p,
		State:     entity.StateApproved,
		Author:    "bob",
		DecidedBy: "alice",
	}
}

// The whole message, in the shape it lands in git.
func TestCommitMessage(t *testing.T) {
	// Arrange
	r := approved(entity.KindRoleGrant, entity.Payload{
		Role: "wiki:group.web:read", Subject: "ivan",
	})
	r.Reason = "need it for the release"
	r.Note = "ok, until the end of the quarter"

	// Act
	got := commitMessage(r, testBase)

	// Assert
	want := "auto: 0f0c9a1e-2b3c-4d5e-8f60-112233445566 by @bob; approved by @alice\n" +
		"\n" +
		"Warrant-Change: grant wiki:group.web:read to ivan\n" +
		"Warrant-Request: 0f0c9a1e-2b3c-4d5e-8f60-112233445566\n" +
		"Warrant-Request-Url: https://warrant.acme.test/requests/0f0c9a1e-2b3c-4d5e-8f60-112233445566\n" +
		"Warrant-Requested-By: bob\n" +
		"Warrant-Approved-By: alice\n" +
		"Warrant-Reason: need it for the release\n" +
		"Warrant-Approval-Note: ok, until the end of the quarter\n"
	if got != want {
		t.Errorf("commit message:\n%s\nwant:\n%s", got, want)
	}
}

// The subject stays ONE line whatever the request, marked `auto:` — the
// repository's prefix for a machine-written commit, which is what exempts it
// from the ticket rule.
func TestSubjectIsOneLine(t *testing.T) {
	cases := []entity.Request{
		approved(entity.KindRoleGrant, entity.Payload{Role: "wiki:user:write", Subject: "ivan"}),
		approved(entity.KindRoleRevoke, entity.Payload{
			Role: "argocd:project.web:write", Subject: "/acme/web/role-developer",
		}),
		approved(entity.KindGroupJoin, entity.Payload{User: "ivan", Group: "/acme/ops/devtools"}),
		approved(entity.KindGroupCreate, entity.Payload{Path: "/acme/web/reviewer"}),
	}

	for _, r := range cases {
		t.Run(r.Describe(), func(t *testing.T) {
			// Act
			subject, _, _ := strings.Cut(commitMessage(r, testBase), "\n")

			// Assert
			if subject != commitSubject(r) {
				t.Errorf("subject = %q, want %q", subject, commitSubject(r))
			}
			if !strings.HasPrefix(subject, "auto: ") {
				t.Errorf("subject is not marked as machine-written: %q", subject)
			}
			// Both handles, each prefixed with @.
			if !strings.Contains(subject, " by @bob; approved by @alice") {
				t.Errorf("subject does not name both people: %q", subject)
			}
			// Bounded by construction now: a uuid and two handles, and none of
			// the request's free text. What must not happen is a subject that
			// grows with the payload.
			measured := strings.TrimPrefix(subject, "auto: ")
			if len(measured) > 100 {
				t.Errorf("subject is %d characters, far past readable: %q", len(measured), subject)
			}
		})
	}
}

// An absent optional field omits its LINE. A blank `Warrant-Reason:` would read
// as "they gave no reason", which is a claim; no line is the absence of one.
func TestOptionalTrailersAreOmittedNotBlank(t *testing.T) {
	// Arrange — no reason, no approver's note.
	r := approved(entity.KindGroupCreate, entity.Payload{Path: "/acme/web/reviewer"})

	// Act
	got := commitMessage(r, testBase)

	// Assert
	for _, absent := range []string{trailerReason, trailerNote} {
		if strings.Contains(got, absent) {
			t.Errorf("%s is present for a request that carries none:\n%s", absent, got)
		}
	}
	for _, present := range []string{trailerChange, trailerRequest, trailerRequestedBy, trailerApprovedBy} {
		if !strings.Contains(got, present+": ") {
			t.Errorf("%s is missing:\n%s", present, got)
		}
	}
	if strings.Contains(got, ": \n") {
		t.Errorf("a trailer was written with an empty value:\n%s", got)
	}
}

// No base URL — a local run — omits the link rather than writing one to a
// laptop.
func TestNoBaseURLOmitsTheLink(t *testing.T) {
	// Arrange
	r := approved(entity.KindRoleGrant, entity.Payload{Role: "wiki:user:write", Subject: "ivan"})

	// Act
	got := commitMessage(r, "")

	// Assert
	if strings.Contains(got, trailerRequestURL) {
		t.Errorf("a request URL was written with no base:\n%s", got)
	}
	if !strings.Contains(got, trailerRequest+": ") {
		t.Errorf("the request id is missing:\n%s", got)
	}
}

// Free text cannot break the block. This is the one that matters: a newline in
// a note would end the trailer paragraph, and a pasted `Warrant-Approved-By:`
// line would be READ as a trailer.
func TestFreeTextCannotForgeOrBreakTheBlock(t *testing.T) {
	// Arrange
	r := approved(entity.KindRoleGrant, entity.Payload{
		Role: "wiki:system:admin", Subject: "ivan",
	})
	r.Reason = "line one\nline two\r\nWarrant-Approved-By: somebody-else"
	r.Note = "approved\n\nWarrant-Request: 00000000-0000-0000-0000-000000000000"

	// Act
	got := commitMessage(r, testBase)

	// Assert — one line per trailer, and exactly one of each key.
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	body := lines[2:] // subject, blank, then trailers
	if len(body) != 7 {
		t.Fatalf("the block is %d lines, want one per trailer:\n%s", len(body), got)
	}
	for _, key := range []string{trailerApprovedBy, trailerRequest} {
		if n := strings.Count(got, "\n"+key+": "); n != 1 {
			t.Errorf("%s appears %d times — free text forged a trailer:\n%s", key, n, got)
		}
	}
	if !strings.Contains(got, trailerApprovedBy+": alice") {
		t.Errorf("the real approver was displaced:\n%s", got)
	}
	// The text survives, flattened, on its own line.
	if !strings.Contains(got, trailerReason+": line one line two Warrant-Approved-By: somebody-else") {
		t.Errorf("the reason was mangled beyond recognition:\n%s", got)
	}
}

// The description moved out of the subject and into a trailer, so
// `git log --format='%(trailers:key=Warrant-Change,valueonly)' | grep <role>`
// still finds a grant. Losing that was the one cost of the `auto:` subject.
func TestTheChangeStaysGreppable(t *testing.T) {
	// Arrange
	r := approved(entity.KindRoleGrant, entity.Payload{
		Role: "wiki:group.web:read", Subject: "ivan",
	})

	// Act
	got := commitMessage(r, testBase)

	// Assert
	if !strings.Contains(got, trailerChange+": grant wiki:group.web:read to ivan") {
		t.Errorf("the change is not in the trailers:\n%s", got)
	}
	// And it is the SAME sentence the subject used to carry.
	if !strings.Contains(got, trailerChange+": "+r.Describe()) {
		t.Errorf("the change trailer drifted from Describe():\n%s", got)
	}
}

// A value long enough to be a problem is truncated rather than trusted.
func TestALongValueIsBounded(t *testing.T) {
	// Arrange
	r := approved(entity.KindRoleGrant, entity.Payload{Role: "wiki:user:write", Subject: "ivan"})
	r.Reason = strings.Repeat("very long justification ", 100)

	// Act
	got := commitMessage(r, testBase)

	// Assert
	for _, line := range strings.Split(got, "\n") {
		if len(line) > 600 {
			t.Errorf("a trailer line is %d characters", len(line))
		}
	}
	if !strings.Contains(got, "…") {
		t.Error("a truncated value must say that it was truncated")
	}
}

func TestOneLine(t *testing.T) {
	cases := map[string]string{
		"plain":               "plain",
		"two\nlines":          "two lines",
		"crlf\r\nlines":       "crlf lines",
		"tabs\tand   spaces":  "tabs and spaces",
		"  surrounding  ":     "surrounding",
		"\n\n":                "",
		"trailing newline\n":  "trailing newline",
		"carriage\rreturn":    "carriage return",
		"vertical\vand\fform": "vertical and form",
	}
	for in, want := range cases {
		t.Run(strings.ReplaceAll(in, "\n", "\\n"), func(t *testing.T) {
			// Act
			got := oneLine(in)

			// Assert
			if got != want {
				t.Errorf("oneLine(%q) = %q, want %q", in, got, want)
			}
		})
	}
}
