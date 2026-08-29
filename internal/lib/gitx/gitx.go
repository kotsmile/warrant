// Package gitx maintains a local read-only clone of a repository — the half of
// "watch a repo" that is the same whatever you do with the contents.
//
// It exists because two devtools now need it for different reasons: ci reads
// release tags out of the monorepo, and billing reads the workflow definitions
// out of its lai.yaml tree. Cloning, refreshing a rotated token, resetting the
// working tree and noticing that HEAD moved is identical work in both; what you
// then read out of the checkout is not, and stays with each service.
package gitx

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Clone is a working copy on disk, kept in step with a remote.
type Clone struct {
	dir    string // working directory of the clone
	remote string // https clone URL (may embed a token)
}

// New returns a Clone backed by dir, cloning from remote on first Ensure.
func New(dir, remote string) *Clone { return &Clone{dir: dir, remote: remote} }

// Dir is the working copy's path — what a tree loader reads from.
func (c *Clone) Dir() string { return c.dir }

// Git runs a git command inside the clone and returns its stdout.
func (c *Clone) Git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", c.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "TZ=UTC")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// Ensure makes a blobless clone if the directory is not yet a repo. Blobless
// (--filter=blob:none) keeps the checkout cheap; commit and tree metadata are
// fetched on demand.
func (c *Clone) Ensure(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(c.dir, ".git")); err == nil {
		// The clone persists on the PVC across restarts, and its remote URL
		// embeds the token (https://oauth2:<token>@…). Refresh it from the
		// current remote so a rotated token is picked up — otherwise
		// `git fetch origin` keeps using the old token baked into .git/config
		// and fails with "HTTP Basic: Access denied".
		_, err := c.Git(ctx, "remote", "set-url", "origin", c.remote)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.dir), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "clone", "--filter=blob:none", c.remote, c.dir)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("clone: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Fetch updates tags and the default branch AND the working tree.
//
// The working tree matters: callers read files out of the checkout, so a plain
// ref update is not enough — the tree must be reset to origin/<branch> or the
// files stay stale, which is exactly what once left a persisted clone serving an
// old schema. It reports whether HEAD or the tag set moved, so a caller can act
// only on a real change.
func (c *Clone) Fetch(ctx context.Context) (changed bool, err error) {
	before, _ := c.Git(ctx, "rev-parse", "HEAD")
	beforeTags, _ := c.Git(ctx, "tag")
	if _, err := c.Git(ctx, "fetch", "--tags", "--prune", "--force", "origin"); err != nil {
		return false, err
	}
	if head, err := c.DefaultBranch(ctx); err == nil {
		if _, err := c.Git(ctx, "reset", "--hard", "origin/"+head); err != nil {
			return false, err
		}
	}
	after, _ := c.Git(ctx, "rev-parse", "HEAD")
	afterTags, _ := c.Git(ctx, "tag")
	return before != after || beforeTags != afterTags, nil
}

// DefaultBranch is the remote's HEAD branch, falling back to main.
func (c *Clone) DefaultBranch(ctx context.Context) (string, error) {
	out, err := c.Git(ctx, "rev-parse", "--abbrev-ref", "origin/HEAD")
	if err != nil {
		return "main", err
	}
	return strings.TrimPrefix(strings.TrimSpace(out), "origin/"), nil
}

// Head is the commit currently checked out — what a caller records alongside
// whatever it read, so "which revision was this" has an answer.
func (c *Clone) Head(ctx context.Context) (string, error) {
	out, err := c.Git(ctx, "rev-parse", "HEAD")
	return strings.TrimSpace(out), err
}
