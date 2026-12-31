package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const (
	ProviderGemini     = "gemini"
	ProviderOpenRouter = "openrouter"
)

// Config holds user preferences and encrypted API keys.
type Config struct {
	Provider        string   `json:"provider"`
	GeminiModel     string   `json:"gemini_model"`
	OpenRouterModel string   `json:"openrouter_model"`
	GeminiKeyEnc    string   `json:"gemini_key_enc,omitempty"`
	OpenRouterKeyEnc string  `json:"openrouter_key_enc,omitempty"`
	Hotkey          string   `json:"hotkey"`
	DoubleEscStop   bool     `json:"double_esc_stop"`
	Preferences     string   `json:"preferences"`
	ExcludedApps    []string `json:"excluded_apps"`
	MaxSteps        int      `json:"max_steps"`
	AutoScreenshot  bool     `json:"auto_screenshot"`

	// Runtime decrypted keys (never serialized to disk in plaintext).
	GeminiAPIKey     string `json:"-"`
	OpenRouterAPIKey string `json:"-"`
}

// PublicConfig is safe to send to the local UI (masks keys).
type PublicConfig struct {
	Provider           string   `json:"provider"`
	GeminiModel        string   `json:"gemini_model"`
	OpenRouterModel    string   `json:"openrouter_model"`
	HasGeminiKey       bool     `json:"has_gemini_key"`
	GeminiKeyHint      string   `json:"gemini_key_hint,omitempty"`
	HasOpenRouterKey   bool     `json:"has_openrouter_key"`
	OpenRouterKeyHint  string   `json:"openrouter_key_hint,omitempty"`
	Hotkey             string   `json:"hotkey"`
	DoubleEscStop      bool     `json:"double_esc_stop"`
	Preferences        string   `json:"preferences"`
	ExcludedApps       []string `json:"excluded_apps"`
	MaxSteps           int      `json:"max_steps"`
	AutoScreenshot     bool     `json:"auto_screenshot"`
	DataDir            string   `json:"data_dir"`
	SkillsDir          string   `json:"skills_dir"`
}

func Default() Config {
	return Config{
		Provider:        ProviderGemini,
		GeminiModel:     "gemini-2.5-flash",
		OpenRouterModel: "z-ai/glm-5.3-flash",
		Hotkey:          "Ctrl+Shift+Space",
		DoubleEscStop:   true,
		MaxSteps:        25,
		AutoScreenshot:  true,
		ExcludedApps:    []string{},
	}
}

type Store struct {
	mu      sync.RWMutex
	dir     string
	current Config
}

func DataDir() string {
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "Skyline")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".skyline"
	}
	return filepath.Join(home, ".skyline")
}

func NewStore(dir string) (*Store, error) {
	if dir == "" {
		dir = DataDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "skills"), 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, current: Default()}
	_ = s.load()
	return s, nil
}

func (s *Store) Dir() string       { return s.dir }
func (s *Store) SkillsDir() string { return filepath.Join(s.dir, "skills") }

func (s *Store) configPath() string {
	return filepath.Join(s.dir, "config.json")
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.configPath())
	if err != nil {
		// Check environment variables as convenient defaults.
		s.applyEnvFallback(&s.current)
		return err
	}
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	if cfg.GeminiKeyEnc != "" {
		if plain, err := UnprotectSecret(cfg.GeminiKeyEnc); err == nil {
			cfg.GeminiAPIKey = plain
		}
	}
	if cfg.OpenRouterKeyEnc != "" {
		if plain, err := UnprotectSecret(cfg.OpenRouterKeyEnc); err == nil {
			cfg.OpenRouterAPIKey = plain
		}
	}
	s.applyEnvFallback(&cfg)
	if cfg.Provider == "" {
		cfg.Provider = ProviderGemini
	}
	if cfg.GeminiModel == "" {
		cfg.GeminiModel = "gemini-2.5-flash"
	}
	if cfg.OpenRouterModel == "" {
		cfg.OpenRouterModel = "z-ai/glm-5.3-flash"
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 25
	}
	s.current = cfg
	return nil
}

func (s *Store) applyEnvFallback(cfg *Config) {
	if cfg.GeminiAPIKey == "" {
		if v := os.Getenv("GEMINI_API_KEY"); v != "" {
			cfg.GeminiAPIKey = v
		} else if v := os.Getenv("GOOGLE_API_KEY"); v != "" {
			cfg.GeminiAPIKey = v
		}
	}
	if cfg.OpenRouterAPIKey == "" {
		if v := os.Getenv("OPENROUTER_API_KEY"); v != "" {
			cfg.OpenRouterAPIKey = v
		}
	}
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.current
	cp.ExcludedApps = append([]string(nil), s.current.ExcludedApps...)
	return cp
}

func (s *Store) Public() PublicConfig {
	c := s.Get()
	return PublicConfig{
		Provider:          c.Provider,
		GeminiModel:       c.GeminiModel,
		OpenRouterModel:   c.OpenRouterModel,
		HasGeminiKey:      c.GeminiAPIKey != "",
		GeminiKeyHint:     maskKey(c.GeminiAPIKey),
		HasOpenRouterKey:  c.OpenRouterAPIKey != "",
		OpenRouterKeyHint: maskKey(c.OpenRouterAPIKey),
		Hotkey:            c.Hotkey,
		DoubleEscStop:     c.DoubleEscStop,
		Preferences:       c.Preferences,
		ExcludedApps:      c.ExcludedApps,
		MaxSteps:          c.MaxSteps,
		AutoScreenshot:    c.AutoScreenshot,
		DataDir:           s.dir,
		SkillsDir:         s.SkillsDir(),
	}
}

func maskKey(k string) string {
	if len(k) <= 8 {
		if k == "" {
			return ""
		}
		return "••••"
	}
	return k[:4] + "••••" + k[len(k)-4:]
}

func (s *Store) Save(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cfg.GeminiAPIKey != "" {
		enc, err := ProtectSecret(cfg.GeminiAPIKey)
		if err != nil {
			return err
		}
		cfg.GeminiKeyEnc = enc
	} else {
		cfg.GeminiKeyEnc = ""
	}
	if cfg.OpenRouterAPIKey != "" {
		enc, err := ProtectSecret(cfg.OpenRouterAPIKey)
		if err != nil {
			return err
		}
		cfg.OpenRouterKeyEnc = enc
	} else {
		cfg.OpenRouterKeyEnc = ""
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(s.configPath(), data, 0o600); err != nil {
		return err
	}
	s.current = cfg
	return nil
}

// EraseAll removes Skyline's stored config and resets in-memory state.
func (s *Store) EraseAll() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = os.Remove(s.configPath())
	s.current = Default()
	return nil
}
