package brain

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"skyline-windows/internal/core"
)

// ParsedKind discriminates each parsed directive emitted by the AI stream.
type ParsedKind string

const (
	ParsedAction    ParsedKind = "action"
	ParsedRisky     ParsedKind = "risky"
	ParsedUse       ParsedKind = "use"
	ParsedShow      ParsedKind = "show"
	ParsedFact      ParsedKind = "fact"
	ParsedTick      ParsedKind = "tick"
	ParsedLeave     ParsedKind = "leave"
	ParsedSkill     ParsedKind = "skill"
	ParsedIgnore    ParsedKind = "ignore"
	ParsedFront     ParsedKind = "front"
	ParsedLook      ParsedKind = "look"
	ParsedMalformed ParsedKind = "malformed"
)

// ParsedLine is one structured command parsed from the AI model output.
type ParsedLine struct {
	Kind     ParsedKind
	Action   core.Action
	Tool     core.ToolCall
	IntArg   int
	AtID     int
	HasAtID  bool
	Text     string
	Reason   string
	RawLine  string
}

// ActionParser faithfully ports Skyline's ActionParser.swift:
// streams text chunks, emits commands on newline or `;` outside quotes,
// ignores prose & <think>...</think>, and reports malformed command lines without guessing.
type ActionParser struct {
	line          strings.Builder
	closingQuote  rune
	escaped       bool
	skipToNewline bool
	thinking      bool
	closed        bool
}

func NewActionParser() *ActionParser {
	return &ActionParser{}
}

func (p *ActionParser) Feed(text string) []ParsedLine {
	var out []ParsedLine
	for _, c := range text {
		if p.closed {
			break
		}
		if c == '\n' || c == '\r' {
			p.endLine(&out)
			continue
		}
		if p.skipToNewline {
			continue
		}
		if p.closingQuote == 0 && c == ';' {
			p.endSegment(&out)
			continue
		}
		p.line.WriteRune(c)
		if p.escaped {
			p.escaped = false
		} else if p.closingQuote != 0 {
			if c == '\\' {
				p.escaped = true
			} else if c == p.closingQuote {
				p.closingQuote = 0
			}
		} else if c == '"' {
			p.closingQuote = '"'
		} else if c == '“' {
			p.closingQuote = '”'
		}
	}
	return out
}

// Finish flushes any trailing complete line once the stream completes normally.
func (p *ActionParser) Finish() []ParsedLine {
	var out []ParsedLine
	if !p.closed {
		p.endLine(&out)
	}
	return out
}

func (p *ActionParser) endLine(out *[]ParsedLine) {
	open := p.closingQuote != 0
	var parsed *ParsedLine
	if !p.skipToNewline {
		parsed = p.take()
	} else {
		p.resetLine()
	}
	if parsed != nil {
		*out = append(*out, *parsed)
	}
	if open && parsed != nil {
		p.closed = true
	}
	p.skipToNewline = false
}

func (p *ActionParser) endSegment(out *[]ParsedLine) {
	blank := strings.TrimSpace(p.line.String()) == ""
	parsed := p.take()
	if parsed != nil {
		*out = append(*out, *parsed)
	} else if !blank {
		p.skipToNewline = true
	}
}

func (p *ActionParser) resetLine() {
	p.line.Reset()
	p.closingQuote = 0
	p.escaped = false
}

func (p *ActionParser) take() *ParsedLine {
	raw := p.line.String()
	p.resetLine()
	if strings.Contains(raw, "<think>") {
		p.thinking = true
	}
	if p.thinking {
		if strings.Contains(raw, "</think>") {
			p.thinking = false
		}
		return nil
	}
	return ParseLine(raw)
}

var listPrefixRe = regexp.MustCompile(`^(?:[-*•]|\d+[.)])\s+`)
var urlBareRe = regexp.MustCompile(`^(?:https?://[^\s?&#]+|ms-settings:[a-zA-Z0-9_-]+)$`)
var numberRe = regexp.MustCompile(`^\d+(?:\.\d+)?$`)

