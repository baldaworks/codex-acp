package codexacp

import (
	"context"

	acp "github.com/coder/acp-go-sdk"
)

const itemTypeContextCompaction = "contextCompaction"

type codexCompaction struct {
	id     string
	turnID string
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

func (a *codexACPProxyAgent) handleCompactionItem(ctx context.Context, sessionID acp.SessionId, turnID, itemID string, completed bool) error {
	if itemID == "" || !a.clientAcceptsCompaction() {
		return nil
	}
	a.mu.Lock()
	state := a.sessions[sessionID]
	if state == nil || state.lastCompactionID == itemID {
		a.mu.Unlock()
		return nil
	}
	previouslyStarted := state.activeCompaction.id == itemID
	switch {
	case completed:
		if previouslyStarted {
			state.activeCompaction = codexCompaction{}
		}
		state.lastCompactionID = itemID
	case !previouslyStarted:
		state.activeCompaction = codexCompaction{id: itemID, turnID: turnID}
	}
	a.mu.Unlock()

	if !previouslyStarted {
		if err := a.sendUpdate(ctx, sessionID, compactionUpdate(itemID, acp.CompactionStatusInProgress)); err != nil {
			return err
		}
	}
	if completed {
		return a.sendUpdate(ctx, sessionID, compactionUpdate(itemID, acp.CompactionStatusCompleted))
	}
	return nil
}

func (a *codexACPProxyAgent) finishInterruptedCompaction(ctx context.Context, sessionID acp.SessionId, turn map[string]any) error {
	var status acp.CompactionStatus
	switch stringValue(turn, "status") {
	case statusFailed:
		status = acp.CompactionStatusFailed
	case "interrupted":
		status = acp.CompactionStatusCancelled
	default:
		return nil
	}
	turnID := stringValue(turn, "id")
	if turnID == "" {
		return nil
	}
	a.mu.Lock()
	state := a.sessions[sessionID]
	if state == nil || state.activeCompaction.turnID != turnID {
		a.mu.Unlock()
		return nil
	}
	itemID := state.activeCompaction.id
	state.activeCompaction = codexCompaction{}
	state.lastCompactionID = itemID
	a.mu.Unlock()
	return a.sendUpdate(ctx, sessionID, compactionUpdate(itemID, status))
}
