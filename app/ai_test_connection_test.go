package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func runAITest(t *testing.T, a *App, settings map[string]any) aiTestResult {
	t.Helper()
	in, _ := json.Marshal(settings)
	raw, err := a.TestAISettingsJSON(string(in))
	if err != nil {
		t.Fatalf("test call failed: %v", err)
	}
	var out aiTestResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("bad result %q: %v", raw, err)
	}
	return out
}

func TestAITestSendsOnlyTheFixedPromptAndTheDialogValues(t *testing.T) {
	var header http.Header
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer srv.Close()

	a := &App{ctx: context.Background()}
	a.aiSettings = AISettings{Provider: aiProviderOpenAICompatible, APIKey: "stored-key", BaseURL: "http://127.0.0.1:1/v1/chat/completions", Model: "saved"}

	// Unsaved dialog values are used; the stored key fills the empty field.
	res := runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "qwen", "baseUrl": srv.URL + "/v1", "apiKeyHeader": "X-API-Key"})
	if !res.OK || res.Reply != "OK" || res.Model != "qwen" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Endpoint != srv.URL+"/v1/chat/completions" || res.KeyHeader != "X-API-Key" || !res.KeySent {
		t.Fatalf("result must name endpoint and header: %+v", res)
	}
	if header.Get("X-API-Key") != "stored-key" || header.Get("Authorization") != "" {
		t.Fatalf("key header wrong: %v", header)
	}
	if !strings.Contains(body, aiTestPrompt) || !strings.Contains(body, `"qwen"`) {
		t.Fatalf("request body: %s", body)
	}
	if strings.Contains(raw(res), "stored-key") {
		t.Fatalf("the key leaked into the result: %+v", res)
	}
	// Nothing was saved.
	if a.aiSettings.Model != "saved" || a.aiSettings.APIKeyHeader != "" {
		t.Fatalf("the test changed the settings: %+v", a.aiSettings)
	}

	// A key typed into the dialog wins.
	runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "qwen", "baseUrl": srv.URL + "/v1", "apiKey": "typed-key"})
	if header.Get("Authorization") != "Bearer typed-key" {
		t.Fatalf("typed key not used: %v", header)
	}

	// "Remove key" pending: no key is sent.
	res = runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "qwen", "baseUrl": srv.URL + "/v1", "clearApiKey": true})
	if header.Get("Authorization") != "" || res.KeySent {
		t.Fatalf("cleared key was sent: %v", header)
	}
}

func raw(r aiTestResult) string {
	b, _ := json.Marshal(r)
	return string(b)
}

func TestAITestKeepsTheStoredKeyAwayFromAnotherProvider(t *testing.T) {
	var header http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer srv.Close()
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")

	a := &App{ctx: context.Background()}
	a.aiSettings = AISettings{Provider: aiProviderAnthropic, APIKey: "anthropic-key"}
	res := runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "m", "baseUrl": srv.URL + "/v1"})
	if !res.OK {
		t.Fatalf("unexpected: %+v", res)
	}
	for name, values := range header {
		if strings.Contains(strings.Join(values, " "), "anthropic-key") {
			t.Fatalf("key saved for another provider was sent in %s", name)
		}
	}
	if res.KeySent {
		t.Fatalf("result claims a key was sent: %+v", res)
	}
}

func TestAITestReportsFailuresAsResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><title>403 Forbidden</title></html>"))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background()}

	res := runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "m", "baseUrl": srv.URL + "/v1"})
	if res.OK || !strings.Contains(res.Error, "status 403") || !strings.Contains(res.Error, "403 Forbidden") {
		t.Fatalf("gateway page must be reported: %+v", res)
	}
	res = runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "m", "baseUrl": srv.URL + "/v1", "apiKeyHeader": "Host"})
	if res.OK || !strings.Contains(res.Error, "reserved") {
		t.Fatalf("invalid header must be reported: %+v", res)
	}
	res = runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "", "baseUrl": srv.URL + "/v1"})
	if res.OK || !strings.Contains(res.Error, "model") {
		t.Fatalf("missing model must be reported: %+v", res)
	}
}

func TestAIModelsURL(t *testing.T) {
	cases := []struct{ protocol, endpoint, want string }{
		{protocolOpenAIChat, "https://gw.example/v1/chat/completions", "https://gw.example/v1/models"},
		{protocolOpenAIChat, "https://gw.example/llm/v1/chat/completions?x=1", "https://gw.example/llm/v1/models"},
		{protocolOpenAIResponses, "https://api.openai.com/v1/responses", "https://api.openai.com/v1/models"},
		{protocolAnthropicMsgs, "https://api.anthropic.com/v1/messages", "https://api.anthropic.com/v1/models"},
		{protocolOllamaChat, "http://localhost:11434/api/chat", "http://localhost:11434/api/tags"},
		{protocolOpenAIChat, "https://gw.example/custom/path", ""},
		{protocolOpenAIChat, "not a url", ""},
	}
	for _, c := range cases {
		if got := aiModelsURL(c.protocol, c.endpoint); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.protocol, c.endpoint, got, c.want)
		}
	}
}

func TestAITestListsModelsEvenWithoutAChosenModel(t *testing.T) {
	var listHeader http.Header
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/v1/models" {
			listHeader = r.Header.Clone()
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen3"},{"id":"llama3.3"},{"id":"qwen3"},{"id":"bad\nname"},{"id":""}]}`))
			return
		}
		posts++
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background()}

	res := runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "", "baseUrl": srv.URL + "/v1", "apiKey": "k", "apiKeyHeader": "X-API-Key"})
	if res.OK || posts != 0 {
		t.Fatalf("without a model nothing is posted: %+v", res)
	}
	if strings.Join(res.Models, ",") != "llama3.3,qwen3" {
		t.Fatalf("models: %v", res.Models)
	}
	if listHeader.Get("X-API-Key") != "k" {
		t.Fatalf("the list request must carry the key the same way: %v", listHeader)
	}

	res = runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "qwen3", "baseUrl": srv.URL + "/v1"})
	if !res.OK || res.ModelUnknown || len(res.Models) != 2 {
		t.Fatalf("listed model: %+v", res)
	}
	res = runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "typo", "baseUrl": srv.URL + "/v1"})
	if !res.ModelUnknown {
		t.Fatalf("a model missing from the list must be flagged: %+v", res)
	}
}

func TestAITestSurvivesAMissingModelList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("<html>nope</html>"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"OK"}}]}`))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background()}
	res := runAITest(t, a, map[string]any{"provider": aiProviderOpenAICompatible, "model": "m", "baseUrl": srv.URL + "/v1"})
	if !res.OK || res.ModelsError == "" || len(res.Models) != 0 || res.ModelUnknown {
		t.Fatalf("a missing list must not fail the test: %+v", res)
	}
}

func TestOllamaModelListShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[{"name":"gemma3:4b"},{"name":"qwen3:8b"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"message":{"content":"OK"}}`))
	}))
	defer srv.Close()
	a := &App{ctx: context.Background()}
	models, err := a.listAIModels(AISettings{Provider: aiProviderOllama, BaseURL: srv.URL})
	if err != nil || strings.Join(models, ",") != "gemma3:4b,qwen3:8b" {
		t.Fatalf("got %v, %v", models, err)
	}
}
