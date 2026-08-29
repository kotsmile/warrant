# Warrant

**Access requests, approved by policy, applied as a git commit.**

Somebody asks for a role. Whoever the approval map says may decide it presses a
button. Warrant then rewrites the files that declare access — the Keycloak realm
parts, and ArgoCD's `policy.csv` where you use one — commits them with an audit
trailer naming the request, the requester and the approver, and pushes.

The access model lives in **git**, not in warrant's database. Warrant's Postgres
holds only the workflow around it: who asked, who decided, which commit carried
it out. Keycloak stays the enforcement plane — your services read roles out of
the token — so warrant being down costs the ability to *change* access, never
the ability to *use* it.

```
    request ──▶ policy says who may decide ──▶ approval ──▶ commit ──▶ push
                                                              │
                          realm/parts/*.yaml ◀────────────────┘
                          argocd/values.yaml (policy.csv)
```

![A request, its approvers, and the commit that carried it out](docs/img/request.jpg)

## Try it

```bash
docker compose up --build
```

The console is on <http://localhost:8081>, the API on <http://localhost:8080>.
Nothing else is needed: no Keycloak, no GitLab, no cloud account. Authentication
is off (`oidc.issuer` is unset), so the session is `alice` holding the roles in
`deploy/config.yml` — every authorisation decision is still made exactly as it
would be with a real identity provider behind it.

The repository warrant manages is real, it is just local: compose seeds a bare
git repo from [`example/`](example/) — a small fictional org, `acme`, with a
group tree, some accounts and three ArgoCD projects. So approving a request
here writes an actual commit:

```
auto: 54c4635b-… by @bob; approved by @alice

Warrant-Change: grant wiki:group.web:read to dave
Warrant-Request: 54c4635b-c334-4496-a72e-6bebb0534916
Warrant-Requested-By: bob
Warrant-Approved-By: alice
Warrant-Reason: dave is joining the web team
```

Without Docker: a Postgres on :5432, then `go run ./cmd/warrant migrate &&
go run ./cmd/warrant serve` (it reads `config.yml`, which points at `example/`
read-only), and `cd ui && npm install && npm run dev`.

## The model

Access is spelled one way, everywhere:

```
<system>:<selector>:<access>

wiki:group.web:read        read the wiki pages delegated to the web group
argocd:project.mobile:write   sync and update the mobile project's apps
org:group.web:admin        approve requests scoped to the web group
```

- **System** — the application. Two are built in (`org`, `argocd`); every other
  is *declared* in the realm's `systems.yaml`, one line, no release of anything.
- **Selector** — what the access is over: `system`, `user`, `group[.name…]`,
  `project.<name>`, `app.<name>`. A group selector names a group by name and
  resolves against the tree, so `group.web` is `/acme/web` and everything inside
  it.
- **Access** — `guest`, `read`, `write`, `manage`, `admin`. They are **disjoint**:
  no level contains another, and `admin` is purely the right to *decide* who
  holds a role — it opens nothing.

The group tree spells what each node is: a group carries its bare name, a role
bundle carries a `role-` prefix. `/acme/web/role-developer` is the developer
role of the web group.

![The group tree — who exists, who is in what](docs/img/tree.jpg)

## Approval

`policy.yml` maps a request kind to the roles that may approve it, with
`{group}` and `{system}` placeholders filled in from the request itself:

```yaml
role.grant:
  - org:system:admin       # the organisation's admin decides anything
  - '{system}:system:admin' # …so does the admin of the system in question
  - 'org:group.{group}:admin' # …and the admin of the group it is scoped to
```

Approvers are **additive** across those three tiers, containment applies (an
admin of a group above yours reaches into it), and self-approval is allowed —
the rule is code-owned, not a policy line, so it cannot be quietly changed.

![Filing a request](docs/img/new-request.jpg)

## Applying

Approval is three ordered steps, and the ordering is the point:

1. **Claim** — a conditional `UPDATE pending → approved`. Two people pressing at
   once: exactly one wins, the database arbitrates.
2. **Apply** — provisioners compute whole files from the model; the push is
   retried against a moving branch, and the computation is **re-run on every
   attempt**. Rewriting whole files from a model means a rebase could only
   conflict — recomputing *is* the merge.
3. **Record** — the sha lands on the request, or the error does and it moves to
   `failed`.

Then warrant asks Keycloak — over the client-credentials grant on its own OIDC
client — whether the change actually landed, and shows that on the request. Not
"the manifest synced": whether the role is really there.

## Configuring it

One YAML file, `--config`, and no `os.Getenv` anywhere in the binary. Secrets
arrive as environment variables and reach the process only through `${VAR}`
placeholders substituted into the raw file before it is parsed; an unset one is
a startup error, never an empty string. See [`config.yml`](config.yml) (local)
and [`deploy/config.yml`](deploy/config.yml) (deployed shape).

The four blocks worth knowing:

| Block | What it decides |
| --- | --- |
| `realm` | Where the realm parts live in the managed repo, the root group, the mail domain |
| `argocd` | Whether `argocd:` roles also write ArgoCD's `policy.csv` (off by default) |
| `git` | The repository warrant pushes to, and the credential it pushes with |
| `oidc` | The Keycloak gate — an empty `issuer` turns authentication off for local runs |

Two graceful degradations are deliberate: **no issuer** means warrant acts as
`dev_user` and still makes every authorisation decision; **no git credential**
means it reads the model, files requests, and refuses to apply an approval
rather than silently doing nothing.

## Deploying

`deploy/` carries a Helm chart: a Deployment whose initContainer runs
`warrant migrate`, the SPA behind nginx, and the config as a ConfigMap with the
credentials taken from a Secret you provide. Point `git` at the repository that
holds your realm, give the bot write access to it, and register the OIDC client.

## Not included

Warrant does not enforce anything and does not create AppProjects; it edits the
files that declare access and lets your existing sync (ArgoCD, config-cli,
whatever you run) apply them. The realm merge is one command,
`go run ./cmd/realmbuild -dir <realm>`, producing the `realm.json` that
keycloak-config-cli reads.

## Related

[keyway](https://github.com/kotsmile/keyway) is the other half of the same
question: keyway is who may read a value, warrant is who may hold a role.

## License

MIT — see [LICENSE](LICENSE).