type token struct {
	isText bool
	val    string
}

func tokenize(s string) ([]token, bool) {
	var out []token
	runes := []rune(s)
	i := 0
	for i < len(runes) {
		if unicode.IsSpace(runes[i]) {
			i++
			continue
		}
		if runes[i] == '"' || runes[i] == '“' {
			closeChar := '"'
			if runes[i] == '“' {
				closeChar = '”'
			}
			i++
			var sb strings.Builder
			done := false
			for i < len(runes) && !done {
				c := runes[i]
				i++
				if c == closeChar {
					done = true
				} else if c == '\\' && i < len(runes) {
					next := runes[i]
					i++
					switch next {
					case 'n':
						sb.WriteRune('\n')
					case 't':
						sb.WriteRune('\t')
					case '"', '\\', '“', '”':
						sb.WriteRune(next)
					default:
						sb.WriteRune('\\')
						sb.WriteRune(next)
					}
				} else {
					sb.WriteRune(c)
				}
			}
			if !done || (i < len(runes) && !unicode.IsSpace(runes[i])) {
				return nil, false
			}
			out = append(out, token{isText: true, val: sb.String()})
		} else {
			start := i
			for i < len(runes) && !unicode.IsSpace(runes[i]) {
				i++
			}
			word := string(runes[start:i])
			if strings.ContainsAny(word, `"“”`) {
				return nil, false
			}
			out = append(out, token{isText: false, val: word})
		}
	}
	return out, true
}

