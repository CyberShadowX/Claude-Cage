package workbench

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSSHAuthenticatedMatchesSocketAndProxyLines(t *testing.T) {
	socket := `Authenticated to 127.0.0.1 ([127.0.0.1]:22) using "publickey".`
	proxy := `Authenticated to lima-base (via proxy) using "publickey".`
	if !sshAuthenticated(socket) || !sshAuthenticated(proxy) || sshAuthenticated("Permission denied (publickey).") {
		t.Fatal("authentication line was not recognized")
	}
	handshake := &browserSSHFailure{code: "browser.ssh.handshake"}
	auth := &browserSSHFailure{code: "browser.ssh.auth"}
	if sshRefusalStage(handshake) != "ssh_handshake" || sshRefusalStage(auth) != "ssh_auth" || sshRefusalStage(nil) != "" {
		t.Fatal("refusal stage was not named")
	}
	if strings.Contains(sshRefusalStage(handshake)+sshRefusalStage(auth), "127.0.0.1") {
		t.Fatal("stage leaked a connection detail")
	}
}

func TestSSHPreauthGateSerializesBrowserDialsOnly(t *testing.T) {
	var gate sshPreauthGate
	ctx := context.Background()
	release, err := gate.begin(ctx)
	if err != nil || release == nil {
		t.Fatalf("first handshake: %v", err)
	}
	joined := make(chan struct{})
	go func() {
		next, err := gate.begin(ctx)
		if err != nil {
			t.Errorf("queued dial: %v", err)
		} else {
			next()
		}
		close(joined)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		gate.mu.Lock()
		waiting := len(gate.waiters)
		gate.mu.Unlock()
		if waiting == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the second handshake did not wait for the first")
		}
		time.Sleep(time.Millisecond)
	}
	release()
	select {
	case <-joined:
	case <-time.After(time.Second):
		t.Fatal("the waiting handshake was not released")
	}
	again, err := gate.begin(ctx)
	if err != nil {
		t.Fatalf("a finished handshake blocked the next dial: %v", err)
	}
	again()
}
