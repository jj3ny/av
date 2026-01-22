package git

import (
	"context"
	"fmt"
	"os"
	"strings"

	"emperror.dev/errors"
	"github.com/go-git/go-git/v5/plumbing"
)

type Worktree struct {
	Path        string
	Head        plumbing.Hash
	Branch      plumbing.ReferenceName
	Detached    bool
	Locked      bool
	LockReason  string
	Prunable    bool
	PruneReason string
}

type DirtyWorktreeEntry struct {
	Branch string
	Path   string
}

type DirtyWorktreesError struct {
	Command   string
	Worktrees []DirtyWorktreeEntry
}

func (e *DirtyWorktreesError) Error() string {
	if e.Command != "" {
		return errors.Errorf("cannot safely run %q: one or more worktrees have uncommitted changes", e.Command).Error()
	}
	return errors.New("cannot safely proceed: one or more worktrees have uncommitted changes").Error()
}

func (e *DirtyWorktreesError) DirtyWorktreeCommand() string {
	return e.Command
}

func (e *DirtyWorktreesError) DirtyWorktreeDetails() []string {
	details := make([]string, 0, len(e.Worktrees))
	for _, wt := range e.Worktrees {
		if wt.Branch != "" {
			details = append(details, fmt.Sprintf("%s — %s", wt.Branch, wt.Path))
		} else {
			details = append(details, wt.Path)
		}
	}
	return details
}

func (r *Repo) ListWorktrees(ctx context.Context) ([]Worktree, error) {
	out, err := r.Run(ctx, &RunOpts{
		Args:      []string{"worktree", "list", "--porcelain"},
		ExitError: true,
	})
	if err != nil {
		return nil, err
	}

	var worktrees []Worktree
	var current *Worktree
	flush := func() {
		if current == nil {
			return
		}
		worktrees = append(worktrees, *current)
		current = nil
	}

	for _, line := range strings.Split(string(out.Stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			flush()
			continue
		}
		key, value, ok := strings.Cut(line, " ")
		if !ok {
			key = line
			value = ""
		}
		value = strings.TrimSpace(value)
		switch key {
		case "worktree":
			flush()
			current = &Worktree{Path: value}
		case "HEAD":
			if current != nil && value != "" {
				current.Head = plumbing.NewHash(value)
			}
		case "branch":
			if current != nil && value != "" {
				current.Branch = plumbing.ReferenceName(value)
				current.Detached = false
			}
		case "detached":
			if current != nil {
				current.Detached = true
			}
		case "locked":
			if current != nil {
				current.Locked = true
				current.LockReason = value
			}
		case "prunable":
			if current != nil {
				current.Prunable = true
				current.PruneReason = value
			}
		}
	}
	flush()

	return worktrees, nil
}

func (r *Repo) WorktreeDirForBranch(
	ctx context.Context,
	branch plumbing.ReferenceName,
) (string, bool, error) {
	worktrees, err := r.ListWorktrees(ctx)
	if err != nil {
		return "", false, err
	}
	for _, wt := range worktrees {
		if wt.Branch == branch {
			return wt.Path, true, nil
		}
	}
	return "", false, nil
}

func (r *Repo) CheckWorktreesClean(ctx context.Context, command string) error {
	worktrees, err := r.ListWorktrees(ctx)
	if err != nil {
		return err
	}
	var dirty []DirtyWorktreeEntry
	for _, wt := range worktrees {
		if wt.Path == "" {
			continue
		}
		if wt.Prunable {
			continue
		}
		if _, err := os.Stat(wt.Path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		status, err := r.StatusInDir(ctx, wt.Path)
		if err != nil {
			return err
		}
		if status.IsCleanIgnoringUntracked() {
			continue
		}
		branch := "detached HEAD"
		if wt.Branch != "" {
			branch = wt.Branch.Short()
		}
		dirty = append(dirty, DirtyWorktreeEntry{Branch: branch, Path: wt.Path})
	}
	if len(dirty) == 0 {
		return nil
	}
	return &DirtyWorktreesError{
		Command:   command,
		Worktrees: dirty,
	}
}
