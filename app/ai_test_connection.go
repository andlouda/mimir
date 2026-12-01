package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// aiTestPrompt is everything the connection test sends: a fixed sentence, no
// terminal output, no user text. It therefore needs no masking and is safe
// for every provider.
const aiTestPrompt = "Connection test. Reply with the single word OK."

// aiTestResult is what the settings dialog shows after "Test connection".
// A failed test is a result, not an error: the dialog shows why.
type aiTestResult struct {
	OK         bool   `json:"ok"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Endpoint   string `json:"endpoint"`
	KeyHeader  string `json:"keyHeader,omitempty"`
	KeySent    bool   `json:"keySent"`
	DurationMs int64  `json:"durationMs"`
	Reply      string `json:"reply,omitempty"`
	Error      string `json:"error,omitempty"`
	// Models are the names the server offers, for the dialog's selection.
	// The list is asked for first and is there even when the test itself
	// fails, e.g. because no model is chosen yet. ModelsError says why a
	// list is missing; it does not make the test fail.
	Models      []string `json:"models,omitempty"`
	ModelsError string   `json:"modelsError,omitempty"`
	// ModelUnknown: the server has a list and the chosen model is not on it.
	ModelUnknown bool `json:"modelUnknown,omitempty"`
}

// TestAISettingsJSON sends one fixed prompt with the settings as they stand
// in the dialog, saved or not, and reports what came back. Nothing is
// stored. An empty apiKey means the stored key, as when saving.
func (a *App) TestAISettingsJSON(settingsJSON string) (string, error) {
	if a.apiLimiter != nil {
		if err := a.apiLimiter.allow("ask_ai"); err != nil {
			return "", err
		}
	}
	var settings AISettings
	if err := json.Unmarshal([]byte(settingsJSON), &settings); err != nil {
		return "", fmt.Errorf("failed to parse AI settings: %w", err)
	}
	headerName := strings.TrimSpace(settings.APIKeyHeader)

	a.aiMu.Lock()
	current := a.aiSettings
	a.aiMu.Unlock()
	// The key: what the dialog holds; otherwise the stored key, but only for
	// the provider it was saved for, so it is never sent to a different one
	// because the dialog shows another selection; otherwise the environment
	// fallback normalizeAISettings applies, as a saved configuration would.
	if settings.ClearAPIKey {
		settings.APIKey = ""
	}
	typed := strings.TrimSpace(settings.APIKey) != ""
	settings = normalizeAISettings(settings)
	if !typed && !settings.ClearAPIKey && settings.Provider == providerDescriptor(current.Provider).ID {
		if stored := strings.TrimSpace(current.APIKey); stored != "" {
			settings.APIKey = stored
		}
	}

	desc := providerDescriptor(settings.Provider)
	result := aiTestResult{
		Provider: desc.ID,
		Model:    settings.Model,
		Endpoint: resolveAIEndpoint(desc.Protocol, settings.BaseURL),
		KeySent:  strings.TrimSpace(settings.APIKey) != "",
	}
	if result.KeySent {
		result.KeyHeader = aiKeyHeaderName(desc.Protocol, settings)
	}
	fail := func(err error) (string, error) {
		result.Error = err.Error()
		return encodeAITestResult(result)
	}
	if err := validateAPIKeyHeader(headerName); err != nil {
		return fail(err)
	}
	if err := validateAIBaseURL(settings.BaseURL, result.KeySent); err != nil {
		return fail(err)
	}
	if models, err := a.listAIModels(settings); err != nil {
		result.ModelsError = err.Error()
	} else {
		result.Models = models
	}
	if strings.TrimSpace(settings.Model) == "" {
		return fail(fmt.Errorf("no model name is set"))
	}
	if len(result.Models) > 0 {
		result.ModelUnknown = true
		for _, m := range result.Models {
			if m == settings.Model {
				result.ModelUnknown = false
				break
			}
		}
	}

	started := time.Now()
	reply, err := a.callAIProvider(settings, aiTestPrompt)
	result.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		return fail(err)
	}
	result.OK = true
	result.Reply = bodyExcerpt(reply)
	return encodeAITestResult(result)
}

// aiKeyHeaderName is the header the key travels in, for display.
func aiKeyHeaderName(protocol string, settings AISettings) string {
	if name := strings.TrimSpace(settings.APIKeyHeader); name != "" && validateAPIKeyHeader(name) == nil {
		return name
	}
	if protocol == protocolAnthropicMsgs {
		return "x-api-key"
	}
	return "Authorization: Bearer"
}

func encodeAITestResult(r aiTestResult) (string, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
