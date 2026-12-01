package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The configured address of an AI provider is the full endpoint, but people
// paste what other tools call the "base URL": http://host:8000 or
// http://host:8000/v1. Posting there reaches whatever sits at that path,
// usually a web page of a proxy or UI, and the JSON decoder then reports
// "invalid character '<'". Two deterministic helpers deal with that: the
// address is completed when it is unmistakably a base URL, and an answer
// that is not JSON is reported as what it is.

// endpointSuffix is the path of each protocol below the API root, split into
// the version prefix and the method.
func endpointSuffix(protocol string) (prefix, method string) {
	switch protocol {
	case protocolOpenAIChat:
		return "/v1", "/chat/completions"
	case protocolOpenAIResponses:
		return "/v1", "/responses"
	case protocolAnthropicMsgs:
		return "/v1", "/messages"
	case protocolOllamaChat:
		return "/api", "/chat"
	}
	return "", ""
}

// resolveAIEndpoint completes a base URL to the protocol's endpoint. Only
// two shapes are touched: no path at all, and a path that ends in the
// version prefix (/v1, /api, also below a proxy prefix such as /llm/v1).
// Every other path is taken as written.
func resolveAIEndpoint(protocol, raw string) string {
	prefix, method := endpointSuffix(protocol)
	if prefix == "" {
		return raw
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return raw
	}
	path := strings.TrimRight(u.Path, "/")
	switch {
	case path == "":
		u.Path = prefix + method
	case strings.HasSuffix(path, prefix):
		u.Path = path + method
	default:
		return raw
	}
	u.RawPath = ""
	return u.String()
}

// decodeAIResponse parses a provider answer into out. An answer that is not
// JSON names the status, the address and the start of the body instead of a
// decoder position, with a hint when it is a web page.
func decodeAIResponse(resp *http.Response, endpoint string, body []byte, out any) error {
	err := json.Unmarshal(body, out)
	if err == nil {
		return nil
	}
	status := 0
	contentType := ""
	if resp != nil {
		status = resp.StatusCode
		contentType = resp.Header.Get("Content-Type")
	}
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return fmt.Errorf("the AI endpoint %s answered with status %d and an empty body", endpoint, status)
	}
	if strings.HasPrefix(trimmed, "<") || strings.Contains(strings.ToLower(contentType), "html") {
		return fmt.Errorf("the AI endpoint %s answered with a web page instead of JSON (status %d): %q. The address must be the full API endpoint, for an OpenAI-compatible server (vLLM, LM Studio) http://host:port/v1/chat/completions with the provider \"OpenAI-compatible\"; a proxy or login page in front of the server gives the same picture", endpoint, status, bodyExcerpt(trimmed))
	}
	return fmt.Errorf("the AI endpoint %s did not answer with JSON (status %d): %q", endpoint, status, bodyExcerpt(trimmed))
}

// bodyExcerpt is the start of a body on one line.
func bodyExcerpt(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const max = 160
	if len(s) > max {
		cut := max
		for cut > 0 && s[cut]&0xC0 == 0x80 {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// aiHTTPClient sends the provider requests. Go's default client follows a
// 301/302/303 by repeating the POST as a GET without the body, which is what
// a proxy's "http to https" or "add a slash" redirect triggers; the answer is
// then a web page. Such a redirect is reported with its target instead. A
// 307/308 keeps method and body and is followed on the same host only, so
// the API key never travels to another one.
var aiHTTPClient = &http.Client{CheckRedirect: checkAIRedirect}

func checkAIRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	status := 0
	if req.Response != nil {
		status = req.Response.StatusCode
	}
	from := via[len(via)-1].URL
	sameHost := req.URL.Host == from.Host && req.URL.Scheme == from.Scheme
	if (status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect) && sameHost && len(via) < 5 {
		return nil
	}
	return errors.New("the AI endpoint redirects to " + req.URL.Redacted() + " (status " + fmt.Sprint(status) + "); enter that address as the endpoint")
}

// reservedKeyHeaders must not be chosen as the key header: they belong to
// the transport or to the request Mimir builds.
var reservedKeyHeaders = map[string]bool{
	"host": true, "content-type": true, "content-length": true, "transfer-encoding": true,
	"connection": true, "upgrade": true, "te": true, "trailer": true, "expect": true,
	"accept-encoding": true, "user-agent": true, "anthropic-version": true,
}

// validateAPIKeyHeader accepts an empty name (provider default) or a plain
// header name: letters, digits, "-" and "_", at most 64 characters.
func validateAPIKeyHeader(name string) error {
	if name == "" {
		return nil
	}
	if len(name) > 64 {
		return fmt.Errorf("API key header name is too long")
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_'
		if !ok {
			return fmt.Errorf("API key header %q may only contain letters, digits, - and _", name)
		}
	}
	if reservedKeyHeaders[strings.ToLower(name)] {
		return fmt.Errorf("API key header %q is reserved", name)
	}
	return nil
}

// setAIKeyHeader puts the API key on a request: in the configured header as
// is, otherwise in the provider's default header with its prefix. Without a
// key nothing is set.
func setAIKeyHeader(req *http.Request, settings AISettings, defaultHeader, defaultPrefix string) {
	key := strings.TrimSpace(settings.APIKey)
	if key == "" {
		return
	}
	if name := strings.TrimSpace(settings.APIKeyHeader); name != "" && validateAPIKeyHeader(name) == nil {
		req.Header.Set(name, key)
		return
	}
	req.Header.Set(defaultHeader, defaultPrefix+key)
}
