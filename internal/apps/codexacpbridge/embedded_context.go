package codexacp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"strings"

	acp "github.com/coder/acp-go-sdk"
)

func embeddedResourceInput(resource acp.EmbeddedResourceResource) ([]any, error) {
	switch {
	case resource.TextResourceContents != nil:
		text := resource.TextResourceContents
		return embeddedResourceTextInput(text.Uri, text)
	case resource.BlobResourceContents != nil:
		blob := resource.BlobResourceContents
		if _, err := base64.StdEncoding.DecodeString(blob.Blob); err != nil {
			return nil, errors.New("embedded resource blob must be valid base64")
		}
		if blob.MimeType != nil {
			mediaType, _, err := mime.ParseMediaType(*blob.MimeType)
			if err != nil {
				return nil, errors.New("embedded resource has invalid MIME type")
			}
			switch mediaType {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
				items, err := embeddedResourceTextInput(blob.Uri, map[string]string{"uri": blob.Uri, "mimeType": *blob.MimeType})
				if err != nil {
					return nil, err
				}
				return append(items, map[string]any{"type": "image", "url": "data:" + mediaType + ";base64," + blob.Blob}), nil
			}
		}
		return embeddedResourceTextInput(blob.Uri, blob)
	default:
		return nil, errors.New("embedded resource must contain text or a blob")
	}
}

func embeddedResourceTextInput(uri string, content any) ([]any, error) {
	if strings.TrimSpace(uri) == "" {
		return nil, errors.New("embedded resource URI is required")
	}
	data, err := json.Marshal(content)
	if err != nil {
		return nil, fmt.Errorf("encode embedded resource: %w", err)
	}
	return []any{textInputItem("Embedded resource (supplied content): " + string(data))}, nil
}
