// Package repo finds git repositories, groups them into workspaces and runs git
// on them. It shells out to the git command so the user's credentials, SSH
// setup and config apply unchanged.
package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// AskPass, when set, is the program ssh and git run to ask for a passphrase,
// a password or a host key confirmation, in place of the terminal, which a
// TUI owns (GIT_TERMINAL_PROMPT=0 stops git's own prompts, not ssh's). The
// program writes its arguments (the prompt) to the file named in AskPassEnv
// and fails, and the command returns a *PromptError.
// SSH_ASKPASS_REQUIRE needs OpenSSH 8.4: Windows 10's built-in ssh (8.1)
// still prompts on the console; Git for Windows' own ssh is new enough.
var AskPass string

const AskPassEnv = "GITT_ASKPASS"

var askN atomic.Int64

// PromptError is a git command that stopped on a question; Command runs it
// again with the terminal, so the user can answer.
type PromptError struct {
	Prompt string
	Dir    string
	Args   []string
}

func (e *PromptError) Error() string { return "git asked: " + e.Prompt }

func (e *PromptError) Command() *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", e.Dir}, e.Args...)...)
	cmd.Env = append(os.Environ(), "GIT_EDITOR=true")
	return cmd
}

// Git runs git in dir and returns its trimmed output. Prompts and editors
// are off: either would hang behind the TUI. GIT_EDITOR=true keeps the
// message git proposes (a merge's, a rebased commit's).
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	return GitIn(ctx, dir, "", args...)
}

// GitIn is Git with stdin, for messages passed as -F -.
func GitIn(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
	var mark string
	if AskPass != "" {
		mark = filepath.Join(os.TempDir(), fmt.Sprintf("gitt-askpass-%d-%d", os.Getpid(), askN.Add(1)))
		cmd.Env = append(cmd.Env, "SSH_ASKPASS="+AskPass, "SSH_ASKPASS_REQUIRE=force", AskPassEnv+"="+mark)
	}
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	s := strings.TrimSpace(string(out))
	if mark != "" {
		if p, rerr := os.ReadFile(mark); rerr == nil {
			os.Remove(mark)
			first, _, _ := strings.Cut(strings.TrimSpace(string(p)), "\n")
			return s, &PromptError{Prompt: first, Dir: dir, Args: args}
		}
	}
	if err != nil && s != "" {
		return s, errors.New(s)
	}
	return s, err
}

// Init turns a plain directory into a git repository.
func Init(ctx context.Context, dir string) error {
	_, err := Git(ctx, dir, "init")
	return err
}

// IsRepo reports whether dir is the top of a work tree: it holds a .git
// directory, or a .git file as worktrees and submodules do.
func IsRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}
