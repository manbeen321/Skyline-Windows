package brain

import (
	"context"
	"strings"
	"testing"
	"time"

	"skyline-windows/internal/ai"
	"skyline-windows/internal/core"
)

func TestActionParserStreaming(t *testing.T) {
	p := NewActionParser()
	var lines []ParsedLine
	chunks := []string{
		"<think>internal plan\n</think>\n",
		"press [12]; type 5 \"Hello \\\"World\\\"\";\n",
		"!press 99;\n",
		"key Cmd+Shift+S; scroll down 2 at 4;\n",
		"use list_files \"Downloads\";\n",
		"tick 1 \"Opened Notepad\";\n",
		"done \"All finished\";",
	}
	for _, c := range chunks {
		lines = append(lines, p.Feed(c)...)
	}
	lines = append(lines, p.Finish()...)

	if len(lines) != 8 {
		t.Fatalf("expected 8 parsed lines, got %d: %+v", len(lines), lines)
	}
	if lines[0].Action.Kind != core.ActionPress || lines[0].Action.TargetID != 12 {
		t.Fatalf("unexpected line 0: %+v", lines[0])
	}
	if lines[1].Action.Kind != core.ActionType || lines[1].Action.Text != `Hello "World"` {
		t.Fatalf("unexpected line 1: %+v", lines[1])
	}
	if lines[2].Kind != ParsedRisky || lines[2].Action.TargetID != 99 {
		t.Fatalf("expected risky line 2: %+v", lines[2])
	}
	if lines[3].Action.Kind != core.ActionKey || lines[3].Action.Text != "ctrl+shift+s" {
		t.Fatalf("expected normalized ctrl+shift+s, got %+v", lines[3])
	}
	if lines[4].Action.Kind != core.ActionScroll || lines[4].Action.Direction != "down" || lines[4].Action.TargetID != 4 {
		t.Fatalf("unexpected scroll: %+v", lines[4])
	}
	if lines[5].Kind != ParsedUse || lines[5].Tool.Name != "list_files" || lines[5].Tool.Args[0] != "Downloads" {
		t.Fatalf("unexpected tool call: %+v", lines[5])
	}
	if lines[6].Kind != ParsedTick || lines[6].IntArg != 1 {
		t.Fatalf("unexpected tick: %+v", lines[6])
	}
	if lines[7].Action.Kind != core.ActionDone || lines[7].Action.Text != "All finished" {
		t.Fatalf("unexpected done: %+v", lines[7])
	}
}

func TestSafetyGateRules(t *testing.T) {
	gate := NewSafetyGate([]string{"Slack"})

	// Password manager blocked
	pmState := core.ScreenState{AppName: "1Password.exe", WindowTitle: "1Password", WindowHWND: 1}
	if v := gate.Assess(core.Action{Kind: core.ActionPress, TargetID: 1}, pmState, "click", false); v.Kind != core.VerdictRefuse {
		t.Fatalf("expected refuse in password manager, got %+v", v)
	}

	// Excluded app blocked
	exState := core.ScreenState{AppName: "Slack.exe", WindowTitle: "Slack", WindowHWND: 2}
	if v := gate.Assess(core.Action{Kind: core.ActionType, Text: "hi"}, exState, "type", false); v.Kind != core.VerdictRefuse {
		t.Fatalf("expected refuse in excluded app, got %+v", v)
	}

	// Unrequested PowerShell blocked
	if v := gate.Assess(core.Action{Kind: core.ActionOpen, Text: "powershell.exe"}, core.ScreenState{}, "open notepad", false); v.Kind != core.VerdictRefuse {
		t.Fatalf("expected refuse opening powershell unrequested, got %+v", v)
	}
	if v := gate.Assess(core.Action{Kind: core.ActionOpen, Text: "powershell.exe"}, core.ScreenState{}, "open powershell", false); v.Kind != core.VerdictAllow {
		t.Fatalf("expected allow opening powershell when requested, got %+v", v)
	}

	// Send / Delete buttons require confirmation
	mailState := core.ScreenState{
		AppName: "msedge.exe", WindowTitle: "Gmail", WindowHWND: 3,
		Elements: []core.Element{
			{ID: 10, Role: "Button", Label: "Send", IsEnabled: true},
			{ID: 11, Role: "Edit", Label: "Password", IsSecure: true, IsEnabled: true},
			{ID: 12, Role: "Button", Label: "Cancel Delete", IsEnabled: true},
		},
	}
	if v := gate.Assess(core.Action{Kind: core.ActionPress, TargetID: 10}, mailState, "send email", false); v.Kind != core.VerdictConfirm {
		t.Fatalf("expected confirm on Send, got %+v", v)
	}
	if v := gate.Assess(core.Action{Kind: core.ActionType, TargetID: 11, HasTarget: true, Text: "secret"}, mailState, "enter pass", false); v.Kind != core.VerdictRefuse {
		t.Fatalf("expected refuse on password field, got %+v", v)
	}
	if v := gate.Assess(core.Action{Kind: core.ActionPress, TargetID: 12}, mailState, "cancel", false); v.Kind != core.VerdictAllow {
		t.Fatalf("expected allow on 'Cancel Delete', got %+v", v)
	}
}

