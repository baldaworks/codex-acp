package codexacp

import (
	"encoding/json"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"
)

func TestEmbeddedContextPreservesContent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		content string
		want    string
		items   int
	}{
		{`{"uri":"file:///unreadable","text":"  supplied\ncontent  "}`, `  supplied\ncontent  `, 1},
		{`{"uri":"fixture:binary","mimeType":"application/octet-stream","blob":"AAE="}`, "AAE=", 1},
		{`{"uri":"fixture:image","mimeType":"image/png","blob":"AAE="}`, "fixture:image", 2},
		{`{"uri":"fixture:invalid","blob":"!"}`, "", 0},
	} {
		var resource acp.EmbeddedResourceResource
		if err := json.Unmarshal([]byte(tc.content), &resource); err != nil {
			t.Fatal(err)
		}
		input, err := embeddedResourceInput(resource)
		if tc.items == 0 {
			if err == nil {
				t.Fatal("expected invalid resource error")
			}
			continue
		}
		if err != nil || len(input) != tc.items {
			t.Fatalf("input = %#v with error %v, want %d items", input, err, tc.items)
		}
		if got, ok := input[0].(map[string]any); !ok || !strings.Contains(stringValue(got, "text"), tc.want) {
			t.Fatalf("resource payload %#v does not contain %q", input, tc.want)
		}
	}
}
