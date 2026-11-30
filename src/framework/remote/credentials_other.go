//go:build !darwin && !windows && !linux

package remote

import "errors"

var errCredentialStore = errors.New("the system credential store is unavailable")

func putCredential(string, string) error   { return errCredentialStore }
func getCredential(string) (string, error) { return "", errCredentialStore }
func removeCredential(string) error        { return errCredentialStore }
