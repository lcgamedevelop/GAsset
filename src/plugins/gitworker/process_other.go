//go:build !windows

package gitworker

import "os/exec"

func configureGitProcess(*exec.Cmd) {}
