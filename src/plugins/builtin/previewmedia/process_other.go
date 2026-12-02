//go:build !windows

package previewmedia

import "os/exec"

func configureProcess(*exec.Cmd) {}