func parseID(t token) (int, bool) {
	if t.isText {
		return 0, false
	}
	s := t.val
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	if s == "" {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

func parseNum(t token, allowComma bool) (float64, bool) {
	if t.isText {
		return 0, false
	}
	s := t.val
	if allowComma && strings.HasSuffix(s, ",") {
		s = s[:len(s)-1]
	}
	if !numberRe.MatchString(s) {
		return 0, false
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

var usageHelp = map[string]string{
	"press":  `write: press 12`,
	"double": `write: double 12`,
	"menu":   `write: menu 12`,
	"drag":   `write: drag 5 to 9`,
	"click":  `write: click 640 400`,
	"type":   `write: type 5 "text" or type "text"`,
	"key":    `write: key return or key ctrl+f`,
	"scroll": `write: scroll down 1 or scroll down 1 at 12`,
	"open":   `write: open "Notepad"`,
	"wait":   `write: wait 300`,
	"say":    `write: say "text"`,
	"ask":    `write: ask "question"`,
	"done":   `write: done "text"`,
}

var modifierMap = map[string]string{
	"ctrl": "ctrl", "control": "ctrl",
	"cmd": "ctrl", "command": "ctrl", "⌘": "ctrl", // forgive macOS habits on Windows
	"win": "win", "windows": "win", "super": "win", "meta": "win",
	"alt": "alt", "opt": "alt", "option": "alt",
	"shift": "shift",
}

var validKeys = map[string]bool{
	"return": true, "tab": true, "space": true, "escape": true,
	"delete": true, "backspace": true, "left": true, "right": true,
	"up": true, "down": true, "home": true, "end": true,
	"pageup": true, "pagedown": true, "plus": true, "minus": true,
	"equal": true, "comma": true, "period": true, "slash": true,
	"f1": true, "f2": true, "f3": true, "f4": true, "f5": true, "f6": true,
	"f7": true, "f8": true, "f9": true, "f10": true, "f11": true, "f12": true,
}

var keyAliases = map[string]string{
	"enter": "return", "esc": "escape", "del": "delete",
	"forwarddelete": "delete", "bksp": "backspace",
	"arrowleft": "left", "arrowright": "right",
	"arrowup": "up", "arrowdown": "down", "equals": "equal",
}

// NormalizeKey converts "Ctrl+Shift+T", "Cmd+C", "Enter" into canonical lowercase chords.
func NormalizeKey(s string) (string, bool) {
	parts := strings.Split(strings.TrimSpace(s), "+")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) >= 2 && parts[len(parts)-1] == "" && parts[len(parts)-2] == "" {
		parts = append(parts[:len(parts)-2], "+")
	}
	if len(parts) == 0 {
		return "", false
	}
	last := parts[len(parts)-1]
	parts = parts[:len(parts)-1]
	if last == "" {
		return "", false
	}
	var held []string
	for _, p := range parts {
		m, ok := modifierMap[strings.ToLower(p)]
		if !ok {
			return "", false
		}
		held = append(held, m)
	}
	if len([]rune(last)) == 1 {
		key := last
		if len(held) > 0 {
			key = strings.ToLower(last)
		}
		return strings.Join(append(held, key), "+"), true
	}
	lower := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(last))
	if alias, ok := keyAliases[lower]; ok {
		lower = alias
	}
	if !validKeys[lower] {
		return "", false
	}
	return strings.Join(append(held, lower), "+"), true
}

// ParseLine parses one trimmed directive line. Returns nil for prose.
func ParseLine(raw string) *ParsedLine {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "```") {
		return nil
	}
	s = listPrefixRe.ReplaceAllString(s, "")
	if strings.HasPrefix(s, "`") && strings.HasSuffix(s, "`") {
		s = strings.Trim(s, "`")
	}
	marked := strings.HasPrefix(s, "!")
	if marked {
		s = strings.TrimSpace(s[1:])
	}

	// Single-word directives
	switch s {
	case "look":
		return &ParsedLine{Kind: ParsedLook, RawLine: s}
	case "front":
		return &ParsedLine{Kind: ParsedFront, RawLine: s}
	case "ignore":
		return &ParsedLine{Kind: ParsedIgnore, RawLine: s}
	}

	if strings.HasPrefix(s, "use ") {
		toks, ok := tokenize(s[4:])
		if !ok {
			return &ParsedLine{Kind: ParsedMalformed, RawLine: s, Reason: "quotes do not match"}
		}
		if len(toks) > 1 && !toks[0].isText && toks[0].val == "tool" {
			toks = toks[1:]
		}
		if len(toks) == 0 {
			return &ParsedLine{Kind: ParsedMalformed, RawLine: s, Reason: `write: use tool_name "arg"`}
		}
		name := toks[0].val
		args := make([]string, 0, len(toks)-1)
		for _, t := range toks[1:] {
			if t.isText {
				args = append(args, t.val)
			} else {
				args = append(args, strings.Trim(t.val, "'"))
			}
		}
		return &ParsedLine{Kind: ParsedUse, Tool: core.ToolCall{Name: name, Args: args}, RawLine: s}
	}

	if strings.HasPrefix(s, "skill ") {
		toks, ok := tokenize(s[6:])
		if ok && len(toks) > 0 {
			parts := make([]string, len(toks))
			for i, t := range toks {
				parts[i] = t.val
			}
			return &ParsedLine{Kind: ParsedSkill, Text: strings.Join(parts, " "), RawLine: s}
		}
	}

	if strings.HasPrefix(s, "tick ") {
		toks, ok := tokenize(s[5:])
		if ok && len(toks) >= 1 && len(toks) <= 2 {
			if n, okID := parseID(toks[0]); okID {
				res := ""
				if len(toks) == 2 && toks[1].isText {
					res = toks[1].val
				}
				return &ParsedLine{Kind: ParsedTick, IntArg: n, Text: res, RawLine: s}
			}
		}
	}

	if strings.HasPrefix(s, "leave ") {
		toks, ok := tokenize(s[6:])
		if ok && len(toks) >= 2 && toks[len(toks)-1].isText && toks[len(toks)-1].val != "" {
			if n, okID := parseID(toks[0]); okID {
				if len(toks) == 2 {
					return &ParsedLine{Kind: ParsedLeave, IntArg: n, Text: toks[1].val, RawLine: s}
				}
				if len(toks) == 4 && !toks[1].isText && strings.ToLower(toks[1].val) == "at" {
					if at, okAt := parseID(toks[2]); okAt {
						return &ParsedLine{Kind: ParsedLeave, IntArg: n, AtID: at, HasAtID: true, Text: toks[3].val, RawLine: s}
					}
				}
			}
		}
	}

	if strings.HasPrefix(s, "fact ") {
		toks, ok := tokenize(s[5:])
		if ok && len(toks) == 1 && toks[0].isText && toks[0].val != "" {
			return &ParsedLine{Kind: ParsedFact, Text: toks[0].val, RawLine: s}
		}
	}

	if strings.HasPrefix(s, "show ") {
		toks, ok := tokenize(s[5:])
		if ok && len(toks) >= 1 && len(toks) <= 2 {
			if n, okID := parseID(toks[0]); okID {
				label := ""
				if len(toks) == 2 && toks[1].isText {
					label = toks[1].val
				}
				return &ParsedLine{Kind: ParsedShow, IntArg: n, Text: label, RawLine: s}
			}
		}
	}

	// Extract leading verb
	verbEnd := 0
	for verbEnd < len(s) && unicode.IsLetter(rune(s[verbEnd])) {
		verbEnd++
	}
	verb := strings.ToLower(s[:verbEnd])
	if _, known := usageHelp[verb]; !known {
		return nil
	}
	rest := s[verbEnd:]
	if rest != "" && !unicode.IsSpace(rune(rest[0])) {
		return &ParsedLine{Kind: ParsedMalformed, RawLine: s, Reason: "no space after " + verb}
	}

	toks, ok := tokenize(rest)
	if !ok {
		if verb == "done" || verb == "say" {
			words := strings.Trim(rest, " \t\"“”—–-:")
			if words != "" {
				k := core.ActionSay
				if verb == "done" {
					k = core.ActionDone
				}
				return &ParsedLine{Kind: ParsedAction, Action: core.Action{Kind: k, Text: words}, RawLine: s}
			}
		}
		return &ParsedLine{Kind: ParsedMalformed, RawLine: s, Reason: "quotes do not match"}
	}

	act, okAct := buildAction(verb, toks)
	if !okAct {
		if verb == "done" || verb == "say" {
			words := strings.Trim(rest, " \t\"“”—–-:")
			if words != "" {
				k := core.ActionSay
				if verb == "done" {
					k = core.ActionDone
				}
				return &ParsedLine{Kind: ParsedAction, Action: core.Action{Kind: k, Text: words}, RawLine: s}
			}
		}
		return &ParsedLine{Kind: ParsedMalformed, RawLine: s, Reason: usageHelp[verb]}
	}

	kind := ParsedAction
	if marked {
		kind = ParsedRisky
	}
	return &ParsedLine{Kind: kind, Action: act, RawLine: s}
}

func buildAction(verb string, args []token) (core.Action, bool) {
	switch verb {
	case "press":
		if len(args) != 1 {
			return core.Action{}, false
		}
		id, ok := parseID(args[0])
		return core.Action{Kind: core.ActionPress, TargetID: id, HasTarget: true}, ok
	case "double":
		if len(args) != 1 {
			return core.Action{}, false
		}
		id, ok := parseID(args[0])
		return core.Action{Kind: core.ActionDouble, TargetID: id, HasTarget: true}, ok
	case "menu":
		if len(args) != 1 {
			return core.Action{}, false
		}
		id, ok := parseID(args[0])
		return core.Action{Kind: core.ActionMenu, TargetID: id, HasTarget: true}, ok
	case "drag":
		if len(args) != 3 || args[1].isText || strings.ToLower(args[1].val) != "to" {
			return core.Action{}, false
		}
		a, okA := parseID(args[0])
		b, okB := parseID(args[2])
		if !okA || !okB || a == b {
			return core.Action{}, false
		}
		return core.Action{Kind: core.ActionDrag, TargetID: a, HasTarget: true, ToID: b}, true
	case "click":
		if len(args) != 2 && len(args) != 3 {
			return core.Action{}, false
		}
		x, okX := parseNum(args[0], true)
		y, okY := parseNum(args[1], false)
		if !okX || !okY {
			return core.Action{}, false
		}
		cnt := 1
		if len(args) == 3 {
			n, okN := parseNum(args[2], false)
			if !okN || n < 1 || n > 3 || n != float64(int(n)) {
				return core.Action{}, false
			}
			cnt = int(n)
		}
		return core.Action{Kind: core.ActionClick, X: x, Y: y, Count: cnt}, true
	case "type":
		if len(args) == 1 && args[0].isText && args[0].val != "" {
			return core.Action{Kind: core.ActionType, Text: args[0].val}, true
		}
		if len(args) == 2 {
			id, ok := parseID(args[0])
			if !ok {
				return core.Action{}, false
			}
			if (args[1].isText && args[1].val == "") || (!args[1].isText && args[1].val == "''") {
				return core.Action{Kind: core.ActionType, TargetID: id, HasTarget: true, Text: ""}, true
			}
			if args[1].isText {
				return core.Action{Kind: core.ActionType, TargetID: id, HasTarget: true, Text: args[1].val}, true
			}
		}
		return core.Action{}, false
	case "key":
		if len(args) != 1 {
			return core.Action{}, false
		}
		k, ok := NormalizeKey(args[0].val)
		return core.Action{Kind: core.ActionKey, Text: k}, ok
	case "scroll":
		if len(args) < 1 || len(args) > 4 || args[0].isText {
			return core.Action{}, false
		}
		dir := strings.ToLower(args[0].val)
		if dir != "up" && dir != "down" && dir != "left" && dir != "right" {
			return core.Action{}, false
		}
		rest := args[1:]
		var target int
		hasTarget := false
		if len(rest) >= 2 && !rest[len(rest)-2].isText && strings.ToLower(rest[len(rest)-2].val) == "at" {
			id, ok := parseID(rest[len(rest)-1])
			if !ok {
				return core.Action{}, false
			}
			target = id
			hasTarget = true
			rest = rest[:len(rest)-2]
		}
		pages := 1.0
		if len(rest) == 1 {
			n, ok := parseNum(rest[0], false)
			if !ok || n <= 0 || n > 50 {
				return core.Action{}, false
			}
			pages = n
		} else if len(rest) > 1 {
			return core.Action{}, false
		}
		return core.Action{Kind: core.ActionScroll, Direction: dir, Pages: pages, TargetID: target, HasTarget: hasTarget}, true
	case "open":
		if len(args) != 1 {
			return core.Action{}, false
		}
		if !args[0].isText && urlBareRe.MatchString(args[0].val) {
			return core.Action{Kind: core.ActionOpen, Text: args[0].val}, true
		}
		if args[0].isText && args[0].val != "" {
			return core.Action{Kind: core.ActionOpen, Text: args[0].val}, true
		}
		return core.Action{}, false
	case "wait":
		if len(args) != 1 {
			return core.Action{}, false
		}
		n, ok := parseNum(args[0], false)
		if !ok || n < 0 || n > 60000 {
			return core.Action{}, false
		}
		return core.Action{Kind: core.ActionWait, WaitMs: int(n)}, true
	case "say":
		if len(args) == 1 && args[0].isText && args[0].val != "" {
			return core.Action{Kind: core.ActionSay, Text: args[0].val}, true
		}
		return core.Action{}, false
	case "ask":
		if len(args) == 1 && args[0].isText && args[0].val != "" {
			return core.Action{Kind: core.ActionAsk, Text: args[0].val}, true
		}
		return core.Action{}, false
	case "done":
		if len(args) == 0 {
			return core.Action{Kind: core.ActionDone}, true
		}
		if len(args) == 1 && args[0].isText {
			return core.Action{Kind: core.ActionDone, Text: args[0].val}, true
		}
		return core.Action{}, false
	}
	return core.Action{}, false
}
