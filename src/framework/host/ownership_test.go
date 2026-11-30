package host

import "testing"

func TestApplicationStateHasOneOwner(t *testing.T) {
	directory := t.TempDir()
	first, err := AcquireOwnership(directory)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := AcquireOwnership(directory); err == nil {
		_ = second.Close()
		t.Fatal("second host acquired live application state")
	}
	_ = first.Close()
	second, err := AcquireOwnership(directory)
	if err != nil {
		t.Fatalf("ownership was not released: %v", err)
	}
	_ = second.Close()
}
