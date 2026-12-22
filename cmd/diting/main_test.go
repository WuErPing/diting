package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestASRModelName(t *testing.T) {
	if got := asrModelName("local"); got != "local" {
		t.Fatalf("local ASR model = %q", got)
	}
	if got := asrModelName("mimo"); got != "mimo-v2.5-asr" {
		t.Fatalf("MiMo ASR model = %q", got)
	}
}

func TestResolveAPIKeysUsesPiDeepSeekAndKeepsMiMoCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DITING_LLM_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("MIMO_API_KEY", "")
	piAuthPath := filepath.Join(home, ".pi", "agent", "auth.json")
	if err := os.MkdirAll(filepath.Dir(piAuthPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(piAuthPath, []byte(`{"deepseek":{"type":"api_key","key":"pi-deepseek-test"},"other":{"key":"other-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	xiaomiKeyPath := filepath.Join(home, "code", "keys", "xiaomi")
	if err := os.MkdirAll(filepath.Dir(xiaomiKeyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xiaomiKeyPath, []byte("xiaomi-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config{llmURL: "https://api.deepseek.com"}
	resolveAPIKeys(&cfg)
	if cfg.llmAPIKey != "pi-deepseek-test" {
		t.Fatalf("DeepSeek API key = %q", cfg.llmAPIKey)
	}
	if cfg.mimoASRAPIKey != "xiaomi-test-key" {
		t.Fatalf("MiMo ASR API key = %q", cfg.mimoASRAPIKey)
	}
}

func TestResolveAPIKeysLoadsKimiKeyFromFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KIMI_API_KEY", "")
	t.Setenv("DITING_LLM_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("MIMO_API_KEY", "")
	kimiPath := filepath.Join(home, "code", "keys", "kimi-code")
	if err := os.MkdirAll(filepath.Dir(kimiPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kimiPath, []byte("kimi-file-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config{}
	resolveAPIKeys(&cfg)
	if cfg.kimiAPIKey != "kimi-file-key" {
		t.Fatalf("Kimi API key = %q", cfg.kimiAPIKey)
	}
	if cfg.mimoASRAPIKey == "kimi-file-key" {
		t.Fatalf("Kimi key must not override MiMo ASR key")
	}

	t.Setenv("KIMI_API_KEY", "kimi-env-key")
	resolveAPIKeys(&cfg)
	if cfg.kimiAPIKey != "kimi-env-key" {
		t.Fatalf("Kimi env API key = %q", cfg.kimiAPIKey)
	}
}

func TestResolveAPIKeysPreservesExplicitKeyForBothServices(t *testing.T) {
	cfg := config{llmURL: "https://api.deepseek.com", llmAPIKey: "explicit-test-key"}
	resolveAPIKeys(&cfg)
	if cfg.llmAPIKey != "explicit-test-key" || cfg.mimoASRAPIKey != "explicit-test-key" {
		t.Fatalf("API keys = %q / %q", cfg.llmAPIKey, cfg.mimoASRAPIKey)
	}
}

func TestResolveAPIKeysKeepsLocalModelAndAddsDeepSeek(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DITING_LLM_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("MIMO_API_KEY", "mimo-secret")
	piAuthPath := filepath.Join(home, ".pi", "agent", "auth.json")
	if err := os.MkdirAll(filepath.Dir(piAuthPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(piAuthPath, []byte(`{"deepseek":{"type":"api_key","key":"pi-deepseek-test"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config{llmURL: "http://localhost:1234/v1"}
	resolveAPIKeys(&cfg)
	if cfg.llmAPIKey != "mimo-secret" {
		t.Fatalf("local model API key = %q", cfg.llmAPIKey)
	}
	if cfg.deepSeekAPIKey != "pi-deepseek-test" {
		t.Fatalf("DeepSeek API key = %q", cfg.deepSeekAPIKey)
	}
	if cfg.mimoASRAPIKey != "mimo-secret" {
		t.Fatalf("MiMo ASR API key = %q", cfg.mimoASRAPIKey)
	}
}

func TestReadOpenCodeAPIKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"xiaomi":{"type":"api","key":"mimo-secret"},"other":{"key":"other-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readOpenCodeAPIKey(path); got != "mimo-secret" {
		t.Fatalf("API key = %q", got)
	}
}

func TestReadOpenCodeAPIKeyMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(path, []byte(`{"other":{"key":"other-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readOpenCodeAPIKey(path); got != "" {
		t.Fatalf("API key = %q", got)
	}
}

func TestReadOpenCodeConfigAPIKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "opencode.json")
	if err := os.WriteFile(path, []byte(`{"provider":{"mimo":{"apiKey":"tp-test-key","baseURL":"https://token-plan-cn.xiaomimimo.com/v1"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readOpenCodeConfigAPIKey(path); got != "tp-test-key" {
		t.Fatalf("API key = %q", got)
	}
}

func TestReadAPIKeyFileTrimsWhitespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "xiaomi")
	if err := os.WriteFile(path, []byte("  tp-test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readAPIKeyFile(path); got != "tp-test-key" {
		t.Fatalf("API key = %q", got)
	}
}

func TestDefaultLLMAPIKeyUsesPiDeepSeekCredential(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DITING_LLM_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("MIMO_API_KEY", "mimo-secret")
	path := filepath.Join(home, ".pi", "agent", "auth.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"deepseek":{"type":"api_key","key":"deepseek-secret"},"other":{"key":"other-secret"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := defaultLLMAPIKey("https://api.deepseek.com"); got != "deepseek-secret" {
		t.Fatalf("API key = %q", got)
	}
}

func TestDefaultLLMAPIKeyPrefersDeepSeekEnvironment(t *testing.T) {
	t.Setenv("DITING_LLM_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "environment-secret")
	t.Setenv("MIMO_API_KEY", "mimo-secret")
	if got := defaultLLMAPIKey("https://api.deepseek.com"); got != "environment-secret" {
		t.Fatalf("API key = %q", got)
	}
}

func TestDefaultLLMAPIKeyDoesNotUseMiMoForDeepSeek(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DITING_LLM_API_KEY", "")
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("MIMO_API_KEY", "mimo-secret")
	if got := defaultLLMAPIKey("https://api.deepseek.com"); got != "" {
		t.Fatalf("API key = %q", got)
	}
}

func TestSpeakerRegistryDimension(t *testing.T) {
	path := filepath.Join(t.TempDir(), "speakers.json")
	if err := os.WriteFile(path, []byte(`{"dim":512}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := speakerRegistryDimension(path, 192); got != 512 {
		t.Fatalf("dimension = %d, want 512", got)
	}
}

func TestSpeakerRegistryDimensionUsesFallbackForMissingOrInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "speakers.json")
	if got := speakerRegistryDimension(path, 192); got != 192 {
		t.Fatalf("missing file dimension = %d, want 192", got)
	}
	if err := os.WriteFile(path, []byte(`{"dim":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := speakerRegistryDimension(path, 192); got != 192 {
		t.Fatalf("invalid dimension = %d, want 192", got)
	}
}
