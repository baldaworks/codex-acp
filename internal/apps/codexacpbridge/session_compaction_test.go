package codexacp

import (
	"encoding/json"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestCodexCompactionOutsidePrompt(t *testing.T) {
	t.Parallel()
	const id = "compact-thread"
	for _, optedIn := range []bool{false, true} {
		agent := newCodexACPProxyAgent(nil, "", codexAppConfig{}, nil)
		conn := &fakeACPAppConnection{}
		agent.setConnection(conn)
		agent.sessions[id] = &codexProxySessionState{}
		if optedIn {
			agent.clientCapabilities.Session = &acp.ClientSessionCapabilities{Compaction: &acp.CompactionCapabilities{}}
		}
		params := json.RawMessage(`{"threadId":"compact-thread","turnId":"compact-turn","item":{"id":"compact-item","type":"contextCompaction"}}`)
		for _, note := range []*appServerNotification{
			{Method: methodItemStarted, Params: params},
			{Method: methodItemStarted, Params: params},
			{Method: "thread/compacted", Params: params},
			{Method: methodItemCompleted, Params: params},
			{Method: methodItemCompleted, Params: params},
		} {
			if _, _, _, _, err := agent.handleNotification(t.Context(), id, id, "", false, note); err != nil {
				t.Fatal(err)
			}
		}
		if !optedIn {
			if len(conn.updates) != 0 {
				t.Fatal("unsolicited compaction updates")
			}
			continue
		}
		if len(conn.updates) != 2 {
			t.Fatalf("expected two compaction updates, got %d", len(conn.updates))
		}
		for i, want := range []acp.CompactionStatus{acp.CompactionStatusInProgress, acp.CompactionStatusCompleted} {
			got := conn.updates[i].Update.CompactionUpdate
			if got == nil || got.CompactionId != "compact-item" || got.Status != want {
				t.Fatalf("update %d = %#v, want compact-item %s", i, got, want)
			}
		}
	}
}
