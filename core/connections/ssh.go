package connections

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Gerc0g/dotfiles/core/world"
)

// SSHTarget is owner-managed. Tasks can select an ID, never an address, user,
// host key, key path or repository binding. Credentials stay on the broker host.
type SSHTarget struct {
	ID      string `json:"id"`
	RepoID  string `json:"repoId"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	User    string `json:"user"`
	HostKey string `json:"hostKey"`
	Enabled bool   `json:"enabled"`
}

type SSHSettings struct {
	Revision uint64      `json:"revision"`
	Targets  []SSHTarget `json:"targets"`
}

type sshOwnerArgs struct {
	CompanyID string     `json:"companyId"`
	Revision  uint64     `json:"revision"`
	Target    *SSHTarget `json:"target,omitempty"`
	TargetID  string     `json:"targetId,omitempty"`
}

func readSSH(dir string) (SSHSettings, error) {
	s := SSHSettings{Targets: []SSHTarget{}}
	p, err := world.SafePath(dir, "ssh-targets.json")
	if err != nil {
		return s, err
	}
	raw, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	err = decode(raw, &s)
	return s, err
}

func validateSSH(company string, t SSHTarget) error {
	if err := world.ValidateSegment(t.ID); err != nil {
		return err
	}
	if err := registered(company, t.RepoID); err != nil {
		return err
	}
	if t.RepoID == "" {
		return errors.New("SSH requires a repository binding")
	}
	ip, err := netip.ParseAddr(t.Host)
	if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is4In6() || ip.Zone() != "" {
		return errors.New("SSH requires a public numeric IP address")
	}
	for _, prefix := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		if netip.MustParsePrefix(prefix).Contains(ip) {
			return errors.New("special-use SSH destination denied")
		}
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return errors.New("cannot establish broker host addresses")
	}
	for _, address := range addresses {
		if local, _, e := net.ParseCIDR(address.String()); e == nil && local.Equal(net.ParseIP(t.Host)) {
			return errors.New("SSH into the broker host is not available")
		}
	}
	if t.Port < 1 || t.Port > 65535 || !regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`).MatchString(t.User) {
		return errors.New("invalid SSH port or user")
	}
	if !t.Enabled && t.HostKey == "" {
		return nil
	}
	parts := strings.Fields(t.HostKey)
	if len(parts) != 2 || strings.ContainsAny(t.HostKey, "\r\n") || len(t.HostKey) > 16384 {
		return errors.New("a pinned SSH public host key is required")
	}
	if parts[0] != "ssh-ed25519" && parts[0] != "ssh-rsa" && parts[0] != "ecdsa-sha2-nistp256" {
		return errors.New("unsupported SSH host key type")
	}
	if raw, err := base64.StdEncoding.DecodeString(parts[1]); err != nil || len(raw) < 32 {
		return errors.New("invalid SSH host key")
	}
	return nil
}

func sshKeyDir(dir, id string) (string, error) {
	if err := world.ValidateSegment(id); err != nil {
		return "", err
	}
	return world.SafePath(dir, "ssh", id)
}

func dispatchSSH(operation string, raw json.RawMessage) (any, error) {
	var a sshOwnerArgs
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	return locked(a.CompanyID, func(dir string, _ Config) (any, error) {
		s, err := readSSH(dir)
		if err != nil {
			return nil, err
		}
		if operation == "connections.ssh.get" {
			return s, nil
		}
		if a.Revision != s.Revision {
			return nil, errors.New("SSH revision conflict")
		}
		switch operation {
		case "connections.ssh.save":
			if a.Target == nil {
				return nil, errors.New("SSH target is required")
			}
			if err := validateSSH(a.CompanyID, *a.Target); err != nil {
				return nil, err
			}
			found := false
			for i, target := range s.Targets {
				if target.ID == a.Target.ID {
					s.Targets[i], found = *a.Target, true
				}
			}
			if !found {
				s.Targets = append(s.Targets, *a.Target)
			}
			s.Revision++
			return s, atomicJSON(filepath.Join(dir, "ssh-targets.json"), s)
		case "connections.ssh.key":
			found := false
			for _, target := range s.Targets {
				if target.ID == a.TargetID {
					found = true
				}
			}
			if !found {
				return nil, errors.New("SSH target does not exist")
			}
			keyDir, err := sshKeyDir(dir, a.TargetID)
			if err != nil {
				return nil, err
			}
			if err = os.MkdirAll(keyDir, 0700); err != nil {
				return nil, err
			}
			key := filepath.Join(keyDir, "id_ed25519")
			if _, err = os.Stat(key); os.IsNotExist(err) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "hq-"+a.CompanyID+"-"+a.TargetID, "-f", key)
				cmd.Env = []string{"PATH=/usr/bin:/bin"}
				if err = cmd.Run(); err != nil {
					return nil, errors.New("SSH key generation failed")
				}
			} else if err != nil {
				return nil, err
			}
			pub, err := os.ReadFile(key + ".pub")
			if err != nil {
				return nil, err
			}
			return map[string]any{"targetId": a.TargetID, "publicKey": strings.TrimSpace(string(pub))}, nil
		default:
			return nil, errors.New("unsupported owner SSH operation")
		}
	})
}

