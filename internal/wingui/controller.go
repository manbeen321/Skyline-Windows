package wingui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"skyline-windows/internal/ai"
	"skyline-windows/internal/brain"
	"skyline-windows/internal/config"
	"skyline-windows/internal/core"
	"skyline-windows/internal/tools"
	"skyline-windows/internal/winplatform"
)

type pendingPrompt struct {
	id      string
	kind    string // "confirm" or "ask"
	confirm chan bool
	answer  chan string
}

// Controller owns the Skyline agent lifecycle, voice capture, settings, skills, and model detection.
// It has zero HTTP/browser dependencies and drives the native Win32 UI via OnEvent.
type Controller struct {
	Store    *config.Store
	Platform winplatform.Platform
	Toolbox  *tools.Toolbox
	Skills   *brain.SkillShelf

	eventMu sync.RWMutex
	onEvent func(core.AgentEvent)

	runMu     sync.Mutex
	runCancel context.CancelFunc
	running   bool

	promptMu sync.Mutex
	pending  *pendingPrompt

	// Optional base URL overrides for unit testing.
	GeminiBaseURL     string
	OpenRouterBaseURL string
}

func NewController(store *config.Store, plat winplatform.Platform, tb *tools.Toolbox, skills *brain.SkillShelf) *Controller {
	return &Controller{
		Store:    store,
		Platform: plat,
		Toolbox:  tb,
		Skills:   skills,
	}
}

func (c *Controller) SetEventHandler(fn func(core.AgentEvent)) {
	c.eventMu.Lock()
	c.onEvent = fn
	c.eventMu.Unlock()
}

func (c *Controller) Emit(ev core.AgentEvent) {
	if ev.Timestamp == 0 {
		ev.Timestamp = time.Now().UnixMilli()
	}
	c.eventMu.RLock()
	fn := c.onEvent
	c.eventMu.RUnlock()
	if fn != nil {
		fn(ev)
	}
}

func (c *Controller) IsRunning() bool {
	c.runMu.Lock()
	defer c.runMu.Unlock()
	return c.running
}

func (c *Controller) newClient(provider, apiKey, model string) ai.Model {
	cfg := c.Store.Get()
	if provider == "" {
		provider = cfg.Provider
	}
	if provider == config.ProviderOpenRouter {
		if strings.TrimSpace(apiKey) == "" {
			apiKey = cfg.OpenRouterAPIKey
		}
		if strings.TrimSpace(model) == "" {
			model = cfg.OpenRouterModel
		}
		cl := ai.NewOpenRouterClient(apiKey, model)
		if c.OpenRouterBaseURL != "" {
			cl.BaseURL = c.OpenRouterBaseURL
		}
		return cl
	}
	if strings.TrimSpace(apiKey) == "" {
		apiKey = cfg.GeminiAPIKey
	}
	if strings.TrimSpace(model) == "" {
		model = cfg.GeminiModel
	}
	cl := ai.NewGeminiClient(apiKey, model)
	if c.GeminiBaseURL != "" {
		cl.BaseURL = c.GeminiBaseURL
	}
	return cl
}

// DetectModels queries the provider's live model catalog for the given (or saved) API key.
func (c *Controller) DetectModels(ctx context.Context, provider, apiKey string) ([]ai.ModelInfo, error) {
	client := c.newClient(provider, apiKey, "")
	return client.ListModels(ctx)
}

// TestKey verifies the entered (or saved) API key against the selected model.
func (c *Controller) TestKey(ctx context.Context, provider, apiKey, model string) (string, error) {
	client := c.newClient(provider, apiKey, model)
	return client.TestConnection(ctx)
}

func (c *Controller) buildActiveModel() (ai.Model, error) {
	cfg := c.Store.Get()
	switch cfg.Provider {
	case config.ProviderOpenRouter:
		if cfg.OpenRouterAPIKey == "" {
			return nil, fmt.Errorf("OpenRouter API key is missing. Click Settings to add your key or switch to Google AI (Gemini).")
		}
		return c.newClient(config.ProviderOpenRouter, cfg.OpenRouterAPIKey, cfg.OpenRouterModel), nil
	default:
		if cfg.GeminiAPIKey == "" {
			return nil, fmt.Errorf("Google AI (Gemini) API key is missing. Click Settings and paste your Google AI Studio key.")
		}
		return c.newClient(config.ProviderGemini, cfg.GeminiAPIKey, cfg.GeminiModel), nil
	}
}

func (c *Controller) StartRequest(request string) error {
	request = strings.TrimSpace(request)
	if request == "" {
		return fmt.Errorf("enter a request first")
	}
	model, err := c.buildActiveModel()
	if err != nil {
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: err.Error()})
		c.Emit(core.AgentEvent{Type: "error", Text: err.Error()})
		return err
	}

	c.StopActiveRun()

	ctx, cancel := context.WithCancel(context.Background())
	c.runMu.Lock()
	c.runCancel = cancel
	c.running = true
	c.runMu.Unlock()

	cfg := c.Store.Get()
	ag := &brain.Agent{
		Model:     model,
		Reader:    c.Platform,
		Performer: c.Platform,
		Tools:     c.Toolbox,
		Safety:    brain.NewSafetyGate(cfg.ExcludedApps),
		Skills:    c.Skills,
		Config: brain.AgentConfig{
			MaxSteps:       cfg.MaxSteps,
			AutoScreenshot: cfg.AutoScreenshot,
			Preferences:    cfg.Preferences,
		},
		Confirm: c.waitConfirm,
		Ask:     c.waitAsk,
		Emit:    c.Emit,
	}

	go func() {
		defer func() {
			cancel()
			c.runMu.Lock()
			c.running = false
			c.runMu.Unlock()
		}()
		ag.Run(ctx, request)
	}()
	return nil
}

