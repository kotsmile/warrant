package configx

import (
	"fmt"
	"os"
	"regexp"
)

// envVarPattern matches `${NAME}` and `${NAME:-default}`.
//
// The second form is opt-in and deliberately narrow. An unset `${NAME}` stays
// FATAL — that is the property this package exists for: an empty session key or
// an empty service-account key boots a service that looks healthy and fails at
// the first request, and the only way to catch that is to refuse to start.
//
// What `:-` adds is the one case where absence has a defined meaning rather
// than being a mistake: a credential the deployment may legitimately not have,
// whose empty value the service already reads as "this door is shut" (the
// admin password, delivered by a Secret an operator creates by
// hand). Spelling the default out at the placeholder is what makes that a
// decision somebody wrote down, rather than a blanket softening of the rule for
// every variable in the file.
//
// The syntax is the shell's, so there is nothing new to learn, and the common
// case here is the empty default `${NAME:-}` — "may be absent, and absent means
// off". A default may not itself contain `}`.
var envVarPattern = regexp.MustCompile(`\$\{([a-zA-Z_][a-zA-Z0-9_]*)(?::-([^}]*))?}`)

func ResolveEnvVars(data []byte) ([]byte, error) {
	var resolveErr error

	resolved := envVarPattern.ReplaceAllFunc(data, func(match []byte) []byte {
		if resolveErr != nil {
			return match
		}

		groups := envVarPattern.FindSubmatch(match)
		envName := string(groups[1])

		val, ok := os.LookupEnv(envName)
		if ok {
			return []byte(val)
		}
		// groups[2] is nil for `${NAME}` and empty-but-not-nil for `${NAME:-}`,
		// which is exactly the distinction that decides this: one said nothing
		// about being absent, the other said absence is fine and means "".
		if groups[2] != nil {
			return groups[2]
		}
		resolveErr = fmt.Errorf("environment variable %q is not set", envName)
		return match
	})

	if resolveErr != nil {
		return nil, resolveErr
	}

	return resolved, nil
}
