package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/l3ony2k/twinnel/core/foreign"
	"github.com/l3ony2k/twinnel/core/rpc"
)

// runCredentials runs `twinnel controller credentials args...`.
func runCredentials(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var err error
	out := captureOutput(t, func() {
		err = runController(append([]string{"credentials", "--socket", "/x.sock"}, args...))
	})
	return out, err
}

func TestControllerCredentialsJSON(t *testing.T) {
	clearControllerEnv(t)
	fakeAppConfig(t, `{"secret":"stale-typed"}`)
	for _, secret := range []string{`s"\<&密`, ""} {
		fakeHelperRPC(t, map[string]any{
			rpc.MethodControllerCredentials: rpc.ControllerCredentials{Controller: "127.0.0.1:19190", Secret: secret},
			rpc.MethodStatus:                rpc.Status{},
		})
		out, err := runCredentials(t, "--json")
		if err != nil {
			t.Fatal(err)
		}
		var c rpc.ControllerCredentials
		if err := json.Unmarshal([]byte(out), &c); err != nil {
			t.Fatalf("not only JSON on stdout: %v", err)
		}
		if c.Controller != "127.0.0.1:19190" || c.Secret != secret {
			t.Fatalf("got %s, want secret %q", out, secret)
		}
	}
}

func TestControllerCredentialsText(t *testing.T) {
	clearControllerEnv(t)
	fakeAppConfig(t, "")
	fakeHelperRPC(t, map[string]any{rpc.MethodControllerCredentials: rpc.ControllerCredentials{Controller: "127.0.0.1:9090", Secret: "abc"}})
	if out, err := runCredentials(t); err != nil || out != "controller: 127.0.0.1:9090\nsecret:     abc\n" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Without the helper the command fails with the reason: app.json's secret
// may be stale and is never passed off as mihomo's.
func TestControllerCredentialsNoHelper(t *testing.T) {
	clearControllerEnv(t)
	fakeAppConfig(t, `{"secret":"stale-typed"}`)
	fakeHelperRPC(t, nil)
	out, err := runCredentials(t, "--json")
	if err == nil || !strings.Contains(err.Error(), "cannot reach the helper") || out != "" {
		t.Fatalf("got %q, %v", out, err)
	}
}

// Another program's mihomo on the address never gets Twinnel's secret.
func TestControllerCredentialsForeign(t *testing.T) {
	clearControllerEnv(t)
	fakeAppConfig(t, "")
	owner := &foreign.Owner{Addr: "127.0.0.1:9090", Verdict: foreign.Foreign, PID: 4321}
	fakeHelperRPC(t, map[string]any{
		rpc.MethodControllerCredentials: rpc.ControllerCredentials{Controller: "127.0.0.1:9090", Secret: "abc"},
		rpc.MethodStatus:                rpc.Status{Mihomo: rpc.MihomoStatus{Owner: owner}},
	})
	out, err := runCredentials(t, "--json")
	if !errors.Is(err, errForeignController) || strings.Contains(out+err.Error(), "abc") {
		t.Fatalf("got %q, %v", out, err)
	}
}
