package codexacp

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

type appServerHistoryTurn struct {
	ID    string           `json:"id"`
	Items []map[string]any `json:"items"`
}

type appServerTurnsPage struct {
	Data       []appServerHistoryTurn `json:"data"`
	NextCursor string                 `json:"nextCursor"`
}

func (b *appServerBackend) ThreadTurns(ctx context.Context, threadID, cursor string) (appServerTurnsPage, error) {
	params := map[string]any{
		"threadId":      threadID,
		"sortDirection": "asc",
		"itemsView":     "full",
		"limit":         20,
	}
	if cursor != "" {
		params["cursor"] = cursor
	}
	var page appServerTurnsPage
	err := b.call(ctx, "thread/turns/list", params, &page)
	return page, err
}

func (a *codexACPProxyAgent) LoadSession(ctx context.Context, params acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	if !a.extendedACP {
		return acp.LoadSessionResponse{}, acp.NewMethodNotFound(acp.AgentMethodSessionLoad)
	}
	if strings.TrimSpace(string(params.SessionId)) == "" {
		return acp.LoadSessionResponse{}, acp.NewInvalidParams("session ID is required")
	}
	resp, err := a.restoreSession(ctx, params.SessionId, strings.TrimSpace(params.Cwd), params.McpServers,
		params.Meta, params.AdditionalDirectories, params.SystemPrompt, acp.AgentMethodSessionLoad)
	if err != nil {
		return acp.LoadSessionResponse{}, err
	}
	return acp.LoadSessionResponse{Meta: resp.meta, ConfigOptions: resp.configOptions, Modes: resp.modes}, nil
}

func (a *codexACPProxyAgent) replaySessionHistory(
	ctx context.Context, backend appServerSession, sessionID acp.SessionId, thread appServerThread,
) error {
	if thread.ID != string(sessionID) || thread.Ephemeral {
		return acp.NewInvalidParams("cannot replay a different or ephemeral thread")
	}
	seenCursors := map[string]bool{}
	seenTurns := map[string]bool{}
	for cursor := ""; ; {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := backend.ThreadTurns(ctx, thread.ID, cursor)
		if err != nil {
			return fmt.Errorf("thread/turns/list: %w", err)
		}
		for _, turn := range page.Data {
			if turn.ID == "" {
				return errors.New("history turn has no ID")
			}
			if seenTurns[turn.ID] {
				continue
			}
			seenTurns[turn.ID] = true
			for _, item := range turn.Items {
				for _, update := range a.historyItemUpdates(turn.ID, item) {
					if err := a.sendUpdate(ctx, sessionID, update); err != nil {
						return fmt.Errorf("replay session update: %w", err)
					}
				}
			}
		}
		cursor = page.NextCursor
		if cursor == "" {
			return nil
		}
		if seenCursors[cursor] {
			return errors.New("history repeated a pagination cursor")
		}
		seenCursors[cursor] = true
	}
}

func (a *codexACPProxyAgent) historyItemUpdates(turnID string, item map[string]any) []acp.SessionUpdate {
	itemID := stringValue(item, "id")
	if itemID == "" {
		return nil
	}
	id := acp.MessageId(turnID + "/" + itemID)
	itemType := stringValue(item, "type")
	switch itemType {
	case "userMessage":
		var updates []acp.SessionUpdate
		for _, value := range listValue(item, "content") {
			content, ok := value.(map[string]any)
			if !ok {
				continue
			}
			if block, available := historyUserContent(content); available {
				updates = append(updates, acp.SessionUpdate{UserMessageChunk: &acp.SessionUpdateUserMessageChunk{
					MessageId: &id, Content: block,
				}})
			}
		}
		return updates
	case "plan":
		text := rawStringValue(item, "text")
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []acp.SessionUpdate{acp.UpdatePlan(acp.PlanEntry{
			Content: text, Priority: acp.PlanEntryPriorityMedium, Status: acp.PlanEntryStatusCompleted,
		})}
	case itemTypeAgentMessage:
		phase, phaseKnown := optionalRawStringValue(item, "phase")
		update := agentMessageChunkUpdate(rawStringValue(item, "text"), string(id), true, phase, phaseKnown)
		update.AgentMessageChunk.MessageId = &id
		return []acp.SessionUpdate{update}
	case itemTypeReasoning:
		var updates []acp.SessionUpdate
		for _, field := range []string{reasoningKindSummary, reasoningKindContent} {
			if (field == reasoningKindSummary && !a.reasoningThoughtsIncludeSummary()) ||
				(field == reasoningKindContent && !a.reasoningThoughtsIncludeContent()) {
				continue
			}
			for _, text := range reasoningItemTexts(item, field) {
				updates = append(updates, acp.SessionUpdate{AgentThoughtChunk: &acp.SessionUpdateAgentThoughtChunk{
					MessageId: &id, Content: acp.TextBlock(text),
				}})
			}
		}
		return updates
	case "contextCompaction":
		if !a.clientAcceptsCompaction() {
			return nil
		}
		return []acp.SessionUpdate{
			compactionUpdate(itemID, acp.CompactionStatusInProgress),
			compactionUpdate(itemID, acp.CompactionStatusCompleted),
		}
	}
	if !isToolLifecycleItemType(itemType) {
		return nil
	}
	callID := toolCallID(string(id))
	return []acp.SessionUpdate{
		acp.StartToolCall(callID, toolCallTitle(itemType, item),
			acp.WithStartKind(toAppServerToolKind(itemType)),
			acp.WithStartStatus(acp.ToolCallStatusPending), acp.WithStartRawInput(item)),
		acp.UpdateToolCall(callID, acp.WithUpdateStatus(toACPToolCallStatus(stringValue(item, "status"))),
			acp.WithUpdateRawOutput(item)),
	}
}

func historyUserContent(item map[string]any) (acp.ContentBlock, bool) {
	switch stringValue(item, "type") {
	case "text":
		return acp.TextBlock(rawStringValue(item, "text")), true
	case "localImage", "localAudio", "skill", "mention":
		path := stringValue(item, "path")
		if !filepath.IsAbs(path) {
			return acp.ContentBlock{}, false
		}
		name := stringValue(item, "name")
		if name == "" {
			name = filepath.Base(path)
		}
		uri := &url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
		return acp.ResourceLinkBlock(name, uri.String()), true
	default:
		// Codex may redact remote image/audio bytes from history. Do not
		// access external resources or synthesize content during replay.
		return acp.ContentBlock{}, false
	}
}

func (a *codexACPProxyAgent) clientAcceptsCompaction() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	caps := a.clientCapabilities.Session
	return caps != nil && caps.Compaction != nil
}

func compactionUpdate(itemID string, status acp.CompactionStatus) acp.SessionUpdate {
	return acp.SessionUpdate{CompactionUpdate: &acp.SessionCompactionUpdate{
		CompactionId: acp.CompactionId(itemID), Status: status,
	}}
}
