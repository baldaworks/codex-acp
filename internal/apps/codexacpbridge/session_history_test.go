package codexacp

import (
	"context"
	"errors"
	"testing"

	acp "github.com/coder/acp-go-sdk"
	"github.com/rs/zerolog"
)

type historyPageBackend struct {
	*fakeAppServerSession
	pages   map[string]appServerTurnsPage
	cursors []string
}

func (b *historyPageBackend) ThreadTurns(_ context.Context, _, cursor string) (appServerTurnsPage, error) {
	b.cursors = append(b.cursors, cursor)
	page, ok := b.pages[cursor]
	if !ok {
		return appServerTurnsPage{}, errors.New("unavailable history page")
	}
	return page, nil
}

func TestLoadSessionReplaysHistoryAndCleansUpOnFailedPage(t *testing.T) {
	t.Parallel()
	const id acp.SessionId = "history-test-thread"
	firstTurn := appServerHistoryTurn{ID: "first", Items: []map[string]any{
		{"id": "message", "type": "userMessage", "content": []any{map[string]any{"type": "text", "text": "question"}}},
	}}
	secondTurn := appServerHistoryTurn{ID: "second", Items: []map[string]any{
		{"id": "message", "type": "agentMessage", "text": "answer"},
	}}
	for _, failure := range []bool{false, true} {
		backend := &historyPageBackend{
			fakeAppServerSession: newFakeAppServerSession("codex-acp/0.174.0", string(id), "previous-turn"),
			pages:                map[string]appServerTurnsPage{"": {Data: []appServerHistoryTurn{firstTurn}, NextCursor: "second-page"}},
		}
		if !failure {
			backend.pages["second-page"] = appServerTurnsPage{Data: []appServerHistoryTurn{firstTurn, secondTurn}}
		}
		logger := zerolog.Nop()
		agent := newCodexACPProxyAgent(func(context.Context, string) (appServerSession, error) { return backend, nil }, "", codexAppConfig{}, &logger)
		agent.extendedACP = true
		conn := &fakeACPAppConnection{}
		agent.setConnection(conn)
		t.Cleanup(agent.closeAllSessionBackends)
		_, err := agent.LoadSession(t.Context(), acp.LoadSessionRequest{SessionId: id})
		if (err != nil) != failure {
			t.Fatalf("LoadSession error = %v, failure = %t", err, failure)
		}
		if len(backend.cursors) != 2 {
			t.Fatalf("requested cursors = %v", backend.cursors)
		}
		if failure {
			if _, exists := agent.sessions[id]; exists || len(backend.threadUnsubscribeIDs) != 1 {
				t.Fatal("failed load left a registered session or subscription")
			}
			continue
		}
		if len(conn.updates) != 2 || conn.updates[0].Update.UserMessageChunk == nil || conn.updates[1].Update.AgentMessageChunk == nil {
			t.Fatalf("history did not contain exactly the ordered user and agent messages: %#v", conn.updates)
		}
		userID := conn.updates[0].Update.UserMessageChunk.MessageId
		agentID := conn.updates[1].Update.AgentMessageChunk.MessageId
		if userID == nil || agentID == nil || *userID == *agentID {
			t.Fatalf("message IDs are absent or reused: %v, %v", userID, agentID)
		}
	}
}
