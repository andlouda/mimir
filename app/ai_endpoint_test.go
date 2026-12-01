package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResolveAIEndpointCompletesBaseURLsOnly(t *testing.T) {
	cases := []struct{ protocol, in, want string }{
		{protocolOpenAIChat, "http://gpu:8000", "http://gpu:8000/v1/chat/completions"},
		{protocolOpenAIChat, "http://gpu:8000/", "http://gpu:8000/v1/chat/completions"},
		{protocolOpenAIChat, "http://gpu:8000/v1", "http://gpu:8000/v1/chat/completions"},
		{protocolOpenAIChat, "http://gpu:8000/v1/", "http://gpu:8000/v1/chat/completions"},
		{protocolOpenAIChat, "https://proxy/llm/v1", "https://proxy/llm/v1/chat/completions"},
		{protocolOpenAIChat, "http://gpu:8000/v1/chat/completions", "http://gpu:8000/v1/chat/completions"},
		{protocolOpenAIChat, "http://gpu:8000/custom/path", "http://gpu:8000/custom/path"},
		{protocolOpenAIChat, "http://gpu:8000/v1?x=1", "http://gpu:8000/v1/chat/completions?x=1"},
		{protocolOpenAIResponses, "http://gpu:8000/v1", "http://gpu:8000/v1/responses"},
		{protocolOpenAIResponses, defaultOpenAIURL, defaultOpenAIURL},
		{protocolAnthropicMsgs, "https://api.anthropic.com", defaultAnthropicURL},
		{protocolOllamaChat, "http://localhost:11434", defaultOllamaURL},
		{protocolOllamaChat, "http://localhost:11434/api", defaultOllamaURL},
		{protocolOllamaChat, defaultOllamaURL, defaultOllamaURL},
		{protocolOpenAIChat, "not a url", "not a url"},
		{"unknown", "http://gpu:8000", "http://gpu:8000"},
	}
	for _, c := range cases {
		if got := resolveAIEndpoint(c.protocol, c.in); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.protocol, c.in, got, c.want)
		}
	}
}

func TestWebPageAnswerIsReportedAsSuch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<html>\n<head><title>404 Not Found</title></head>\n<body>nginx</body></html>"))
	}))
	defer srv.Close()

	a := &App{}
	for name, call := range map[string]func() (string, error){
		"chat": func() (string, error) {
			return a.callOpenAIChatCompletions(context.Background(), AISettings{BaseURL: srv.URL + "/somewhere", Model: "m"}, "hi")
		},
		"responses": func() (string, error) {
			return a.callOpenAI(context.Background(), AISettings{BaseURL: srv.URL + "/somewhere", Model: "m", APIKey: "k"}, "hi")
		},
	} {
		_, err := call()
		if err == nil {
			t.Fatalf("%s: a web page must be an error", name)
		}
		msg := err.Error()
		for _, want := range []string{"web page", "status 404", "404 Not Found", "/somewhere", "/v1/chat/completions"} {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: message lacks %q: %s", name, want, msg)
			}
		}
		if strings.Contains(msg, "invalid character") {
			t.Errorf("%s: decoder position leaked into the message: %s", name, msg)
		}
	}
}

func TestBaseURLReachesTheChatEndpoint(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"pong"}}]}`))
	}))
	defer srv.Close()

	a := &App{}
	out, err := a.callOpenAIChatCompletions(context.Background(), AISettings{BaseURL: srv.URL + "/v1", Model: "m"}, "ping")
	if err != nil || out != "pong" {
		t.Fatalf("got %q, %v", out, err)
	}
	if path != "/v1/chat/completions" {
		t.Fatalf("posted to %q", path)
	}
}

func TestNonJSONAnswerKeepsStatusAndExcerpt(t *testing.T) {
	var out map[string]any
	resp := &http.Response{StatusCode: 502, Header: http.Header{}}
	err := decodeAIResponse(resp, "http://gpu:8000/v1/chat/completions", []byte("upstream timed out"), &out)
	if err == nil || !strings.Contains(err.Error(), "status 502") || !strings.Contains(err.Error(), "upstream timed out") {
		t.Fatalf("unexpected: %v", err)
	}
	if err := decodeAIResponse(resp, "http://x", nil, &out); err == nil || !strings.Contains(err.Error(), "empty body") {
		t.Fatalf("unexpected: %v", err)
	}
	if err := decodeAIResponse(resp, "http://x", []byte(`{"a":1}`), &out); err != nil {
		t.Fatalf("valid JSON rejected: %v", err)
	}
}

func TestRedirectIsReportedNotFollowedAsGET(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/old/v1/chat/completions":
			http.Redirect(w, r, "/new/v1/chat/completions", http.StatusMovedPermanently)
		case "/keep/v1/chat/completions":
			http.Redirect(w, r, "/new/v1/chat/completions", http.StatusPermanentRedirect)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"pong"}}]}`))
		}
	}))
	defer srv.Close()

	a := &App{}
	_, err := a.callOpenAIChatCompletions(context.Background(), AISettings{BaseURL: srv.URL + "/old/v1/chat/completions", Model: "m"}, "ping")
	if err == nil || !strings.Contains(err.Error(), "redirects to") || !strings.Contains(err.Error(), "/new/v1/chat/completions") || !strings.Contains(err.Error(), "301") {
		t.Fatalf("a 301 must be reported with its target, got %v", err)
	}
	if len(methods) != 1 {
		t.Fatalf("the redirect was followed: %v", methods)
	}
	out, err := a.callOpenAIChatCompletions(context.Background(), AISettings{BaseURL: srv.URL + "/keep/v1/chat/completions", Model: "m"}, "ping")
	if err != nil || out != "pong" {
		t.Fatalf("a 308 on the same host keeps the POST: %q, %v", out, err)
	}
	if last := methods[len(methods)-1]; last != "POST /new/v1/chat/completions" {
		t.Fatalf("last request was %q", last)
	}
}
