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
	"regexp"
	"sort"
	"strings"
	"time"
)

const DefaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"

var userIDRe = regexp.MustCompile(`"user_id":"[^"]*"`)

// OpenRouterClient streams chat completions from OpenRouter with data_collection: deny,
// matching Skyline's Sources/SkyBrain/OpenRouter.swift.
type OpenRouterClient struct {
	APIKey     string
	ModelName  string
	BaseURL    string
	HTTPClient *http.Client
}

func NewOpenRouterClient(apiKey, model string) *OpenRouterClient {
	if strings.TrimSpace(model) == "" {
		model = "z-ai/glm-5.3-flash"
	}
	return &OpenRouterClient{
		APIKey:    strings.TrimSpace(apiKey),
		ModelName: strings.TrimSpace(model),
		BaseURL:   DefaultOpenRouterBaseURL,
		HTTPClient: &http.Client{
			Timeout: 90 * time.Second,
		},
	}
}

func (c *OpenRouterClient) Name() string {
	return "OpenRouter (" + c.ModelName + ")"
}

func (c *OpenRouterClient) baseURL() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return DefaultOpenRouterBaseURL
}

func (c *OpenRouterClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 90 * time.Second}
}

func (c *OpenRouterClient) Stream(ctx context.Context, prompt Prompt, onEvent func(StreamEvent)) error {
	if c.APIKey == "" {
		return fmt.Errorf("OpenRouter API key is not configured")
	}

	userContent := []map[string]any{
		{"type": "text", "text": prompt.User},
	}
	if len(prompt.JPEG) > 0 {
		userContent = append(userContent, map[string]any{
			"type": "image_url",
			"image_url": map[string]any{
				"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(prompt.JPEG),
			},
		})
	}

	maxTok := prompt.MaxTokens
	if maxTok <= 0 {
		maxTok = 1500
	}

	body := map[string]any{
		"model":      c.ModelName,
		"stream":     true,
		"max_tokens": maxTok,
		"provider": map[string]any{
			"data_collection": "deny",
			"sort":            "latency",
		},
		"messages": []map[string]any{
			{"role": "system", "content": prompt.System},
			{"role": "user", "content": userContent},
		},
	}

	bodyBytes, err := json.Marshal(body)
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL()+"/chat/completions", bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Title", "Skyline Windows")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("OpenRouter request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		safe := userIDRe.ReplaceAllString(string(errBody), `"user_id":"removed"`)
		return fmt.Errorf("OpenRouter HTTP %d: %s", resp.StatusCode, strings.TrimSpace(safe))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	var finishReason string
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			continue
		}
		var chunk struct {
			Provider string `json:"provider"`
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				Cost                    float64 `json:"cost"`
				PromptTokens            int     `json:"prompt_tokens"`
				CompletionTokens        int     `json:"completion_tokens"`
				CompletionTokensDetails *struct {
					ReasoningTokens int `json:"reasoning_tokens"`
				} `json:"completion_tokens_details"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil {
			return fmt.Errorf("OpenRouter error: %s", chunk.Error.Message)
		}
		if len(chunk.Choices) > 0 {
			ch := chunk.Choices[0]
			if ch.FinishReason != "" {
				finishReason = ch.FinishReason
			}
			if ch.Delta.Content != "" {
				onEvent(StreamEvent{Text: ch.Delta.Content})
			}
		}
		if chunk.Usage != nil {
			reasonTok := 0
			if chunk.Usage.CompletionTokensDetails != nil {
				reasonTok = chunk.Usage.CompletionTokensDetails.ReasoningTokens
			}
			onEvent(StreamEvent{
				IsUsage:         true,
				CostUSD:         chunk.Usage.Cost,
				Provider:        chunk.Provider,
				PromptTokens:    chunk.Usage.PromptTokens,
				OutputTokens:    chunk.Usage.CompletionTokens,
				ReasoningTokens: reasonTok,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("OpenRouter stream interrupted: %w", err)
	}
	if prompt.Strict && finishReason != "" && finishReason != "stop" {
		return fmt.Errorf("OpenRouter reply was cut short (%s)", finishReason)
	}
	return nil
}

func (c *OpenRouterClient) TestConnection(ctx context.Context) (string, error) {
	if c.APIKey == "" {
		return "", fmt.Errorf("enter an OpenRouter API key first")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+"/auth/key", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("connection failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return fmt.Sprintf("Connected to OpenRouter (%s)", c.ModelName), nil
}

// ListModels fetches the live catalog of OpenRouter models using the user's API key.
func (c *OpenRouterClient) ListModels(ctx context.Context) ([]ModelInfo, error) {
	if c.APIKey == "" {
		return nil, fmt.Errorf("enter an OpenRouter API key first")
	}
	// Validate the key first so invalid keys report an auth error immediately.
	if _, err := c.TestConnection(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("OpenRouter models request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var parsed struct {
		Data []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Description   string `json:"description"`
			ContextLength int    `json:"context_length"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse OpenRouter models: %w", err)
	}

	out := make([]ModelInfo, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.ID == "" {
			continue
		}
		disp := strings.TrimSpace(m.Name)
		if disp == "" {
			disp = m.ID
		}
		out = append(out, ModelInfo{
			ID:               m.ID,
			DisplayName:      disp,
			Description:      strings.TrimSpace(m.Description),
			InputLimit:       m.ContextLength,
			IsLive:           strings.Contains(strings.ToLower(m.ID), "live"),
			SupportsGenerate: true,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
