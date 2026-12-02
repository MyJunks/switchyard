package connections

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sshFixture(t *testing.T) (SSHTarget, SSHSettings) {
	t.Helper()
	setup(t)
	target := SSHTarget{ID: "app", RepoID: "alpha/product/repo", Host: "151.243.217.6", Port: 22, User: "root"}
	v, err := call(t, "connections.ssh.save", map[string]any{"companyId": "alpha", "revision": 0, "target": target})
	if err != nil {
		t.Fatal(err)
	}
	return target, v.(SSHSettings)
}

func TestSSHOwnerRegistrationAndTaskBoundaries(t *testing.T) {
	target, settings := sshFixture(t)
	if _, err := call(t, "connections.ssh.save", map[string]any{"companyId": "alpha", "revision": 0, "target": target}); err == nil {
		t.Fatal("stale owner update accepted")
	}
	binding := Binding{CompanyID: "alpha", RepoID: "alpha/product/repo"}
	for _, raw := range []string{
		`{"targetId":"app","script":"id"}`,
		`{"targetId":"foreign","script":"id"}`,
		`{"targetId":"app","script":"id","host":"8.8.8.8"}`,
		`{"targetId":"app","script":"id","companyId":"beta"}`,
		`{"targetId":"app","script":"id","timeoutSeconds":300}`,
	} {
		if _, err := Execute(context.Background(), binding, "ssh.exec", json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, bad := range []SSHTarget{
		{ID: "app", RepoID: "beta/product/repo", Host: "151.243.217.6", Port: 22, User: "root"},
		{ID: "app", RepoID: target.RepoID, Host: "127.0.0.1", Port: 22, User: "root"},
		{ID: "app", RepoID: target.RepoID, Host: "100.86.49.42", Port: 22, User: "root"},
		{ID: "app", RepoID: target.RepoID, Host: "151.243.217.6", Port: 22, User: "root", Enabled: true},
		{ID: "../escape", RepoID: target.RepoID, Host: target.Host, Port: 22, User: "root"},
		{ID: "app", RepoID: target.RepoID, Host: "-oProxyCommand=id", Port: 22, User: "root"},
	} {
		if _, err := call(t, "connections.ssh.save", map[string]any{"companyId": "alpha", "revision": settings.Revision, "target": bad}); err == nil {
			t.Fatalf("unsafe target accepted: %+v", bad)
		}
	}
	if _, err := Execute(context.Background(), binding, "connections.ssh.key", json.RawMessage(`{}`)); err == nil {
		t.Fatal("task used owner operation")
	}
	visible, err := Execute(context.Background(), Binding{CompanyID: "beta", RepoID: "beta/product/repo"}, "ssh.list", json.RawMessage(`{}`))
	if err != nil || len(visible.([]SSHTarget)) != 0 {
		t.Fatal("cross-company target visible")
	}
	path := filepath.Join(os.Getenv("PROKECTFILES_ROOT"), "alpha/product/other/.git")
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	visible, err = Execute(context.Background(), Binding{CompanyID: "alpha", RepoID: "alpha/product/other"}, "ssh.list", json.RawMessage(`{}`))
	if err != nil || len(visible.([]SSHTarget)) != 0 {
		t.Fatal("sibling repository target visible")
	}
}

func TestSSHKeyIsPrivateAndNeverReturned(t *testing.T) {
	target, settings := sshFixture(t)
	a := map[string]any{"companyId": "alpha", "revision": settings.Revision, "targetId": target.ID}
	first, err := call(t, "connections.ssh.key", a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := call(t, "connections.ssh.key", a)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(first)
	if strings.Contains(string(raw), "PRIVATE KEY") || !strings.HasPrefix(first.(map[string]any)["publicKey"].(string), "ssh-ed25519 ") {
		t.Fatal("invalid key response")
	}
	if first.(map[string]any)["publicKey"] != second.(map[string]any)["publicKey"] {
		t.Fatal("existing key rotated")
	}
	key := filepath.Join(os.Getenv("HQ_DATA_ROOT"), "connections/alpha/ssh/app/id_ed25519")
	info, err := os.Stat(key)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("private key permissions")
	}
}

func TestSSHScriptUsesRemoteStdinAndPinnedIdentity(t *testing.T) {
	target, _ := sshFixture(t)
	dir, err := storage("alpha")
	if err != nil {
		t.Fatal(err)
	}
	keyDir, err := sshKeyDir(dir, target.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(keyDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(keyDir, "id_ed25519"), []byte("private-sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	fakeBin := t.TempDir()
	if err = os.WriteFile(filepath.Join(fakeBin, "ssh"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\ncat\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+":/usr/bin:/bin")
	target.HostKey = "ssh-ed25519 " + base64.StdEncoding.EncodeToString(make([]byte, 32))
	marker := filepath.Join(t.TempDir(), "must-not-exist")
	script := "touch '" + marker + "'\n$(echo must-stay-literal)\n"
	result, err := runSSH(context.Background(), dir, target, sshExecArgs{Script: script, TimeoutSeconds: 5})
	if err != nil || result.ExitCode != 7 || !strings.HasSuffix(result.Stdout, script) {
		t.Fatalf("result: %+v, %v", result, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("script executed on broker host")
	}
	for _, expected := range []string{"StrictHostKeyChecking=yes", "IdentityAgent=none", "ForwardAgent=no", "HostKeyAlias=hq-target", target.Host + "\nsh\n-s\n"} {
		if !strings.Contains(result.Stdout, expected) {
			t.Fatalf("missing %s", expected)
		}
	}
	if strings.Contains(result.Stdout, "private-sentinel") {
		t.Fatal("key contents leaked")
	}
	pin, err := os.ReadFile(filepath.Join(keyDir, "known_hosts"))
	if err != nil || string(pin) != "hq-target "+target.HostKey+"\n" {
		t.Fatal("wrong host pin")
	}
}

func TestSSHOutputIsBounded(t *testing.T) {
	var capture sshCapture
	payload := []byte(strings.Repeat("x", 2<<20))
	n, err := capture.Write(payload)
	if err != nil || n != len(payload) || capture.Len() != 1<<20 || !capture.truncated {
		t.Fatal("unbounded output")
	}
	if _, err = capture.Write(payload); err != nil || capture.Len() != 1<<20 {
		t.Fatal("subsequent write grew buffer")
	}
}
