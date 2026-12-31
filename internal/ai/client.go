package ai

import "context"

// Prompt holds one turn's system instructions, user text, and optional window screenshot.
type Prompt struct {
	System    string
	User      string
	JPEG      []byte
	MaxTokens int
	Strict    bool
}

// StreamEvent represents either a streamed text chunk or final usage metadata.
type StreamEvent struct {
	Text            string
	IsUsage         bool
	CostUSD         float64
	Provider        string
	PromptTokens    int
	OutputTokens    int
	ReasoningTokens int
}

// ModelInfo describes a model dynamically detected from the user's API key.
type ModelInfo struct {
	ID               string   `json:"id"`
	DisplayName      string   `json:"display_name"`
	Description      string   `json:"description,omitempty"`
	Methods          []string `json:"methods,omitempty"`
	InputLimit       int      `json:"input_limit,omitempty"`
	IsLive           bool     `json:"is_live,omitempty"`
	SupportsGenerate bool     `json:"supports_generate"`
}

// Model is the interface implemented by both Google AI (Gemini) and OpenRouter clients.
type Model interface {
	Name() string
	Stream(ctx context.Context, prompt Prompt, onEvent func(StreamEvent)) error
	TestConnection(ctx context.Context) (string, error)
	ListModels(ctx context.Context) ([]ModelInfo, error)
}

// AudioTranscriber is implemented by models that can natively transcribe WAV audio (Google Gemini).
type AudioTranscriber interface {
	TranscribeWAV(ctx context.Context, wavData []byte) (string, error)
}
