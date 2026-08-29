// Package warrant holds the service's embedded assets.
//
// Two things travel inside the binary, for the same reason: a warrant that boots
// without them would boot into a state that looks healthy and is not. The goose
// migrations are applied by `warrant migrate`, which the Deployment runs as an
// initContainer, so the schema is always at least as new as the image reading
// it. The approval policy is the committed default the service falls back to
// when `approval.policy` names no file — a mounted ConfigMap that failed to
// arrive must not silently become "no rules".
package warrant

import "embed"

// Migrations is the goose migration set.
//
//go:embed migrations/*.sql
var Migrations embed.FS

// DefaultPolicy is devtools/warrant/policy.yml, the same document the chart
// mounts at /etc/warrant/policy.yml. One source, so a rule cannot be tested
// locally and be different in the cluster.
//
//go:embed policy.yml
var DefaultPolicy []byte
