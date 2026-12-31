package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const DefaultGeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta"

// GeminiClient talks directly to the Google AI (Gemini) REST API with SSE streaming,
// multimodal JPEG vision, and native WAV audio transcription.
type GeminiClient struct {
	APIKey     string
	ModelName  string
	BaseURL    string
	HTTPClient *http.Client
}

func NewGeminiClient(apiKey, model string) *GeminiClient {
	if strings.TrimSpace(model) == "" {
		model = "gemini-2.5-flash"
	}
	return &GeminiClient{
		APIKey:    strings.TrimSpace(apiKey),
		ModelName: strings.TrimSpace(model),
		BaseURL:   DefaultGeminiBaseURL,
		HTTPClient: &http.Client{
			Timeout: 90 * time.Second,
		},
	}
}

func (c *GeminiClient) Name() string {
	return "Google AI (" + c.ModelName + ")"
}

func (c *GeminiClient) baseURL() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return DefaultGeminiBaseURL
}

func (c *GeminiClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 90 * time.Second}
}

type geminiRequest struct {
	SystemInstruction *geminiContent  `json:"system_instruction,omitempty"`
	Contents          []geminiContent `json:"contents"`
	GenerationConfig  *geminiGenCfg   `json:"generationConfig,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	Thought    bool              `json:"thought,omitempty"`
	InlineData *geminiInlineData `json:"inline_data,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

type geminiGenCfg struct {
	MaxOutputTokens int     `json:"maxOutputTokens,omitempty"`
	Temperature     float64 `json:"temperature"`
}

type geminiStreamChunk struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		ThoughtsTokenCount   int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

// Stream sends a prompt (with optional JPEG screenshot) to Gemini and streams text chunks via SSE.
func (c *GeminiClient) Stream(ctx context.Context, prompt Prompt, onEvent func(StreamEvent)) error {
	if c.APIKey == "" {
		return fmt.Errorf("Google AI API key is not configured")
	}

	parts := []geminiPart{{Text: prompt.User}}
	if len(prompt.JPEG) > 0 {
		parts = append(parts, geminiPart{
			InlineData: &geminiInlineData{
				MimeType: "image/jpeg",
				Data:     base64.StdEncoding.EncodeToString(prompt.JPEG),
			},
		})
	}

	maxTok := prompt.MaxTokens
	if maxTok <= 0 {
		maxTok = 1500
	}

	payload := geminiRequest{
		Contents: []geminiContent{
			{Role: "user", Parts: parts},
		},
		GenerationConfig: &geminiGenCfg{
			MaxOutputTokens: maxTok,
			Temperature:     0.2,
		},
	}
	if prompt.System != "" {
		payload.SystemInstruction = &geminiContent{
			Parts: []geminiPart{{Text: prompt.System}},
		}
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/models/%s:streamGenerateContent?alt=sse", c.baseURL(), url.PathEscape(c.ModelName))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("Google AI request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("Google AI HTTP %d: %s", resp.StatusCode, extractGeminiError(errBody))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var finishReason string
	var lastPromptTok, lastOutTok, lastThoughtTok int

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk geminiStreamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			return fmt.Errorf("Google AI error (%s): %s", chunk.Error.Status, chunk.Error.Message)
		}
		if len(chunk.Candidates) > 0 {
			cand := chunk.Candidates[0]
			if cand.FinishReason != "" {
				finishReason = cand.FinishReason
			}
			for _, p := range cand.Content.Parts {
				// Skip internal reasoning/thought parts so only final action lines hit the parser.
				if p.Thought || p.Text == "" {
					continue
				}
				onEvent(StreamEvent{Text: p.Text})
			}
		}
		if chunk.UsageMetadata != nil {
			lastPromptTok = chunk.UsageMetadata.PromptTokenCount
			lastOutTok = chunk.UsageMetadata.CandidatesTokenCount
			lastThoughtTok = chunk.UsageMetadata.ThoughtsTokenCount
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("Google AI stream interrupted: %w", err)
	}

	if lastPromptTok > 0 || lastOutTok > 0 {
		onEvent(StreamEvent{
			IsUsage:         true,
			Provider:        "google-ai",
			PromptTokens:    lastPromptTok,
			OutputTokens:    lastOutTok,
			ReasoningTokens: lastThoughtTok,
		})
	}

	if prompt.Strict && finishReason != "" && finishReason != "STOP" {
		return fmt.Errorf("Google AI reply was cut short (%s)", finishReason)
	}
	return nil
}

// TranscribeWAV sends recorded 16kHz PCM WAV microphone audio directly to Gemini for verbatim transcription.
func (c *GeminiClient) TranscribeWAV(ctx context.Context, wavData []byte) (string, error) {
	if c.APIKey == "" {
		return "", fmt.Errorf("Google AI API key is not configured")
	}
	if len(wavData) == 0 {
		return "", nil
	}

	payload := geminiRequest{
		Contents: []geminiContent{
			{
				Role: "user",
				Parts: []geminiPart{
					{Text: "Transcribe the spoken user command in this audio verbatim into plain text. Return ONLY the transcribed words, with no quotes, no commentary, and no markdown. If there is only silence or background noise with no speech, return an empty response."},
					{InlineData: &geminiInlineData{
						MimeType: "audio/wav",
						Data:     base64.StdEncoding.EncodeToString(wavData),
					}},
				},
			},
		},
		GenerationConfig: &geminiGenCfg{
			MaxOutputTokens: 512,
			Temperature:     0.0,
		},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("%s/models/%s:generateContent", c.baseURL(), url.PathEscape(c.ModelName))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("Google AI audio request failed: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google AI HTTP %d: %s", resp.StatusCode, extractGeminiError(raw))
	}

	var parsed geminiStreamChunk
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("failed to decode Google AI audio response: %w", err)
	}
	if len(parsed.Candidates) == 0 {
		return "", nil
	}
	var sb strings.Builder
	for _, p := range parsed.Candidates[0].Content.Parts {
		if !p.Thought {
			sb.WriteString(p.Text)
		}
	}
	return strings.TrimSpace(sb.String()), nil
}

