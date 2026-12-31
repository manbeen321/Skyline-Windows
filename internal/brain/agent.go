package brain

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"skyline-windows/internal/ai"
	"skyline-windows/internal/core"
)

// ScreenReader reads the active target Windows app's UI tree and optional screenshot.
type ScreenReader interface {
	Read(ctx context.Context, withImage bool) (core.ScreenState, error)
	OpenApps() []string
}

// ActionPerformer executes GUI actions on Windows.
type ActionPerformer interface {
	Perform(ctx context.Context, act core.Action, state core.ScreenState) core.ActionResult
	Highlight(rect core.Rect, label string)
}

// ToolProvider runs direct Windows operations (files, clipboard, volume, etc.).
type ToolProvider interface {
	Offered(request string) []core.ToolInfo
	Assess(call core.ToolCall) core.Verdict
	Run(ctx context.Context, call core.ToolCall) core.ToolResult
}

type ConfirmFunc func(ctx context.Context, question string) bool
type AskFunc func(ctx context.Context, question string) (string, bool)
type EmitFunc func(ev core.AgentEvent)

type AgentConfig struct {
	MaxSteps       int
	AutoScreenshot bool
	Preferences    string
	SettleDelay    time.Duration
}

// Agent runs Skyline's perceive -> stream-think -> safety-gate -> act loop.
type Agent struct {
	Model     ai.Model
	Reader    ScreenReader
	Performer ActionPerformer
	Tools     ToolProvider
	Safety    *SafetyGate
	Skills    *SkillShelf
	Config    AgentConfig
	Confirm   ConfirmFunc
	Ask       AskFunc
	Emit      EmitFunc
}

type RunResult struct {
	Summary      string
	Completed    bool
	Stopped      bool
	Steps        int
	TotalCostUSD float64
	TotalTokens  int
}

func (a *Agent) emit(ev core.AgentEvent) {
	if a.Emit != nil {
		ev.Timestamp = time.Now().UnixMilli()
		a.Emit(ev)
	}
}

