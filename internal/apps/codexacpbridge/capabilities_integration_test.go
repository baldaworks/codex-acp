//go:build integration && codex

package codexacp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestCodexACPIntegrationExtendedSessionLifecycle(t *testing.T) {
	workingDir := requireCodexEnvironment(t)
	bin := buildCodexACPBinary(t, workingDir)
	codexHome := t.TempDir()
	model, inference := localResponsesFixture(t)
	cfg := fmt.Sprintf("model_provider=\"fixture\"\nmodel=\"gpt-5\"\n[model_providers.fixture]\nname=\"Fixture\"\nbase_url=%q\nwire_api=\"responses\"\n", model.URL+"/v1")
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	cwd, additional := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), integrationTestTimeout)
	defer cancel()

	var mu sync.Mutex
	var replayed []string
	onUpdate := func(note acp.SessionNotification) {
		update := note.Update.UserMessageChunk
		if update != nil && update.Content.Text != nil {
			mu.Lock()
			defer mu.Unlock()
			replayed = append(replayed, update.Content.Text.Text)
		}
	}
	open := func() *integrationACPClient {
		t.Helper()
		client, err := newIntegrationACPClient(ctx, integrationACPClientConfig{
			Command: []string{bin}, WorkingDir: cwd,
			Env: append(os.Environ(), "CODEX_HOME="+codexHome), OnUpdate: onUpdate,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		init, err := client.Initialize(ctx)
		if err != nil {
			t.Fatal(err)
		}
		caps := init.AgentCapabilities
		session := caps.SessionCapabilities
		if !caps.LoadSession || session.Delete == nil || session.SystemPrompt == nil ||
			session.AdditionalDirectories == nil || !caps.PromptCapabilities.EmbeddedContext {
			t.Fatal("expected compatible Codex App Server and extended ACP capabilities")
		}
		return client
	}
	closeGracefully := func(client *integrationACPClient) {
		t.Helper()
		if err := client.CloseStdin(); err != nil {
			t.Fatal(err)
		}
		if err := client.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	newSession := func(client *integrationACPClient) acp.SessionId {
		t.Helper()
		resp, err := client.conn.NewSession(ctx, acp.NewSessionRequest{
			Cwd: cwd, McpServers: []acp.McpServer{}, AdditionalDirectories: []string{additional},
			SystemPrompt: &acp.SystemPrompt{
				Mode:    acp.SystemPromptModeAppend,
				Content: []acp.ContentBlock{acp.TextBlock("fixture developer instruction")},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return resp.SessionId
	}
	prompt := func(client *integrationACPClient, id acp.SessionId, content ...acp.ContentBlock) {
		t.Helper()
		resp, err := client.conn.Prompt(ctx, acp.PromptRequest{SessionId: id, Prompt: content})
		if err != nil || resp.StopReason != acp.StopReasonEndTurn {
			t.Fatalf("unexpected prompt result %s (%v)", resp.StopReason, err)
		}
	}

	client := open()
	target, retained := newSession(client), newSession(client)
	var want []string
	// The bridge fetches 20 turns per page. Cross that boundary with real
	// Codex rollouts backed by a loopback model fixture.
	for i := range 22 {
		text := fmt.Sprintf("history turn %d", i)
		want = append(want, text)
		prompt(client, target, acp.TextBlock(text))
	}
	prompt(client, retained, acp.TextBlock("unrelated turn"))
	var gotInstructions bool
	for len(inference) > 0 {
		gotInstructions = strings.Contains(<-inference, "fixture developer instruction") || gotInstructions
	}
	if !gotInstructions {
		t.Fatal("system prompt did not reach the model")
	}
	closeGracefully(client)

	client = open()
	if _, err := client.conn.LoadSession(ctx, acp.LoadSessionRequest{SessionId: target, Cwd: cwd, McpServers: []acp.McpServer{}}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), replayed...)
	mu.Unlock()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("replayed history = %v, want %v", got, want)
	}
	const resourceText = "fixture embedded resource value"
	prompt(client, target, acp.TextBlock("continue after replay"), acp.ContentBlock{
		Resource: &acp.ContentBlockResource{
			Resource: acp.EmbeddedResourceResource{TextResourceContents: &acp.TextResourceContents{
				Uri: "fixture:unreadable-resource", Text: resourceText,
			}},
		},
	})
	if len(inference) == 0 || !strings.Contains(<-inference, resourceText) {
		t.Fatal("embedded resource content did not reach the model")
	}
	for range 2 {
		if _, err := client.conn.DeleteSession(ctx, acp.DeleteSessionRequest{SessionId: target}); err != nil {
			t.Fatal(err)
		}
	}
	closeGracefully(client)

	wantRollout := "*" + string(retained) + ".jsonl"
	deletedRollout := "*" + string(target) + ".jsonl"
	sessions, retainedCount := filepath.Join(codexHome, "sessions"), 0
	if err := filepath.WalkDir(sessions, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if matched, _ := filepath.Match(deletedRollout, filepath.Base(path)); matched {
			t.Errorf("deleted Codex rollout still exists: %s", path)
		}
		if matched, _ := filepath.Match(wantRollout, filepath.Base(path)); matched {
			retainedCount++
		}
		return nil
	}); err != nil || retainedCount != 1 {
		t.Fatalf("expected one retained Codex rollout, got %d (%v)", retainedCount, err)
	}
	client = open()
	if _, err := client.conn.LoadSession(ctx, acp.LoadSessionRequest{SessionId: target, Cwd: cwd, McpServers: []acp.McpServer{}}); err == nil {
		t.Fatal("loaded deleted session after restarting the App Server")
	} else {
		var rpcErr *acp.RequestError
		if !errors.As(err, &rpcErr) || rpcErr.Code != -32002 {
			t.Fatalf("load deleted session error = %v, want -32002", err)
		}
	}
	if _, err := client.conn.ResumeSession(ctx, acp.ResumeSessionRequest{SessionId: retained, Cwd: cwd, McpServers: []acp.McpServer{}}); err != nil {
		t.Fatalf("resume unrelated session: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(replayed) != len(want) {
		t.Fatalf("resume changed replay length to %d, want %d", len(replayed), len(want))
	}
}

func localResponsesFixture(t *testing.T) (*httptest.Server, <-chan string) {
	t.Helper()
	requests := make(chan string, 64)
	var mu sync.Mutex
	seq := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/responses" {
			http.Error(w, "unexpected fixture request", http.StatusBadRequest)
			return
		}
		requests <- string(body)
		mu.Lock()
		seq++
		number := seq
		mu.Unlock()
		text := fmt.Sprintf("fixture response %d", number)
		itemID := fmt.Sprintf("msg_%d", number)
		message := map[string]any{
			"id": itemID, "type": "message", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": text, "annotations": []any{}}},
		}
		responseID := fmt.Sprintf("resp_%d", number)
		events := []map[string]any{
			{"type": "response.created", "response": map[string]any{"id": responseID, "object": "response", "output": []any{}, "status": "in_progress"}},
			{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"id": itemID, "type": "message", "role": "assistant", "content": []any{}, "status": "in_progress"}},
			{"type": "response.output_text.delta", "item_id": itemID, "output_index": 0, "content_index": 0, "delta": text},
			{"type": "response.output_item.done", "output_index": 0, "item": message},
			{"type": "response.completed", "response": map[string]any{
				"id": responseID, "object": "response", "output": []any{message}, "status": "completed",
				"usage": map[string]int{"input_tokens": 10, "output_tokens": 5, "total_tokens": 15},
			}},
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range events {
			data, _ := json.Marshal(event)
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
		}
	}))
	t.Cleanup(server.Close)
	return server, requests
}
