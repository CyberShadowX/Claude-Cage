package workbench

import (
	"context"
	"strings"
	"sync"
)

// sshPreauthGate serializes browser-control SSH handshakes. One dial reaches
// the guest sshd at a time. The gate opens again when that handshake
// authenticates or the process ends, so the next browser dial can start. It
// does not delay terminals, files, or other management SSH, and a finished
// failure does not refuse the next attempt.
type sshPreauthGate struct {
	mu      sync.Mutex
	busy    bool
	waiters []chan struct{}
}

// begin starts the single in-flight browser handshake. The returned function
// opens the gate; call it when authentication completes or the process ends.
func (g *sshPreauthGate) begin(ctx context.Context) (func(), error) {
	for {
		g.mu.Lock()
		if err := ctx.Err(); err != nil {
			g.mu.Unlock()
			return nil, err
		}
		if !g.busy {
			g.busy = true
			g.mu.Unlock()
			var once sync.Once
			return func() { once.Do(g.finish) }, nil
		}
		ch := make(chan struct{})
		g.waiters = append(g.waiters, ch)
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ch:
		}
	}
}

func (g *sshPreauthGate) finish() {
	g.mu.Lock()
	g.busy = false
	waiters := g.waiters
	g.waiters = nil
	g.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

// sshRefusalStage distinguishes an SSH handshake or authentication refusal
// from a later controller-token refusal. The strings are fixed and carry
// nothing OpenSSH printed.
func sshRefusalStage(failure *browserSSHFailure) string {
	if failure == nil {
		return ""
	}
	switch failure.code {
	case "browser.ssh.auth":
		return "ssh_auth"
	case "browser.ssh.handshake", "browser.ssh.timeout", "browser.ssh.interrupted", "browser.ssh.failed":
		return "ssh_handshake"
	default:
		return "ssh_other"
	}
}

// sshAuthenticated is the line OpenSSH prints at LogLevel VERBOSE after
// userauth, on Linux and on Windows OpenSSH (ssh_userauth2). The socket form
// names the address; a non-socket transport says "via proxy". Either form
// contains this prefix.
func sshAuthenticated(stderr string) bool {
	return strings.Contains(strings.ToLower(stderr), "authenticated to")
}
