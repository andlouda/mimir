package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Listing the models a server offers: the connection test asks for it so
// the dialog can offer the names instead of making the user type them. It
// is a GET without a body; nothing about the user or a terminal is sent.

// maxListedModels bounds what is handed to the dialog (aggregators list
// hundreds of models).
const maxListedModels = 300

// aiModelsURL derives the listing address from the chat endpoint:
// .../v1/chat/completions -> .../v1/models, Ollama's .../api/chat ->
// .../api/tags. An endpoint with a path of its own gives no listing address;
// guessing one would send the key to an unknown path.
func aiModelsURL(protocol, endpoint string) string {
	_, method := endpointSuffix(protocol)
	if method == "" {
		return ""
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	path := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(path, method) {
		return ""
	}
	listing := "/models"
	if protocol == protocolOllamaChat {
		listing = "/tags"
	}
	u.Path = strings.TrimSuffix(path, method) + listing
	u.RawPath = ""
	u.RawQuery = ""
	return u.String()
}

// modelListResponse covers both shapes: OpenAI and Anthropic answer
// {"data":[{"id":...}]}, Ollama {"models":[{"name":...}]}.
type modelListResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	Models []struct {
		Name string `json:"name"`
	} `json:"models"`
}

// listAIModels asks the server for its model names, sorted, without
// duplicates.
func (a *App) listAIModels(settings AISettings) ([]string, error) {
	protocol := providerDescriptor(settings.Provider).Protocol
	listURL := aiModelsURL(protocol, resolveAIEndpoint(protocol, settings.BaseURL))
	if listURL == "" {
		return nil, fmt.Errorf("the address has a path of its own, so the place of the model list is unknown")
	}
	parent := a.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if protocol == protocolAnthropicMsgs {
		setAIKeyHeader(req, settings, "x-api-key", "")
		req.Header.Set("anthropic-version", anthropicVersionHeader)
	} else {
		setAIKeyHeader(req, settings, "Authorization", "Bearer ")
	}
	resp, err := aiHTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}
	var parsed modelListResponse
	if err := decodeAIResponse(resp, listURL, body, &parsed); err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("the model list at %s answered with status %d: %q", listURL, resp.StatusCode, bodyExcerpt(string(body)))
	}
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		// A name is shown in the dialog and sent back as the model; keep
		// it to one plain line.
		if name == "" || len(name) > 200 || strings.ContainsAny(name, "\r\n\t") || seen[name] {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	for _, m := range parsed.Data {
		add(m.ID)
	}
	for _, m := range parsed.Models {
		add(m.Name)
	}
	sort.Strings(names)
	if len(names) > maxListedModels {
		names = names[:maxListedModels]
	}
	return names, nil
}