type mockModel struct {
	replies []string
	idx     int
}

func (m *mockModel) Name() string                                  { return "MockGemini" }
func (m *mockModel) TestConnection(context.Context) (string, error) { return "ok", nil }
func (m *mockModel) ListModels(context.Context) ([]ai.ModelInfo, error) {
	return []ai.ModelInfo{{ID: "mock-model", DisplayName: "Mock", SupportsGenerate: true}}, nil
}
func (m *mockModel) Stream(ctx context.Context, prompt ai.Prompt, onEvent func(ai.StreamEvent)) error {
	r := m.replies[m.idx]
	if m.idx < len(m.replies)-1 {
		m.idx++
	}
	onEvent(ai.StreamEvent{Text: r})
	return nil
}

type mockReader struct{ state core.ScreenState }

func (r *mockReader) Read(context.Context, bool) (core.ScreenState, error) { return r.state, nil }
func (r *mockReader) OpenApps() []string                                   { return []string{"Notepad"} }

type mockPerformer struct{ actions []core.Action }

func (p *mockPerformer) Perform(_ context.Context, a core.Action, _ core.ScreenState) core.ActionResult {
	p.actions = append(p.actions, a)
	return core.ActionResult{OK: true}
}
func (p *mockPerformer) Highlight(core.Rect, string) {}

func TestAgentLoopWithConfirmAndSkills(t *testing.T) {
	model := &mockModel{
		replies: []string{
			"type 1 \"Looks good\"; !press 2;\n",
			"done \"Sent reply to Noah.\";",
		},
	}
	reader := &mockReader{
		state: core.ScreenState{
			AppName: "msedge.exe", WindowTitle: "Gmail - Inbox", WindowHWND: 10,
			Elements: []core.Element{
				{ID: 1, Role: "Edit", Label: "Message Body", IsEnabled: true, IsEditable: true},
				{ID: 2, Role: "Button", Label: "Send", IsEnabled: true},
			},
		},
	}
	perf := &mockPerformer{}
	confirmed := false

	ag := &Agent{
		Model:     model,
		Reader:    reader,
		Performer: perf,
		Safety:    NewSafetyGate(nil),
		Skills:    NewSkillShelf(""),
		Config:    AgentConfig{MaxSteps: 5, SettleDelay: 1 * time.Millisecond},
		Confirm: func(_ context.Context, q string) bool {
			confirmed = strings.Contains(q, "Send")
			return true
		},
	}

	res := ag.Run(context.Background(), "Reply to Noah's email and send it")
	if !res.Completed || res.Summary != "Sent reply to Noah." {
		t.Fatalf("unexpected run result: %+v", res)
	}
	if !confirmed {
		t.Fatalf("expected safety confirmation prompt for Send")
	}
	if len(perf.actions) != 2 {
		t.Fatalf("expected 2 performed actions, got %d", len(perf.actions))
	}
}
