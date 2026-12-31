package wingui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"skyline-windows/internal/brain"
	"skyline-windows/internal/config"
	"skyline-windows/internal/tools"
	"skyline-windows/internal/winplatform"
)

func TestControllerDetectModelsAndSaveSkill(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintln(w, `{"models":[
			{"name":"models/gemini-4.0-pro","displayName":"Gemini 4 Pro","inputTokenLimit":2000000,"supportedGenerationMethods":["generateContent"]},
			{"name":"models/gemini-4.0-live","displayName":"Gemini 4 Live","inputTokenLimit":1000000,"supportedGenerationMethods":["generateContent","bidiGenerateContent"]}
		]}`)
	}))
	defer srv.Close()

	dir := t.TempDir()
	store, err := config.NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	plat := winplatform.NewPlatform()
	tb := tools.NewToolbox(dir, plat)
	skills := brain.NewSkillShelf(store.SkillsDir())

	ctrl := NewController(store, plat, tb, skills)
	ctrl.GeminiBaseURL = srv.URL

	models, err := ctrl.DetectModels(context.Background(), config.ProviderGemini, "AIzaTestKey123456")
	if err != nil {
		t.Fatalf("DetectModels failed: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("expected 2 models, got %d", len(models))
	}
	foundLive := false
	for _, m := range models {
		if m.ID == "gemini-4.0-live" && m.IsLive {
			foundLive = true
		}
	}
	if !foundLive {
		t.Fatalf("expected Live model detected, got %+v", models)
	}

	// Custom skill creation
	path, err := ctrl.SaveCustomSkill("my-workflow", "Test skill", "", "Do step 1 then step 2.")
	if err != nil || path == "" {
		t.Fatalf("SaveCustomSkill failed: %v", err)
	}
	allSkills := skills.All()
	if len(allSkills) < 6 {
		t.Fatalf("expected built-in + custom skills, got %d", len(allSkills))
	}
}