func (c *Controller) StopActiveRun() {
	c.runMu.Lock()
	cancel := c.runCancel
	c.runCancel = nil
	c.running = false
	c.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.cancelPendingPrompt()
}

func (c *Controller) ReplyPrompt(approved bool, answer string) {
	c.promptMu.Lock()
	p := c.pending
	c.promptMu.Unlock()
	if p == nil {
		return
	}
	if p.kind == "confirm" {
		select {
		case p.confirm <- approved:
		default:
		}
		return
	}
	if !approved {
		c.cancelPendingPrompt()
		return
	}
	select {
	case p.answer <- strings.TrimSpace(answer):
	default:
	}
}

func (c *Controller) waitConfirm(ctx context.Context, question string) bool {
	id := fmt.Sprintf("c-%d", time.Now().UnixNano())
	p := &pendingPrompt{id: id, kind: "confirm", confirm: make(chan bool, 1)}
	c.promptMu.Lock()
	c.pending = p
	c.promptMu.Unlock()
	defer c.clearPending(id)

	c.Emit(core.AgentEvent{Type: "confirm", Mood: core.MoodAsking, Text: question, PromptID: id})
	select {
	case <-ctx.Done():
		return false
	case ok := <-p.confirm:
		return ok
	case <-time.After(2 * time.Minute):
		return false
	}
}

func (c *Controller) waitAsk(ctx context.Context, question string) (string, bool) {
	id := fmt.Sprintf("a-%d", time.Now().UnixNano())
	p := &pendingPrompt{id: id, kind: "ask", answer: make(chan string, 1)}
	c.promptMu.Lock()
	c.pending = p
	c.promptMu.Unlock()
	defer c.clearPending(id)

	c.Emit(core.AgentEvent{Type: "ask", Mood: core.MoodAsking, Text: question, PromptID: id})
	select {
	case <-ctx.Done():
		return "", false
	case ans, ok := <-p.answer:
		return ans, ok
	case <-time.After(2 * time.Minute):
		return "", false
	}
}

func (c *Controller) clearPending(id string) {
	c.promptMu.Lock()
	if c.pending != nil && c.pending.id == id {
		c.pending = nil
	}
	c.promptMu.Unlock()
}

func (c *Controller) cancelPendingPrompt() {
	c.promptMu.Lock()
	p := c.pending
	c.pending = nil
	c.promptMu.Unlock()
	if p != nil {
		if p.confirm != nil {
			select {
			case p.confirm <- false:
			default:
			}
		}
		if p.answer != nil {
			close(p.answer)
		}
	}
}

// ToggleVoice starts or stops Windows WinMM microphone recording and sends audio to Gemini.
func (c *Controller) ToggleVoice() {
	rec := c.Platform.Recorder()
	if rec == nil {
		c.Emit(core.AgentEvent{Type: "error", Text: "Microphone recorder is unavailable."})
		return
	}
	if rec.IsRecording() {
		go func() {
			wav, err := rec.Stop()
			if err != nil {
				c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: err.Error()})
				c.Emit(core.AgentEvent{Type: "error", Text: err.Error()})
				return
			}
			c.transcribeAndRun(wav)
		}()
		return
	}

	c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodListening, Text: "Listening… click Stop Mic or press hotkey when finished"})
	if err := rec.Start(func(level float64) {
		c.Emit(core.AgentEvent{Type: "audio_level", AudioLevel: level})
	}); err != nil {
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: err.Error()})
		c.Emit(core.AgentEvent{Type: "error", Text: err.Error()})
	}
}

func (c *Controller) transcribeAndRun(wav []byte) {
	if len(wav) < 1000 {
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodIdle, Text: "Ready"})
		return
	}
	cfg := c.Store.Get()
	if cfg.GeminiAPIKey == "" {
		msg := "Voice transcription uses Google AI (Gemini). Add your Google AI API key in Settings to use voice."
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: msg})
		c.Emit(core.AgentEvent{Type: "error", Text: msg})
		return
	}
	c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodThinking, Text: "Transcribing voice with Gemini…"})
	gem := ai.NewGeminiClient(cfg.GeminiAPIKey, cfg.GeminiModel)
	if c.GeminiBaseURL != "" {
		gem.BaseURL = c.GeminiBaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	text, err := gem.TranscribeWAV(ctx, wav)
	if err != nil {
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: err.Error()})
		c.Emit(core.AgentEvent{Type: "error", Text: err.Error()})
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodIdle, Text: "Didn't catch any speech."})
		return
	}
	c.Emit(core.AgentEvent{Type: "transcript", Text: text})
	if strings.EqualFold(text, "stop") || strings.EqualFold(text, "stop.") {
		c.StopActiveRun()
		c.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped by voice"})
		return
	}
	_ = c.StartRequest(text)
}

// SaveCustomSkill writes a user markdown skill into %APPDATA%\Skyline\skills\.
func (c *Controller) SaveCustomSkill(name, desc, words, body string) (string, error) {
	safeName := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.TrimSpace(name))
	if safeName == "" {
		return "", fmt.Errorf("skill name is required")
	}
	if strings.TrimSpace(body) == "" {
		return "", fmt.Errorf("skill instructions are required")
	}
	content := fmt.Sprintf("---\nname: %s\ndescription: %s\nwords: %s\n---\n%s\n",
		safeName, strings.TrimSpace(desc), strings.TrimSpace(words), strings.TrimSpace(body))
	path := filepath.Join(c.Store.SkillsDir(), safeName+".md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
