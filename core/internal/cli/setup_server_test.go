package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestSetupRejectsUnknownMode(t *testing.T) {
	cmd := NewRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"setup", "--mode", "unknown", "--dry-run"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--mode must be server") {
		t.Fatalf("unexpected mode handling: %v", err)
	}
}

func TestSetupServerRequiresReleaseInputsBeforeLookingUpUser(t *testing.T) {
	cmd := NewRoot()
	cmd.SetArgs([]string{"setup", "--mode", "server", "--dry-run", "--user", "nonexistent-hq-fixture-user"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--bundle and --private-url") {
		t.Fatalf("server installer did not validate its inputs: %v", err)
	}
}

func TestSetupDefaultsToServer(t *testing.T) {
	cmd := NewRoot()
	cmd.SetArgs([]string{"setup", "--dry-run"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "--bundle and --private-url") {
		t.Fatalf("server installer did not validate its inputs: %v", err)
	}
}
