# Extracted from an internal Go service rather than rewritten

Warrant is the open-source release of an internal Go service (`warden`), lifted
out of the monorepo it grew in rather than rewritten. Its sibling
[keyway](https://github.com/kotsmile/keyway) went the other way — a Rust rewrite
of the internal `locker` — so the difference is worth writing down.

Locker's domain depended on things the extraction could not keep: cloud secret
managers behind an internal abstraction, and a role grammar owned by a *different*
service. Warrant is the service that owns that grammar. What it depends on
outside its own tree is four small packages (an OIDC/session middleware, a config
loader, a Postgres helper and a thin git wrapper) and about fifteen constants
naming one organisation. Vendoring the four under `internal/lib/` and turning the
fifteen into configuration is a day's work, against months for a rewrite — and it
keeps 5 900 lines of tests that already describe the behaviour precisely.

What the extraction changed, and why each is not a port artefact:

- **The organisation is configuration, not code.** The realm directory, the root
  group and the mail domain were package constants pointing at one company; they
  are now `realm:` in the config, served to the SPA through `/api/meta` so
  neither half compiles an organisation in.
- **The ArgoCD provisioner is optional.** It was unconditional because the origin
  ran ArgoCD. It is the only system needing more than a realm role, so it is the
  worked example of the Provisioner interface — kept, behind `argocd.enabled`.
- **The node notation changed** — see ADR 0002.
- **The example realm is fictional.** `example/` is a small invented org rather
  than a scrubbed copy of a real one; the tests read it, so it cannot rot.

The internal deployment stays on its own copy for now. Warrant is not yet
consumed back from here, which is why nothing in this repository refers to it.
