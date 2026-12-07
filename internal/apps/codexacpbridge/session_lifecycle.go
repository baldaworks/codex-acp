package codexacp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	acp "github.com/coder/acp-go-sdk"
)

// reserveSessionOperation keeps an operation from racing with another
// lifecycle transition for the same thread. Different sessions can proceed.
func (a *codexACPProxyAgent) reserveSessionOperation(id acp.SessionId) (func(), error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, busy := a.sessionOperations[id]; busy {
		return nil, acp.NewInvalidRequest("session operation already active")
	}
	a.sessionOperations[id] = struct{}{}
	return sync.OnceFunc(func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.sessionOperations, id)
	}), nil
}

func (a *codexACPProxyAgent) DeleteSession(ctx context.Context, params acp.DeleteSessionRequest) (acp.DeleteSessionResponse, error) {
	if !a.extendedACP {
		return acp.DeleteSessionResponse{}, acp.NewMethodNotFound(acp.AgentMethodSessionDelete)
	}
	if err := a.rejectIfShuttingDown(); err != nil {
		return acp.DeleteSessionResponse{}, err
	}
	id := acp.SessionId(strings.TrimSpace(string(params.SessionId)))
	if id == "" {
		return acp.DeleteSessionResponse{}, acp.NewInvalidParams("session ID is required")
	}
	release, err := a.reserveSessionOperation(id)
	if err != nil {
		return acp.DeleteSessionResponse{}, err
	}
	defer release()

	a.mu.Lock()
	state := a.sessions[id]
	var backend appServerSession
	var cwd string
	var ephemeral bool
	if state != nil {
		if state.done != nil {
			a.mu.Unlock()
			return acp.DeleteSessionResponse{}, acp.NewInvalidRequest("cannot delete a session with an active prompt")
		}
		backend, cwd = state.backend, state.cwd
		ephemeral = state.ephemeral
		if state.threadID != "" && state.threadID != string(id) {
			a.mu.Unlock()
			return acp.DeleteSessionResponse{}, acp.NewInvalidRequest("session has a different active Codex thread")
		}
	}
	a.mu.Unlock()

	if backend == nil {
		backend, err = a.startSessionBackend(ctx, cwd)
		if err != nil {
			return acp.DeleteSessionResponse{}, err
		}
		defer func() {
			_ = backend.Close()
			_ = backend.Wait()
		}()
	}
	if !parseAppServerIdentity(backend.InitializeResponse().UserAgent).supportsExtendedACP() {
		return acp.DeleteSessionResponse{}, acp.NewMethodNotFound(acp.AgentMethodSessionDelete)
	}

	if ephemeral {
		// An ephemeral root has no rollout. Release its live subscription.
		err = unsubscribeThread(ctx, backend, string(id))
	} else {
		err = backend.ThreadDelete(ctx, string(id))
	}
	if err != nil && (ephemeral || !isMissingCodexRollout(err, string(id))) {
		return acp.DeleteSessionResponse{}, fmt.Errorf("delete Codex session: %w", err)
	}

	a.mu.Lock()
	// Shutdown may already have detached and closed the state.
	ownsState := state != nil && a.sessions[id] == state
	if ownsState {
		delete(a.sessions, id)
	}
	a.mu.Unlock()
	if ownsState {
		a.closeSessionState(state)
	}
	return acp.DeleteSessionResponse{}, nil
}

func isMissingCodexRollout(err error, threadID string) bool {
	var rpcErr *appServerRPCError
	return errors.As(err, &rpcErr) && rpcErr.Code == acp.NewInvalidRequest(nil).Code &&
		rpcErr.Message == "no rollout found for thread id "+threadID
}

func unsubscribeRestoredThread(ctx context.Context, backend appServerSession, id string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultBackendShutdownGracePeriod)
	defer cancel()
	_ = unsubscribeThread(cleanupCtx, backend, id)
}
