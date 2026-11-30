//go:build !windows

package rendering

import "os/exec"

func hideProcess(command *exec.Cmd) {}
