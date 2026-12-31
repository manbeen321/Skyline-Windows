package core

import "time"

// Rect represents a screen-space rectangle in physical pixels (top-left origin).
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (r Rect) MidX() int { return r.X + r.Width/2 }
func (r Rect) MidY() int { return r.Y + r.Height/2 }
func (r Rect) Empty() bool {
	return r.Width <= 0 || r.Height <= 0
}

// Element is a single UI control on screen the agent can inspect or act upon.
type Element struct {
	ID         int    `json:"id"`
	Role       string `json:"role"`
	Label      string `json:"label"`
	Value      string `json:"value,omitempty"`
	HasValue   bool   `json:"has_value,omitempty"`
	Frame      Rect   `json:"frame"`
	IsEnabled  bool   `json:"is_enabled"`
	IsFocused  bool   `json:"is_focused"`
	IsSecure   bool   `json:"is_secure"`
	IsEditable bool   `json:"is_editable"`
	RuntimeID  string `json:"runtime_id,omitempty"`
}

// ScreenState captures a snapshot of the target window at one point in time.
type ScreenState struct {
	AppName     string    `json:"app_name"`
	ExePath     string    `json:"exe_path,omitempty"`
	PID         uint32    `json:"pid"`
	WindowHWND  uintptr   `json:"window_hwnd"`
	WindowTitle string    `json:"window_title"`
	Address     string    `json:"address,omitempty"`
	WindowFrame Rect      `json:"window_frame"`
	Elements    []Element `json:"elements"`
	JPEG        []byte    `json:"-"`
	ImageWidth  int       `json:"image_width"`
	ImageHeight int       `json:"image_height"`
	Revision    int       `json:"revision"`
	CapturedAt  time.Time `json:"captured_at"`
}

func (s ScreenState) HasWindow() bool {
	return s.WindowHWND != 0
}

func (s ScreenState) ElementByID(id int) *Element {
	for i := range s.Elements {
		if s.Elements[i].ID == id {
			return &s.Elements[i]
		}
	}
	return nil
}

// ActionKind enumerates every action the AI model can output.
type ActionKind string

const (
	ActionPress   ActionKind = "press"
	ActionMenu    ActionKind = "menu"
	ActionDouble  ActionKind = "double"
	ActionCommand ActionKind = "command"
	ActionClick   ActionKind = "click"
	ActionDrag    ActionKind = "drag"
	ActionType    ActionKind = "type"
	ActionKey     ActionKind = "key"
	ActionScroll  ActionKind = "scroll"
	ActionOpen    ActionKind = "open"
	ActionWait    ActionKind = "wait"
	ActionSay     ActionKind = "say"
	ActionAsk     ActionKind = "ask"
	ActionDone    ActionKind = "done"
)

// Action represents a single parsed GUI or user-facing action.
type Action struct {
	Kind      ActionKind `json:"kind"`
	TargetID  int        `json:"target_id,omitempty"`
	HasTarget bool       `json:"has_target,omitempty"`
	ToID      int        `json:"to_id,omitempty"`
	Text      string     `json:"text,omitempty"`
	X         float64    `json:"x,omitempty"`
	Y         float64    `json:"y,omitempty"`
	Count     int        `json:"count,omitempty"`
	Direction string     `json:"direction,omitempty"`
	Pages     float64    `json:"pages,omitempty"`
	WaitMs    int        `json:"wait_ms,omitempty"`
}

// ToolCall represents a direct tool invocation (`use tool_name "arg1" "arg2";`).
type ToolCall struct {
	Name string   `json:"name"`
	Args []string `json:"args"`
}

// ToolInfo describes an available tool for the prompt.
type ToolInfo struct {
	Name  string `json:"name"`
	Usage string `json:"usage"`
	Help  string `json:"help"`
}

// ToolResult is returned by running a direct tool.
type ToolResult struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	Note   string `json:"note,omitempty"`
}

// ActionResult is returned after performing a GUI action.
type ActionResult struct {
	OK       bool   `json:"ok"`
	Detail   string `json:"detail"`
	IsUnsure bool   `json:"is_unsure,omitempty"`
}

// VerdictKind is the safety gate decision.
type VerdictKind string

const (
	VerdictAllow   VerdictKind = "allow"
	VerdictConfirm VerdictKind = "confirm"
	VerdictRefuse  VerdictKind = "refuse"
)

// Verdict holds a safety assessment result.
type Verdict struct {
	Kind    VerdictKind `json:"kind"`
	Message string      `json:"message,omitempty"`
}

func Allow() Verdict              { return Verdict{Kind: VerdictAllow} }
func Confirm(msg string) Verdict  { return Verdict{Kind: VerdictConfirm, Message: msg} }
func Refuse(msg string) Verdict   { return Verdict{Kind: VerdictRefuse, Message: msg} }

// Known tracks sensitive information and actions accumulated during a run.
type Known struct {
	Read   []string
	Typed  []string
	Agreed []string
	Said   []string
	Pasted bool
}

// Skill is a markdown guide loaded into prompts when relevant.
type Skill struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Apps        []string `json:"apps,omitempty"`
	Sites       []string `json:"sites,omitempty"`
	WordsRegex  string   `json:"words,omitempty"`
	Text        string   `json:"text"`
	BuiltIn     bool     `json:"built_in"`
	FilePath    string   `json:"file_path,omitempty"`
}

// TaskItem represents one step in the live checklist shown in the UI.
type TaskItem struct {
	Index  int    `json:"index"`
	Text   string `json:"text"`
	Done   bool   `json:"done"`
	Left   bool   `json:"left,omitempty"`
	Result string `json:"result,omitempty"`
}

// Mood matches Skyline's Theme.swift moods for the Dune desert UI.
type Mood string

const (
	MoodIdle      Mood = "idle"
	MoodListening Mood = "listening"
	MoodThinking  Mood = "thinking"
	MoodActing    Mood = "acting"
	MoodAsking    Mood = "asking"
	MoodDone      Mood = "done"
	MoodProblem   Mood = "problem"
	MoodStopped   Mood = "stopped"
)

// AgentEvent is streamed to the UI over SSE as the agent works.
type AgentEvent struct {
	Type        string     `json:"type"` // mood, status, tasks, log, confirm, ask, done, error, audio_level, transcript
	Mood        Mood       `json:"mood,omitempty"`
	Text        string     `json:"text,omitempty"`
	Detail      string     `json:"detail,omitempty"`
	PromptID    string     `json:"prompt_id,omitempty"`
	Tasks       []TaskItem `json:"tasks,omitempty"`
	AudioLevel  float64    `json:"audio_level,omitempty"`
	CostUSD     float64    `json:"cost_usd,omitempty"`
	Tokens      int        `json:"tokens,omitempty"`
	Timestamp   int64      `json:"timestamp"`
}
