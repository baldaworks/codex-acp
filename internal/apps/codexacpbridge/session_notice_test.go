package codexacp

import (
	"encoding/json"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestCodexNoticesRequireOptInAndOmitProviderDetails(t *testing.T) {
	t.Parallel()
	const threadID = "notice-thread"
	const private = "fixture private payload"
	for _, optedIn := range []bool{false, true} {
		agent := newCodexACPProxyAgent(nil, "", codexAppConfig{}, nil)
		conn := &fakeACPAppConnection{}
		agent.setConnection(conn)
		agent.sessions[threadID] = &codexProxySessionState{}
		if optedIn {
			agent.clientCapabilities.Session = &acp.ClientSessionCapabilities{Notices: &acp.NoticeCapabilities{}}
		}
		note := &appServerNotification{
			Method: "configWarning",
			Params: json.RawMessage(`{"summary":"` + private + `","details":"` + private + `"}`),
		}
		for range 2 {
			if _, _, _, _, err := agent.handleNotification(t.Context(), threadID, threadID, "", false, note); err != nil {
				t.Fatal(err)
			}
		}
		if optedIn {
			if len(conn.updates) != 1 || conn.updates[0].Update.Notice == nil {
				t.Fatalf("expected exactly one notice, got %#v", conn.updates)
			}
			body, err := json.Marshal(conn.updates[0])
			if err != nil || strings.Contains(string(body), private) {
				t.Fatalf("invalid or unfiltered notice: %s (%v)", body, err)
			}
		} else if len(conn.updates) != 0 {
			t.Fatalf("received unsolicited updates: %#v", conn.updates)
		}
	}
}
