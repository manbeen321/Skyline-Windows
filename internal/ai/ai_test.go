package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGeminiStreamAndSkipThoughts(t *testing.T) {
	var receivedKey string
	var receivedBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedKey = r.Header.Get("x-goog-api-key")
		_ = json.NewDecoder(r.Body).Decode(&receivedBody)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"candidates":[{"content":{"parts":[{"text":"internal thinking","thought":true},{"text":"press 5;\n"}]}}]}`)
		fmt.Fprintln(w, `data: {"candidates":[{"content":{"parts":[{"text":"done \"Clicked\";"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":12,"thoughtsTokenCount":30}}`)
	}))
	defer srv.Close()

	client := NewGeminiClient("test-gemini-key", "gemini-2.5-flash")
	client.BaseURL = srv.URL

	var sb strings.Builder
	var gotUsage StreamEvent
	err := client.Stream(context.Background(), Prompt{
		System: "You operate Windows.",
		User:   "Click Save",
		JPEG:   []byte{0xFF, 0xD8, 0xFF},
		Strict: true,
	}, func(ev StreamEvent) {
		if ev.IsUsage {
			gotUsage = ev
		} else {
			sb.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatalf("Stream error: %v", err)
	}
	if receivedKey != "test-gemini-key" {
		t.Fatalf("expected API key header, got %q", receivedKey)
	}
	if got := sb.String(); got != "press 5;\ndone \"Clicked\";" {
		t.Fatalf("unexpected text (thought should be skipped): %q", got)
	}
	if gotUsage.PromptTokens != 120 || gotUsage.ReasoningTokens != 30 {
		t.Fatalf("unexpected usage: %+v", gotUsage)
	}
}

func TestGeminiStrictCutShort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"candidates":[{"content":{"parts":[{"text":"press 5"}]},"finishReason":"MAX_TOKENS"}]}`)
	}))
	defer srv.Close()

	client := NewGeminiClient("k", "gemini-2.5-flash")
	client.BaseURL = srv.URL
	err := client.Stream(context.Background(), Prompt{User: "hi", Strict: true}, func(StreamEvent) {})
	if err == nil || !strings.Contains(err.Error(), "MAX_TOKENS") {
		t.Fatalf("expected MAX_TOKENS error, got %v", err)
	}
}

func TestGeminiTranscribeWAV(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"candidates":[{"content":{"parts":[{"text":"open notepad and write hello"}]}}]}`)
	}))
	defer srv.Close()

	client := NewGeminiClient("k", "gemini-2.5-flash")
	client.BaseURL = srv.URL
	text, err := client.TranscribeWAV(context.Background(), []byte("RIFF....WAVE"))
	if err != nil {
		t.Fatalf("TranscribeWAV error: %v", err)
	}
	if text != "open notepad and write hello" {
		t.Fatalf("got %q", text)
	}
}

func TestOpenRouterStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer or-key" {
			t.Errorf("missing bearer header")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"open \"Notepad\";"}}]}`)
		fmt.Fprintln(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"cost":0.001,"prompt_tokens":50,"completion_tokens":5}}`)
		fmt.Fprintln(w, `data: [DONE]`)
	}))
	defer srv.Close()

	client := NewOpenRouterClient("or-key", "z-ai/glm-5.3-flash")
	client.BaseURL = srv.URL

	var sb strings.Builder
	var cost float64
	err := client.Stream(context.Background(), Prompt{System: "sys", User: "open notepad", Strict: true}, func(ev StreamEvent) {
		if ev.IsUsage {
			cost = ev.CostUSD
		} else {
			sb.WriteString(ev.Text)
		}
	})
	if err != nil {
		t.Fatalf("Stream error: %v", err)
	}
	if sb.String() != `open "Notepad";` {
		t.Fatalf("unexpected text: %q", sb.String())
	}
	if cost != 0.001 {
		t.Fatalf("unexpected cost: %v", cost)
	}
}

func TestGeminiListModelsPaginationAndLive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "my-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("pageToken") == "" {
			fmt.Fprintln(w, `{"models":[
				{"name":"models/gemini-2.5-flash","displayName":"Gemini 2.5 Flash","inputTokenLimit":1048576,"supportedGenerationMethods":["generateContent"]},
				{"name":"models/text-embedding-004","displayName":"Embedding","supportedGenerationMethods":["embedContent"]}
			],"nextPageToken":"p2"}`)
			return
		}
		fmt.Fprintln(w, `{"models":[
			{"name":"models/gemini-4.0-live","displayName":"Gemini 4 Live","inputTokenLimit":2000000,"supportedGenerationMethods":["generateContent","bidiGenerateContent"]}
		]}`)
	}))
	defer srv.Close()

	c := NewGeminiClient("my-key", "")
	c.BaseURL = srv.URL
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels error: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 non-embedding models across 2 pages, got %d: %+v", len(models), models)
	}
	if models[0].ID != "gemini-4.0-live" || !models[0].IsLive {
		t.Fatalf("expected gemini-4.0-live sorted first and marked IsLive, got %+v", models[0])
	}
	if models[1].ID != "gemini-2.5-flash" {
		t.Fatalf("expected gemini-2.5-flash second, got %+v", models[1])
	}
}

func TestOpenRouterListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/auth/key" {
			fmt.Fprintln(w, `{"data":{"label":"ok"}}`)
			return
		}
		fmt.Fprintln(w, `{"data":[{"id":"google/gemini-2.5-flash","name":"Gemini 2.5 Flash","context_length":1000000},{"id":"z-ai/glm-5.3-flash","name":"GLM 5.3 Flash","context_length":128000}]}`)
	}))
	defer srv.Close()

	c := NewOpenRouterClient("or-key", "")
	c.BaseURL = srv.URL
	models, err := c.ListModels(context.Background())
	if err != nil {
		t.Fatalf("ListModels error: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(models))
	}
}

