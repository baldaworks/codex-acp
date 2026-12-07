package codexacp

import (
	"context"
	"crypto/sha256"

	acp "github.com/coder/acp-go-sdk"
)

func (a *codexACPProxyAgent) sendCodexNotice(ctx context.Context, id acp.SessionId, method string, params map[string]any) error {
	title := "Codex reported a warning"
	detail := "See the App Server diagnostics for details."
	switch method {
	case "configWarning":
		title = "Codex configuration warning"
		detail = "Check the Codex configuration and App Server diagnostics."
	case "deprecationNotice":
		title = "Codex reported a deprecated setting or feature"
		detail = "Check the App Server diagnostics for migration guidance."
	case "guardianWarning":
		title = "Codex Guardian warning"
		detail = "Review the App Server diagnostics before continuing."
	case "windows/worldWritableWarning":
		title = "Codex detected a world-writable Windows path"
		detail = "Check the App Server diagnostics and review permissions on the reported paths."
	}

	// Record only a fingerprint. The raw warning can contain workspace paths,
	// configuration values, or account-specific details.
	fingerprint := sha256.Sum256([]byte(rawStringValue(params, "summary") + "\x00" + rawStringValue(params, "message")))
	a.mu.Lock()
	caps := a.clientCapabilities.Session
	state := a.sessions[id]
	if caps == nil || caps.Notices == nil || state == nil || state.lastNotices[method] == fingerprint {
		a.mu.Unlock()
		return nil
	}
	if state.lastNotices == nil {
		state.lastNotices = make(map[string][32]byte)
	}
	state.lastNotices[method] = fingerprint
	a.mu.Unlock()
	return a.sendUpdate(ctx, id, acp.SessionUpdate{Notice: &acp.SessionUpdateNotice{
		Title: title, Description: &detail, Severity: acp.NoticeSeverityWarning,
	}})
}
