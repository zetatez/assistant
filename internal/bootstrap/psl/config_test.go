package psl

import "testing"

func TestResolveEnvExpandsConfigStrings(t *testing.T) {
	t.Setenv("TEST_ASSISTANT_URL", "http://127.0.0.1:9999/v1")
	t.Setenv("TEST_ASSISTANT_KEY", "secret-value")
	t.Setenv("TEST_ASSISTANT_HOST", "127.0.0.1")
	t.Setenv("TEST_ASSISTANT_CMD", "dunst")

	c := &Config{}
	c.App.Host = "${TEST_ASSISTANT_HOST}"
	c.LLM.BaseURL = "${TEST_ASSISTANT_URL}"
	c.LLM.APIKey = "${TEST_ASSISTANT_KEY}"
	c.LLM.TextModels = []string{"model-${TEST_ASSISTANT_KEY}"}
	c.Background.Procs = []BackgroundProc{{Name: "dunst", Command: "echo ${TEST_ASSISTANT_CMD}"}}
	c.resolveEnv()

	if c.App.Host != "127.0.0.1" {
		t.Fatalf("host = %q", c.App.Host)
	}
	if c.LLM.BaseURL != "http://127.0.0.1:9999/v1" {
		t.Fatalf("base_url = %q", c.LLM.BaseURL)
	}
	if c.LLM.APIKey != "secret-value" {
		t.Fatalf("api_key = %q", c.LLM.APIKey)
	}
	if c.LLM.TextModels[0] != "model-secret-value" {
		t.Fatalf("text model = %q", c.LLM.TextModels[0])
	}
	if c.Background.Procs[0].Command != "echo ${TEST_ASSISTANT_CMD}" {
		t.Fatalf("command should stay for shell expansion: %q", c.Background.Procs[0].Command)
	}
}

func TestApplyDefaultsHostLoopback(t *testing.T) {
	c := &Config{}
	c.applyDefaults("/home/test")
	if c.App.Host != "127.0.0.1" {
		t.Fatalf("default host = %q", c.App.Host)
	}
}

func TestValidateHost(t *testing.T) {
	c := &Config{App: AppConfig{Name: "assistant", Host: "127.0.0.1"}}
	if err := c.Validate(); err != nil {
		t.Fatalf("loopback host rejected: %v", err)
	}
	c.App.Host = "not-an-ip"
	if err := c.Validate(); err == nil {
		t.Fatal("invalid host accepted")
	}
}
