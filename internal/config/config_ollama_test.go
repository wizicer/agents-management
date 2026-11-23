package config

import (
	"testing"
)

func TestOllamaConfigDefaultsAndCRUD(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())
	t.Setenv("AM_OLLAMA_URL", "")
	t.Setenv("AM_OLLAMA_MODEL", "")
	t.Setenv("AM_OLLAMA_THINKING", "")

	mgr, err := New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}

	eff, err := mgr.GetOllamaConfig()
	if err != nil {
		t.Fatalf("GetOllamaConfig failed: %v", err)
	}
	if eff.URL != DefaultOllamaURL {
		t.Fatalf("expected default URL %q, got %q", DefaultOllamaURL, eff.URL)
	}
	if eff.Model != "" {
		t.Fatalf("expected empty default Model, got %q", eff.Model)
	}
	if eff.Thinking {
		t.Fatalf("expected default Thinking=false, got true")
	}
	if eff.TimeoutSec != DefaultOllamaTimeoutSec {
		t.Fatalf("expected default TimeoutSec=%d, got %d", DefaultOllamaTimeoutSec, eff.TimeoutSec)
	}
	if eff.FuzzyMaxTerms != DefaultFuzzyMaxTerms {
		t.Fatalf("expected default FuzzyMaxTerms=%d, got %d", DefaultFuzzyMaxTerms, eff.FuzzyMaxTerms)
	}

	if err := mgr.SetConfigValue("ollama-url", "http://127.0.0.1:11435/"); err != nil {
		t.Fatalf("SetConfigValue ollama-url failed: %v", err)
	}
	if err := mgr.SetConfigValue("ollama-model", "openbmb/minicpm5:q8_0"); err != nil {
		t.Fatalf("SetConfigValue ollama-model failed: %v", err)
	}
	if err := mgr.SetConfigValue("ollama-thinking", "true"); err != nil {
		t.Fatalf("SetConfigValue ollama-thinking failed: %v", err)
	}
	if err := mgr.SetConfigValue("ollama-timeout", "45"); err != nil {
		t.Fatalf("SetConfigValue ollama-timeout failed: %v", err)
	}
	if err := mgr.SetConfigValue("fuzzy-max-terms", "12"); err != nil {
		t.Fatalf("SetConfigValue fuzzy-max-terms failed: %v", err)
	}
	if err := mgr.SetConfigValue("shelf-root", "/tmp/custom-shelf"); err != nil {
		t.Fatalf("SetConfigValue shelf-root failed: %v", err)
	}
	if err := mgr.SetConfigValue("shelf-tree-threshold", "50"); err != nil {
		t.Fatalf("SetConfigValue shelf-tree-threshold failed: %v", err)
	}

	val, ok, err := mgr.GetConfigValue("ollama-url")
	if err != nil || !ok || val != "http://127.0.0.1:11435" {
		t.Fatalf("unexpected GetConfigValue ollama-url: val=%q ok=%v err=%v", val, ok, err)
	}
	val, ok, err = mgr.GetConfigValue("ollama-model")
	if err != nil || !ok || val != "openbmb/minicpm5:q8_0" {
		t.Fatalf("unexpected GetConfigValue ollama-model: val=%q ok=%v err=%v", val, ok, err)
	}
	val, ok, err = mgr.GetConfigValue("ollama-thinking")
	if err != nil || !ok || val != "true" {
		t.Fatalf("unexpected GetConfigValue ollama-thinking: val=%q ok=%v err=%v", val, ok, err)
	}

	items, err := mgr.ListConfig()
	if err != nil {
		t.Fatalf("ListConfig failed: %v", err)
	}
	if len(items) != 7 {
		t.Fatalf("expected 7 config items, got %d", len(items))
	}
	for _, it := range items {
		if it.IsDefault {
			t.Fatalf("expected item %s to have IsDefault=false after explicit set", it.Key)
		}
	}

	if err := mgr.UnsetConfigValue("ollama-thinking"); err != nil {
		t.Fatalf("UnsetConfigValue ollama-thinking failed: %v", err)
	}
	val, _, err = mgr.GetConfigValue("ollama-thinking")
	if err != nil || val != "false" {
		t.Fatalf("expected ollama-thinking back to false after unset, got %q (err=%v)", val, err)
	}

	// Invalid key / type errors
	if err := mgr.SetConfigValue("unknown-key", "foo"); err == nil {
		t.Fatal("expected error for unknown key")
	}
	if err := mgr.SetConfigValue("ollama-thinking", "notabool"); err == nil {
		t.Fatal("expected error for invalid bool")
	}
	if err := mgr.SetConfigValue("ollama-timeout", "0"); err == nil {
		t.Fatal("expected error for non-positive timeout")
	}
	if err := mgr.SetConfigValue("fuzzy-max-terms", "-1"); err == nil {
		t.Fatal("expected error for non-positive fuzzy-max-terms")
	}
	if _, _, err := mgr.GetConfigValue("unknown-key"); err == nil {
		t.Fatal("expected error for GetConfigValue unknown key")
	}
}

func TestOllamaConfigEnvOverrides(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())
	t.Setenv("AM_OLLAMA_URL", "http://10.0.0.2:11434/")
	t.Setenv("AM_OLLAMA_MODEL", "qwen3:8b")
	t.Setenv("AM_OLLAMA_THINKING", "true")

	mgr, err := New()
	if err != nil {
		t.Fatalf("New() failed: %v", err)
	}
	eff, err := mgr.GetOllamaConfig()
	if err != nil {
		t.Fatalf("GetOllamaConfig failed: %v", err)
	}
	if eff.URL != "http://10.0.0.2:11434" {
		t.Fatalf("expected env URL, got %q", eff.URL)
	}
	if eff.Model != "qwen3:8b" {
		t.Fatalf("expected env Model, got %q", eff.Model)
	}
	if !eff.Thinking {
		t.Fatalf("expected env Thinking=true, got false")
	}
}
