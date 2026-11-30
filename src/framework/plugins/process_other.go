//go:build !windows

package plugins

import "os/exec"

func configureProviderProcess(*exec.Cmd) {}
