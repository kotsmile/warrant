# warrant

The access management plane: it takes a request for access, applies the approval
map, and — once approved — commits the change into the files that declare access.
This is the glossary: the words the code, the API and this repository's prose
all use. It carries no implementation detail — for how the pieces fit, read
[README.md](README.md); for why a decision went one way, [docs/adr](docs/adr).

## Language

**Request**:
An ask for a change to the access model, of one **Kind**. Filing one is open to
anybody about anybody — what a request produces is somebody else's decision.
_Avoid_: ticket, application, approval (that is the decision, not the ask).

**Kind**:
What is being asked for: `role.grant`, `role.revoke`, `group.join`,
`group.leave`, `group.create`, `group.delete`, `user.create`, `user.delete`. A
join is deliberately not a role grant, and a delete deliberately disables rather
than removes.

**Approver**:
Who may decide a request. Approvers are **additive**, in three tiers — the org
admin, a system's own admin, and a group's admin — and holding an approver role
decides your own request too.

**Policy**:
`policy.yml` — the map from a request to the roles that may approve it.

**Provisioner**:
A system's implementation of "make this role exist in my world". ArgoCD needs one
(a role and a binding must be created); a **Declared system** needs none, because
its services read the role out of the token.

**Declared system**:
An app system named in the realm's `systems.yaml` (`<name>: <Title>`, file
order = UI order). The realm role is the whole of its provisioning, and a
request naming a system that is neither declared nor built-in (`org`, `argocd`)
is refused when it is made. `GET /api/vocabulary` serves the resulting grammar
to the SPA.

**Realm part**:
One of the YAML files under the realm's `parts/` that the realm JSON is
assembled from. warrant rewrites three of them (`10-roles`, `20-groups`,
`30-users`); comments survive only in the fourth, which it never touches.
_Avoid_: realm file (the generated JSON is also one).

## Model

- A **Request** of one **Kind** is decided by any qualifying **Approver**, and the
  decision is carried out as a commit by `bot-warrant` — into the **Realm parts**,
  or into ArgoCD's `policy.csv` for an `argocd:` role.
- The access model itself lives in git, not in warrant's database; the database
  holds only the workflow around it — who asked, who decided, and which commit
  carried it out.
- A **Provisioner** runs only for a system that needs the role to be created; the
  rest learn about it when the realm syncs.
- warrant going down costs the ability to *change* access, never the ability to
  *use* it.
