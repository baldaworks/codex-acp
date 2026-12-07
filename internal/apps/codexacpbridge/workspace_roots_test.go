package codexacp

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	acp "github.com/coder/acp-go-sdk"
	"github.com/rs/zerolog"
)

func TestWorkspaceRootsPreserveOrderAndClearOnOmission(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	cwd := filepath.Join(base, "primary")
	extra := filepath.Join(base, "extra")
	other := filepath.Join(base, "other")
	agent := newCodexACPProxyAgent(nil, "", codexAppConfig{}, nil)
	agent.extendedACP = true
	got, err := agent.requestedWorkspaceRoots(cwd, []string{other, extra, cwd, other})
	if err != nil || !slices.Equal(got, []string{other, extra}) {
		t.Fatalf("workspace roots = %v, err = %v", got, err)
	}
	roots, err := agent.requestedWorkspaceRoots(cwd, nil)
	if err != nil || roots == nil || len(roots) != 0 {
		t.Fatalf("omitted workspace roots = %v, err = %v, want explicit empty list", roots, err)
	}
	if _, err := agent.requestedWorkspaceRoots(cwd, []string{"relative"}); err == nil {
		t.Fatal("relative roots should fail")
	}
	if err := verifyWorkspaceRoots(roots, got); err == nil {
		t.Fatal("accepted previously applied roots after client requested none")
	}
}

func TestNewSessionRejectsUnconfirmedWorkspaceRoots(t *testing.T) {
	t.Parallel()
	backend := newFakeAppServerSession("codex-acp/0.174.0", testThreadOne, "previous-turn")
	logger := zerolog.Nop()
	agent := newCodexACPProxyAgent(func(context.Context, string) (appServerSession, error) {
		return backend, nil
	}, "", codexAppConfig{Sandbox: "read-only"}, &logger)
	agent.extendedACP = true
	dir := t.TempDir()
	_, err := agent.NewSession(t.Context(), acp.NewSessionRequest{
		Cwd: dir, AdditionalDirectories: []string{filepath.Join(dir, "extra")},
	})
	if err == nil || len(agent.sessions) != 0 || len(backend.threadUnsubscribeIDs) != 1 {
		t.Fatalf("new session should fail and unsubscribe when roots were not applied: %v", err)
	}
	if got := stringValue(backend.threadStartParams[0], "sandbox"); got != "read-only" {
		t.Fatalf("sandbox = %s, want read-only", got)
	}
}