type sshExecArgs struct {
	TargetID       string `json:"targetId"`
	Script         string `json:"script"`
	TimeoutSeconds int    `json:"timeoutSeconds,omitempty"`
}

type sshResult struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exitCode"`
	TimedOut  bool   `json:"timedOut"`
	Truncated bool   `json:"truncated"`
}

type sshCapture struct {
	bytes.Buffer
	truncated bool
}

func (b *sshCapture) Write(p []byte) (int, error) {
	n := len(p)
	remaining := (1 << 20) - b.Len()
	if len(p) > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

func executeSSH(ctx context.Context, dir string, binding Binding, operation string, raw json.RawMessage) (any, error) {
	s, err := readSSH(dir)
	if err != nil {
		return nil, err
	}
	if operation == "ssh.list" {
		if err := decode(raw, &struct{}{}); err != nil {
			return nil, err
		}
		targets := []SSHTarget{}
		for _, target := range s.Targets {
			if target.RepoID == binding.RepoID {
				targets = append(targets, target)
			}
		}
		return targets, nil
	}
	if operation != "ssh.exec" {
		return nil, errors.New("unsupported bound SSH operation")
	}
	var a sshExecArgs
	if err := decode(raw, &a); err != nil {
		return nil, err
	}
	if len(a.Script) == 0 || len(a.Script) > 256<<10 || strings.ContainsRune(a.Script, 0) {
		return nil, errors.New("SSH script must contain 1 to 262144 bytes without NUL")
	}
	if a.TimeoutSeconds == 0 {
		a.TimeoutSeconds = 90
	}
	if a.TimeoutSeconds < 1 || a.TimeoutSeconds > 90 {
		return nil, errors.New("SSH timeout must be 1 to 90 seconds")
	}
	for _, target := range s.Targets {
		if target.ID != a.TargetID || target.RepoID != binding.RepoID {
			continue
		}
		if !target.Enabled {
			return nil, errors.New("SSH target is disabled pending owner setup")
		}
		if err := validateSSH(binding.CompanyID, target); err != nil {
			return nil, err
		}
		return runSSH(ctx, dir, target, a)
	}
	return nil, errors.New("SSH target is not in the bound repository")
}

// Scripts reach only the remote shell through stdin. They are never interpreted
// by a host shell, included in process arguments or written to the audit log.
func runSSH(ctx context.Context, dir string, target SSHTarget, a sshExecArgs) (sshResult, error) {
	result := sshResult{ExitCode: -1}
	keyDir, err := sshKeyDir(dir, target.ID)
	if err != nil {
		return result, err
	}
	key := filepath.Join(keyDir, "id_ed25519")
	info, err := os.Lstat(key)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return result, errors.New("private SSH key unavailable")
	}
	known := filepath.Join(keyDir, "known_hosts")
	if err = os.WriteFile(known, []byte("hq-target "+target.HostKey+"\n"), 0600); err != nil {
		return result, err
	}
	args := []string{"-F", "/dev/null", "-T", "-i", key, "-p", strconv.Itoa(target.Port), "-l", target.User,
		"-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "IdentityAgent=none", "-o", "ForwardAgent=no",
		"-o", "ClearAllForwardings=yes", "-o", "PermitLocalCommand=no", "-o", "ProxyCommand=none", "-o", "ProxyJump=none",
		"-o", "StrictHostKeyChecking=yes", "-o", "GlobalKnownHostsFile=/dev/null", "-o", "UserKnownHostsFile=" + known,
		"-o", "HostKeyAlias=hq-target", "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=2",
		target.Host, "sh", "-s"}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(a.TimeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + keyDir, "LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(a.Script)
	var stdout, stderr sshCapture
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	result.Stdout, result.Stderr = stdout.String(), stderr.String()
	result.Truncated = stdout.truncated || stderr.truncated
	result.TimedOut = ctx.Err() != nil
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	if err != nil && cmd.ProcessState == nil {
		return result, fmt.Errorf("SSH could not start")
	}
	return result, nil
}
