package remote

import (
	"errors"
	"os/exec"
	"strings"
)

func putCredential(reference, value string) error {
	command := exec.Command("secret-tool", "store", "--label=GAsset Remote MCP", "application", "gasset", "reference", reference)
	command.Stdin = strings.NewReader(value)
	if err := command.Run(); err != nil {
		return errors.New("could not save the remote key in Linux Secret Service")
	}
	return nil
}

func getCredential(reference string) (string, error) {
	command := exec.Command("secret-tool", "lookup", "application", "gasset", "reference", reference)
	output, err := command.Output()
	if err != nil {
		return "", errors.New("could not read the remote key from Linux Secret Service")
	}
	return strings.TrimSpace(string(output)), nil
}

func removeCredential(reference string) error {
	command := exec.Command("secret-tool", "clear", "application", "gasset", "reference", reference)
	if err := command.Run(); err != nil {
		return errors.New("could not remove the remote key from Linux Secret Service")
	}
	return nil
}
