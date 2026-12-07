package codexacp

import (
	"strings"

	"golang.org/x/mod/semver"
)

const minimumExtendedACPAppServer = "v0.173.0"

type appServerIdentity struct {
	userAgent string
}

func parseAppServerIdentity(userAgent string) appServerIdentity {
	return appServerIdentity{userAgent: strings.TrimSpace(userAgent)}
}

// supportsExtendedACP uses the version reported by the initialized App Server.
func (identity appServerIdentity) supportsExtendedACP() bool {
	tokens := strings.Fields(identity.userAgent)
	if len(tokens) == 0 {
		return false
	}
	_, value, found := strings.Cut(tokens[0], "/")
	version := "v" + value
	return found && semver.IsValid(version) && semver.Prerelease(version) == "" &&
		semver.Compare(version, minimumExtendedACPAppServer) >= 0
}

func resolveAgentIdentity(requestedName string, identity appServerIdentity) (name string, version string) {
	name = strings.TrimSpace(requestedName)
	if name == "" {
		uaToken := strings.Fields(identity.userAgent)
		if len(uaToken) > 0 {
			parts := strings.SplitN(uaToken[0], "/", 2)
			if len(parts) == 2 {
				name = strings.TrimSpace(parts[0])
				version = strings.TrimSpace(parts[1])
			} else if len(parts) == 1 {
				name = strings.TrimSpace(parts[0])
			}
		}
	}
	if name == "" {
		name = DefaultAgentName
	}
	if strings.TrimSpace(version) == "" {
		version = DefaultAgentVersion
	}
	return name, version
}