// TestConnection verifies the Google AI API key and checks that the configured model is accessible.
func (c *GeminiClient) TestConnection(ctx context.Context) (string, error) {
	if c.APIKey == "" {
		return "", fmt.Errorf("enter a Google AI API key first")
	}
	endpoint := fmt.Sprintf("%s/models/%s", c.baseURL(), url.PathEscape(c.ModelName))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("x-goog-api-key", c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("connection failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, extractGeminiError(raw))
	}
	var info struct {
		DisplayName string `json:"displayName"`
		Name        string `json:"name"`
	}
	_ = json.Unmarshal(raw, &info)
	if info.DisplayName != "" {
		return fmt.Sprintf("Connected to %s (%s)", info.DisplayName, c.ModelName), nil
	}
	return fmt.Sprintf("Connected to Google AI (%s)", c.ModelName), nil
}

// ListModels queries Google AI's /v1beta/models endpoint (with pagination) to auto-detect
// every model available for the user's API key (including Gemini, Live, Flash, Pro, etc.).
func (c *GeminiClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	if c.APIKey == "" {
		return nil, fmt.Errorf("enter a Google AI API key first")
	}

	var all []ModelInfo
	pageToken := ""
	for page := 0; page < 5; page++ {
		endpoint := fmt.Sprintf("%s/models?pageSize=200", c.baseURL())
		if pageToken != "" {
			endpoint += "&pageToken=" + url.QueryEscape(pageToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-goog-api-key", c.APIKey)

		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("Google AI models request failed: %w", err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, extractGeminiError(raw))
		}

		var parsed struct {
			Models []struct {
				Name                       string   `json:"name"`
				DisplayName                string   `json:"displayName"`
				Description                string   `json:"description"`
				InputTokenLimit            int      `json:"inputTokenLimit"`
				SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, fmt.Errorf("failed to parse models list: %w", err)
		}

		for _, m := range parsed.Models {
			id := strings.TrimPrefix(m.Name, "models/")
			if id == "" {
				continue
			}
			supportsGen := false
			isLive := strings.Contains(strings.ToLower(id), "live") || strings.Contains(strings.ToLower(m.DisplayName), "live")
			for _, meth := range m.SupportedGenerationMethods {
				if meth == "generateContent" {
					supportsGen = true
				}
				if meth == "bidiGenerateContent" {
					isLive = true
				}
			}
			// Include every conversational/generation/live model (skip pure embedding/aqa-only entries unless named gemini)
			if !supportsGen && !isLive {
				continue
			}
			disp := strings.TrimSpace(m.DisplayName)
			if disp == "" {
				disp = id
			}
			all = append(all, ModelInfo{
				ID:               id,
				DisplayName:      disp,
				Description:      strings.TrimSpace(m.Description),
				Methods:          m.SupportedGenerationMethods,
				InputLimit:       m.InputTokenLimit,
				IsLive:           isLive,
				SupportsGenerate: supportsGen,
			})
		}

		if parsed.NextPageToken == "" {
			break
		}
		pageToken = parsed.NextPageToken
	}

	// Sort newest/most relevant Gemini models first, then alphabetically descending so higher versions (4 > 3 > 2.5 > 2.0 > 1.5) float to top.
	sort.Slice(all, func(i, j int) bool {
		gi := strings.HasPrefix(strings.ToLower(all[i].ID), "gemini")
		gj := strings.HasPrefix(strings.ToLower(all[j].ID), "gemini")
		if gi != gj {
			return gi
		}
		return all[i].ID > all[j].ID
	})
	return all, nil
}

func extractGeminiError(raw []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	s := strings.TrimSpace(string(raw))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
