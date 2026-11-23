package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func jsonResponse(status int, payload any) *http.Response {
	b, _ := json.Marshal(payload)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(string(b))),
	}
}

func TestExpandKeywordsWithOllama_SendsThinkFalseAndParsesFences(t *testing.T) {
	var capturedReq ollamaChatRequest

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/chat" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if err := json.NewDecoder(r.Body).Decode(&capturedReq); err != nil {
				t.Fatalf("decode request: %v", err)
			}
			return jsonResponse(http.StatusOK, ollamaChatResponse{
				Message: ollamaChatMessage{
					Role: "assistant",
					Content: "<think>internal reasoning</think>\n```json\n" +
						`["non-fast-forward", "force push", "history rewrite", "git rebase", "non-fast-forward"]` +
						"\n```",
				},
			}), nil
		}),
	}

	cfg := config.EffectiveOllamaConfig{
		URL:           "http://127.0.0.1:11434",
		Model:         "openbmb/minicpm5:q8_0",
		Thinking:      false,
		TimeoutSec:    5,
		FuzzyMaxTerms: 3,
	}

	terms, err := expandKeywordsWithOllama(context.Background(), client, cfg, "history rewrite")
	if err != nil {
		t.Fatalf("expandKeywordsWithOllama failed: %v", err)
	}

	if capturedReq.Think {
		t.Fatalf("expected Think=false in Ollama request, got true")
	}
	if capturedReq.Stream {
		t.Fatalf("expected Stream=false in Ollama request, got true")
	}
	if capturedReq.Model != "openbmb/minicpm5:q8_0" {
		t.Fatalf("unexpected model: %q", capturedReq.Model)
	}

	expected := []string{"history rewrite", "non-fast-forward", "force push", "git rebase"}
	if len(terms) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, terms)
	}
	for i := range expected {
		if terms[i] != expected[i] {
			t.Fatalf("term[%d]: expected %q, got %q", i, expected[i], terms[i])
		}
	}
}

func TestExpandKeywordsWithOllama_MissingModelPromptsAvailable(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/tags" {
				t.Fatalf("expected /api/tags, got %s", r.URL.Path)
			}
			return jsonResponse(http.StatusOK, map[string]any{
				"models": []map[string]string{
					{"name": "openbmb/minicpm5:q8_0"},
					{"name": "qwen3:8b"},
				},
			}), nil
		}),
	}

	cfg := config.EffectiveOllamaConfig{
		URL:        "http://127.0.0.1:11434",
		Model:      "",
		TimeoutSec: 5,
	}

	_, err := expandKeywordsWithOllama(context.Background(), client, cfg, "auth bug")
	if err == nil {
		t.Fatal("expected error when ollama-model is unconfigured")
	}
	msg := err.Error()
	if !strings.Contains(msg, "am config ollama-model") {
		t.Fatalf("expected setup instruction in error, got: %s", msg)
	}
	if !strings.Contains(msg, "openbmb/minicpm5:q8_0") || !strings.Contains(msg, "qwen3:8b") {
		t.Fatalf("expected available models in error, got: %s", msg)
	}
}

func TestExpandKeywordsWithOllama_UnreachableErrors(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return nil, errors.New("connection refused")
		}),
	}

	cfg := config.EffectiveOllamaConfig{
		URL:        "http://127.0.0.1:11434",
		Model:      "openbmb/minicpm5:q8_0",
		TimeoutSec: 2,
	}

	_, err := expandKeywordsWithOllama(context.Background(), client, cfg, "pdf extract")
	if err == nil {
		t.Fatal("expected error when Ollama is unreachable")
	}
}

func TestFuzzyScanFile_MultiTermSinglePass(t *testing.T) {
	tmp := t.TempDir()
	fpath := filepath.Join(tmp, "session.jsonl")
	content := strings.Join([]string{
		`{"msg": "unrelated setup line"}`,
		`{"msg": "git push rejected non-fast-forward"}`,
		`{"msg": "considering force push after history rewrite"}`,
		`{"msg": "another non-fast-forward check"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(fpath, []byte(content), 0644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	terms := []string{"history rewrite", "non-fast-forward", "force push"}
	lowerTerms := []string{"history rewrite", "non-fast-forward", "force push"}

	matches, total, hitTerms := fuzzyScanFile(fpath, terms, lowerTerms, 2, 40)
	if total != 3 {
		t.Fatalf("expected 3 total matching lines, got %d", total)
	}
	if len(matches) != 2 {
		t.Fatalf("expected max 2 snippets, got %d", len(matches))
	}
	if len(hitTerms) != 3 {
		t.Fatalf("expected all 3 terms hit, got %v", hitTerms)
	}
}
