package runtime

import (
	"encoding/json"
	"testing"
)

func TestACPModelDiscoveryIgnoresUnnegotiatedBooleanOptions(t *testing.T) {
	raw := json.RawMessage(`{"sessionId":"test", "configOptions":[{"id":"multitask","type":"boolean","currentValue":false},{"id":"model","type":"select","currentValue":"hy4flash-free","options":[{"value":"hy4flash-free","name":"Hunyuan Flash Free"}]}],"models":{"currentModelId":"hy4flash-free","availableModels":[{"modelId":"hy4flash-free","name":"Hunyuan Flash Free"}]}}`)
	var meta acpSessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("toggle broke session metadata: %v", err)
	}
	if findACPConfigOption(meta.ConfigOptions, "multitask") != nil {
		t.Fatal("client must not try to set an unsupported boolean option as a string")
	}
	catalog, ok := parseACPSessionModels(raw)
	if !ok || catalog.DefaultModel != "hy4flash-free" || len(catalog.Options) != 1 {
		t.Fatalf("expected supported model to remain discoverable, got %+v", catalog)
	}
}