func (a *Agent) Run(ctx context.Context, request string) RunResult {
	request = strings.TrimSpace(request)
	if request == "" {
		return RunResult{}
	}

	maxSteps := a.Config.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 25
	}
	settle := a.Config.SettleDelay
	if settle <= 0 {
		settle = 450 * time.Millisecond
	}

	pb := NewPromptBuilder()
	tasks := splitInitialTasks(request)
	if len(tasks) > 0 {
		a.emit(core.AgentEvent{Type: "tasks", Tasks: tasks})
	}

	var history []string
	var facts []string
	var notes []string
	var loadedSkills []core.Skill
	loadedNames := map[string]bool{}

	wantLook := false
	lastFailed := false
	consecutiveFailures := 0
	var totalCost float64
	var totalTokens int

	for step := 1; step <= maxSteps; step++ {
		if ctx.Err() != nil {
			a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped"})
			return RunResult{Summary: "Stopped by user.", Stopped: true, Steps: step - 1, TotalCostUSD: totalCost, TotalTokens: totalTokens}
		}

		a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodThinking, Text: fmt.Sprintf("Reading screen (step %d)…", step)})

		// Read elements first; take screenshot if policy requires it.
		needImage := wantLook || lastFailed || (step == 1 && (a.Config.AutoScreenshot || asksVisualQuestion(request)))
		state, err := a.Reader.Read(ctx, needImage)
		if err != nil {
			a.emit(core.AgentEvent{Type: "log", Text: "Screen read warning: " + err.Error()})
		}
		// If no image was taken yet but very few elements were found, capture a screenshot.
		if !needImage && len(state.Elements) < 5 && state.HasWindow() {
			if withImg, imgErr := a.Reader.Read(ctx, true); imgErr == nil {
				state = withImg
				needImage = true
			}
		}
		wantLook = false

		// Match relevant skills on step 1
		var shelf []core.Skill
		if a.Skills != nil {
			if step == 1 {
				matched, rem := a.Skills.Match(request, state)
				for _, sk := range matched {
					loadedSkills = append(loadedSkills, sk)
					loadedNames[strings.ToLower(sk.Name)] = true
				}
				shelf = rem
			} else {
				for _, sk := range a.Skills.All() {
					if !loadedNames[strings.ToLower(sk.Name)] {
						shelf = append(shelf, sk)
					}
				}
			}
		}

		var offeredTools []core.ToolInfo
		if a.Tools != nil {
			offeredTools = a.Tools.Offered(request)
		}

		var openApps []string
		if a.Reader != nil {
			openApps = a.Reader.OpenApps()
		}

		prompt := pb.Build(BuildInput{
			Request:     request,
			History:     history,
			Facts:       facts,
			Notes:       notes,
			Tasks:       tasks,
			Preferences: a.Config.Preferences,
			OpenApps:    openApps,
			Tools:       offeredTools,
			Skills:      loadedSkills,
			Shelf:       shelf,
			State:       state,
			AttachImage: needImage && len(state.JPEG) > 0,
			RepliesLeft: maxSteps - step + 1,
		})

		a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodThinking, Text: fmt.Sprintf("Thinking with %s…", a.Model.Name())})

		parser := NewActionParser()
		var parsedQueue []ParsedLine

		streamErr := a.Model.Stream(ctx, prompt, func(ev ai.StreamEvent) {
			if ev.IsUsage {
				totalCost += ev.CostUSD
				totalTokens += ev.PromptTokens + ev.OutputTokens
				a.emit(core.AgentEvent{Type: "usage", CostUSD: totalCost, Tokens: totalTokens})
				return
			}
			if ev.Text != "" {
				parsedQueue = append(parsedQueue, parser.Feed(ev.Text)...)
			}
		})
		if ctx.Err() != nil {
			a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped"})
			return RunResult{Summary: "Stopped by user.", Stopped: true, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
		}
		if streamErr != nil {
			msg := streamErr.Error()
			a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: msg})
			a.emit(core.AgentEvent{Type: "error", Text: msg})
			return RunResult{Summary: msg, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
		}
		parsedQueue = append(parsedQueue, parser.Finish()...)

		if len(parsedQueue) == 0 {
			history = append(history, "model gave no actionable lines: retry with valid actions ending in ';'")
			lastFailed = true
			consecutiveFailures++
			if consecutiveFailures >= 4 {
				msg := "Model did not return actionable commands."
				a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: msg})
				return RunResult{Summary: msg, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
			}
			continue
		}

		stepHadFailure := false
		for _, item := range parsedQueue {
			if ctx.Err() != nil {
				a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped"})
				return RunResult{Summary: "Stopped by user.", Stopped: true, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
			}

			switch item.Kind {
			case ParsedIgnore:
				a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodIdle, Text: "Ignored background speech"})
				return RunResult{Summary: "Ignored.", Completed: true, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}

			case ParsedLook:
				wantLook = true
				history = append(history, "look: attached screenshot for next step")
				a.emit(core.AgentEvent{Type: "log", Text: "Capturing window screenshot…"})

			case ParsedFront:
				history = append(history, "front: brought window forward")

			case ParsedFact:
				facts = append(facts, item.Text)
				a.emit(core.AgentEvent{Type: "log", Text: "Noted fact: " + item.Text})

			case ParsedSkill:
				if a.Skills != nil {
					found := false
					for _, sk := range a.Skills.All() {
						if strings.EqualFold(sk.Name, strings.TrimSpace(item.Text)) {
							if !loadedNames[strings.ToLower(sk.Name)] {
								loadedSkills = append(loadedSkills, sk)
								loadedNames[strings.ToLower(sk.Name)] = true
							}
							history = append(history, fmt.Sprintf("skill %s: loaded", sk.Name))
							a.emit(core.AgentEvent{Type: "log", Text: "Loaded skill: " + sk.Name})
							found = true
							break
						}
					}
					if !found {
						history = append(history, fmt.Sprintf("skill %s: not found", item.Text))
					}
				}

			case ParsedTick:
				markTask(&tasks, item.IntArg, true, false, item.Text)
				a.emit(core.AgentEvent{Type: "tasks", Tasks: tasks})
				if item.Text != "" {
					a.emit(core.AgentEvent{Type: "log", Text: fmt.Sprintf("✓ Step %d: %s", item.IntArg, item.Text)})
				}

			case ParsedLeave:
				markTask(&tasks, item.IntArg, false, true, item.Text)
				a.emit(core.AgentEvent{Type: "tasks", Tasks: tasks})
				if item.HasAtID {
					if el := state.ElementByID(item.AtID); el != nil && a.Performer != nil {
						a.Performer.Highlight(el.Frame, item.Text)
					}
				}
				history = append(history, fmt.Sprintf("leave %d: %s", item.IntArg, item.Text))
				a.emit(core.AgentEvent{Type: "log", Text: "Left to you: " + item.Text})

			case ParsedShow:
				if el := state.ElementByID(item.IntArg); el != nil && a.Performer != nil {
					a.Performer.Highlight(el.Frame, item.Text)
					history = append(history, fmt.Sprintf("show %d %q: ok", item.IntArg, item.Text))
					a.emit(core.AgentEvent{Type: "log", Text: fmt.Sprintf("Highlighted [%d] %s", item.IntArg, el.Label)})
				} else {
					history = append(history, fmt.Sprintf("show %d: element not found", item.IntArg))
				}

			case ParsedMalformed:
				history = append(history, fmt.Sprintf("bad line %q (%s)", item.RawLine, item.Reason))
				stepHadFailure = true

			case ParsedUse:
				if a.Tools == nil {
					history = append(history, fmt.Sprintf("use %s: tools unavailable", item.Tool.Name))
					stepHadFailure = true
					continue
				}
				verdict := a.Tools.Assess(item.Tool)
				if !a.handleVerdict(ctx, verdict, fmt.Sprintf("use %s", item.Tool.Name), &history) {
					stepHadFailure = true
					continue
				}
				a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodActing, Text: fmt.Sprintf("Running tool %s…", item.Tool.Name)})
				res := a.Tools.Run(ctx, item.Tool)
				if res.Note != "" {
					notes = append(notes, res.Note)
				}
				if res.OK {
					history = append(history, fmt.Sprintf("use %s: ok (%s)", item.Tool.Name, cleanOneLine(res.Detail, 160)))
					a.emit(core.AgentEvent{Type: "log", Text: fmt.Sprintf("Tool %s: %s", item.Tool.Name, res.Detail)})
				} else {
					history = append(history, fmt.Sprintf("use %s: failed (%s)", item.Tool.Name, cleanOneLine(res.Detail, 160)))
					a.emit(core.AgentEvent{Type: "log", Text: fmt.Sprintf("Tool %s failed: %s", item.Tool.Name, res.Detail)})
					stepHadFailure = true
				}

			case ParsedAction, ParsedRisky:
				act := item.Action
				risky := item.Kind == ParsedRisky

				if act.Kind == core.ActionSay {
					a.emit(core.AgentEvent{Type: "status", Text: act.Text})
					a.emit(core.AgentEvent{Type: "log", Text: act.Text})
					continue
				}
				if act.Kind == core.ActionDone {
					summary := strings.TrimSpace(act.Text)
					if summary == "" {
						summary = "Finished."
					}
					for i := range tasks {
						if !tasks[i].Left {
							tasks[i].Done = true
						}
					}
					if len(tasks) > 0 {
						a.emit(core.AgentEvent{Type: "tasks", Tasks: tasks})
					}
					a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodDone, Text: summary})
					a.emit(core.AgentEvent{Type: "done", Text: summary, CostUSD: totalCost, Tokens: totalTokens})
					return RunResult{Summary: summary, Completed: true, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
				}
				if act.Kind == core.ActionAsk {
					a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodAsking, Text: act.Text})
					if a.Ask == nil {
						return RunResult{Summary: "Asked: " + act.Text, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
					}
					answer, ok := a.Ask(ctx, act.Text)
					if !ok || ctx.Err() != nil {
						a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Cancelled"})
						return RunResult{Summary: "Cancelled while waiting for answer.", Stopped: true, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
					}
					history = append(history, fmt.Sprintf("ask %q -> the user answered: %q", act.Text, answer))
					a.emit(core.AgentEvent{Type: "log", Text: "You answered: " + answer})
					break // Re-evaluate with the user's answer
				}
				if act.Kind == core.ActionWait {
					ms := act.WaitMs
					if ms > 10000 {
						ms = 10000
					}
					select {
					case <-ctx.Done():
						return RunResult{Summary: "Stopped by user.", Stopped: true, Steps: step}
					case <-time.After(time.Duration(ms) * time.Millisecond):
					}
					history = append(history, fmt.Sprintf("wait %d: ok", ms))
					continue
				}

				if a.Safety != nil {
					verdict := a.Safety.Assess(act, state, request, risky)
					if !a.handleVerdict(ctx, verdict, describeAction(act, state), &history) {
						stepHadFailure = true
						continue
					}
				}

				desc := describeAction(act, state)
				a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodActing, Text: desc})
				res := a.Performer.Perform(ctx, act, state)
				if res.OK {
					detail := "ok"
					if res.Detail != "" {
						detail = "ok (" + res.Detail + ")"
					}
					history = append(history, desc+": "+detail)
					a.emit(core.AgentEvent{Type: "log", Text: "→ " + desc})
				} else {
					history = append(history, fmt.Sprintf("%s: failed (%s)", desc, res.Detail))
					a.emit(core.AgentEvent{Type: "log", Text: fmt.Sprintf("✗ %s (%s)", desc, res.Detail)})
					stepHadFailure = true
				}
			}
		}

		if stepHadFailure {
			lastFailed = true
			consecutiveFailures++
			if consecutiveFailures >= 6 {
				msg := "Stopped after repeated action failures."
				a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: msg})
				return RunResult{Summary: msg, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
			}
		} else {
			lastFailed = false
			consecutiveFailures = 0
		}

		select {
		case <-ctx.Done():
			a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped"})
			return RunResult{Summary: "Stopped by user.", Stopped: true, Steps: step, TotalCostUSD: totalCost, TotalTokens: totalTokens}
		case <-time.After(settle):
		}
	}

	msg := fmt.Sprintf("Reached maximum step limit (%d steps).", maxSteps)
	a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodProblem, Text: msg})
	return RunResult{Summary: msg, Steps: maxSteps, TotalCostUSD: totalCost, TotalTokens: totalTokens}
}

