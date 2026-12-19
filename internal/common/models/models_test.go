package models

import "testing"

func TestIntegrationAndConnectionModels(t *testing.T) {
	if (Integration{ID: "x", Name: "X", Category: CategorySearch, Provider: "x"}).Valid() != true {
		t.Fatal("valid integration rejected")
	}
	if (Integration{}).Valid() {
		t.Fatal("empty integration accepted")
	}
	for _, flag := range []bool{false, true} {
		c := Connection{ID: "c1", Name: "logs", AllowWrites: flag, AccessMode: AccessModeFromAllowWrites(flag)}
		if c.AccessMode.AllowWrites() != flag {
			t.Fatalf("access mode mismatch for allow_writes=%v", flag)
		}
	}
}

func TestMetadataHelpers(t *testing.T) {
	meta := Metadata{"s": "value", "b": true, "n": float64(2)}
	if v, ok := meta.Get("s"); !ok || v != "value" {
		t.Fatalf("Get = %v %v", v, ok)
	}
	if meta.String("s") != "value" || meta.String("missing") != "" {
		t.Fatal("String helper mismatch")
	}
	if v, ok := meta.Bool("b"); !ok || !v {
		t.Fatal("Bool helper mismatch")
	}
	keys := meta.Keys()
	if len(keys) != 3 || keys[0] != "b" || keys[1] != "n" || keys[2] != "s" {
		t.Fatalf("Keys sorted mismatch: %v", keys)
	}
	clone := meta.Clone()
	clone["s"] = "changed"
	if meta.String("s") != "value" {
		t.Fatal("Clone is not independent")
	}
	if Metadata(nil).Clone() != nil {
		t.Fatal("nil clone should stay nil")
	}
	if !IsSensitiveKey("api_key") || !IsSensitiveKey("Password") || IsSensitiveKey("endpoint") {
		t.Fatal("IsSensitiveKey mismatch")
	}
	if got := MetadataFromJSON([]byte(`{"a":1}`)); got["a"] != float64(1) {
		t.Fatalf("MetadataFromJSON = %+v", got)
	}
	if MetadataFromJSON([]byte("not-json")) != nil {
		t.Fatal("invalid metadata JSON should return nil")
	}
}

func TestIntegrationConfigAccessMode(t *testing.T) {
	cfg := IntegrationConfig{AllowWrites: false}
	if cfg.AccessMode() != AccessModeReadOnly {
		t.Fatalf("read-only config mode = %q", cfg.AccessMode())
	}
	cfg.AllowWrites = true
	if cfg.AccessMode() != AccessModeReadWrite {
		t.Fatalf("read-write config mode = %q", cfg.AccessMode())
	}
}
