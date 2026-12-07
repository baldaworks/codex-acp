package codexacp

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	acp "github.com/coder/acp-go-sdk"
)

func (a *codexACPProxyAgent) requestedWorkspaceRoots(cwd string, directories []string) ([]string, error) {
	if !a.extendedACP {
		if len(directories) > 0 {
			return nil, acp.NewInvalidParams("additionalDirectories is not supported")
		}
		return nil, nil
	}
	if len(directories) > 0 && !filepath.IsAbs(cwd) {
		return nil, acp.NewInvalidParams("additionalDirectories requires an absolute cwd")
	}
	// An explicit empty list prevents App Server from restoring persisted
	// additional roots when the ACP client omits them.
	roots := make([]string, 0, len(directories))
	seen := map[string]bool{filepath.Clean(cwd): true}
	for _, directory := range directories {
		if !filepath.IsAbs(directory) {
			return nil, acp.NewInvalidParams("additionalDirectories entries must be absolute")
		}
		path := filepath.Clean(directory)
		if !seen[path] {
			seen[path] = true
			roots = append(roots, path)
		}
	}
	return roots, nil
}

func validateWorkspaceBackend(backend appServerSession, roots []string) error {
	if roots != nil && !parseAppServerIdentity(backend.InitializeResponse().UserAgent).supportsExtendedACP() {
		return acp.NewInvalidParams("App Server cannot apply additionalDirectories")
	}
	return nil
}

func verifyWorkspaceRoots(want, actual []string) error {
	if want != nil && !slices.Equal(want, actual) {
		return acp.NewInvalidParams("App Server did not apply the requested additionalDirectories")
	}
	return nil
}

func validateRestoreWorkspaceCWD(ctx context.Context, backend appServerSession, id acp.SessionId, cwd string) error {
	thread, err := backend.ThreadRead(ctx, string(id))
	if err != nil {
		if isMissingCodexRollout(err, string(id)) {
			return acp.NewRequestError(-32002, "Session not found", map[string]any{"sessionId": id})
		}
		return fmt.Errorf("read Codex workspace: %w", err)
	}
	if thread.ID != string(id) || thread.Cwd == "" || filepath.Clean(thread.Cwd) != filepath.Clean(cwd) {
		return acp.NewInvalidParams("additionalDirectories requires the existing session cwd")
	}
	return nil
}