func (a *Agent) handleVerdict(ctx context.Context, v core.Verdict, desc string, history *[]string) bool {
	switch v.Kind {
	case core.VerdictAllow:
		return true
	case core.VerdictRefuse:
		*history = append(*history, fmt.Sprintf("%s: refused (%s)", desc, v.Message))
		a.emit(core.AgentEvent{Type: "log", Text: "Blocked: " + v.Message})
		return false
	case core.VerdictConfirm:
		a.emit(core.AgentEvent{Type: "mood", Mood: core.MoodAsking, Text: v.Message})
		if a.Confirm == nil {
			*history = append(*history, fmt.Sprintf("%s: declined (no confirmation handler)", desc))
			return false
		}
		if a.Confirm(ctx, v.Message) {
			a.emit(core.AgentEvent{Type: "log", Text: "Approved: " + v.Message})
			return true
		}
		*history = append(*history, fmt.Sprintf("%s: user said no to %q", desc, v.Message))
		a.emit(core.AgentEvent{Type: "log", Text: "Declined: " + v.Message})
		return false
	}
	return false
}

func describeAction(act core.Action, state core.ScreenState) string {
	switch act.Kind {
	case core.ActionPress:
		if el := state.ElementByID(act.TargetID); el != nil && el.Label != "" {
			return fmt.Sprintf("press [%d] %q", act.TargetID, cleanOneLine(el.Label, 40))
		}
		return fmt.Sprintf("press [%d]", act.TargetID)
	case core.ActionDouble:
		return fmt.Sprintf("double-click [%d]", act.TargetID)
	case core.ActionMenu:
		return fmt.Sprintf("right-click [%d]", act.TargetID)
	case core.ActionClick:
		return fmt.Sprintf("click (%d, %d)", int(act.X), int(act.Y))
	case core.ActionDrag:
		return fmt.Sprintf("drag [%d] to [%d]", act.TargetID, act.ToID)
	case core.ActionType:
		if act.HasTarget {
			return fmt.Sprintf("type into [%d]", act.TargetID)
		}
		return "type text"
	case core.ActionKey:
		return "key " + act.Text
	case core.ActionScroll:
		return fmt.Sprintf("scroll %s %.1f", act.Direction, act.Pages)
	case core.ActionOpen:
		return fmt.Sprintf("open %q", act.Text)
	default:
		return string(act.Kind)
	}
}

func markTask(tasks *[]core.TaskItem, idx int, done, left bool, result string) {
	for i := range *tasks {
		if (*tasks)[i].Index == idx {
			(*tasks)[i].Done = done
			(*tasks)[i].Left = left
			if result != "" {
				(*tasks)[i].Result = result
			}
			return
		}
	}
	if idx > 0 {
		*tasks = append(*tasks, core.TaskItem{
			Index:  idx,
			Text:   result,
			Done:   done,
			Left:   left,
			Result: result,
		})
	}
}

var clauseSplitRe = regexp.MustCompile(`(?i)(?:,\s*then\s+|\s+and\s+then\s+|;\s+)`)

func splitInitialTasks(req string) []core.TaskItem {
	parts := clauseSplitRe.Split(strings.TrimSpace(req), -1)
	var out []core.TaskItem
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, core.TaskItem{Index: len(out) + 1, Text: p})
		}
	}
	return out
}

func asksVisualQuestion(req string) bool {
	lower := strings.ToLower(strings.TrimSpace(req))
	for _, prefix := range []string{"what", "who", "why", "which", "explain", "describe", "summarize", "summarise", "read this", "look at"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return strings.HasSuffix(lower, "?")
}
