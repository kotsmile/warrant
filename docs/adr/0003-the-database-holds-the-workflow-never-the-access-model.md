# The database holds the workflow, never the access model

Warrant's Postgres holds requests and their events: who asked, who decided, when,
with what reason, and which commit carried it out. It holds no roles, no groups
and no memberships. Those live in git — the realm parts, and ArgoCD's
`policy.csv` — and warrant reads them out of a checkout on every request.

The obvious alternative is a table of grants that warrant owns and pushes to
Keycloak. It was not taken, for three reasons that compound:

**The review already exists.** Access in a GitOps platform is a reviewed commit.
A grant table would be a second source of truth beside the files, and the two
would disagree the first time somebody edited a file by hand — which they must be
able to do, since warrant is also the tool you fix a locked-out realm with.

**Recomputing beats merging.** A provisioner is a pure function of the checkout:
it returns the bytes it wants each file to hold and writes nothing. So when a
push races another commit, warrant resets to the remote branch and *re-runs the
whole computation* instead of rebasing a diff. Rewriting whole files from a model
means a rebase could only ever conflict; recomputing is the merge. This only
works because the model is the files.

**Warrant going down costs less.** Keycloak is the enforcement plane: services
read what a caller holds from the token, never by asking warrant. With the model
in warrant's database, warrant would be on the path of every deployment that
needs to know who may do what. As it stands, an outage costs the ability to
*change* access, not to use it.

The consequence to be aware of is that every read screen renders the CHECKOUT,
not the live realm — deliberately, because the checkout is the state a pending
request will be applied to. What the live realm says is a separate question, and
warrant asks it separately: after an approval lands it asks Keycloak whether the
role is really there, and shows that answer on the request.
