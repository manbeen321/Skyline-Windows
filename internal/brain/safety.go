package brain

import (
	"fmt"
	"os"
	"strings"
	"unicode"

	"skyline-windows/internal/core"
)

// SafetyGate faithfully ports Skyline's SafetyGate.swift & RiskWords.swift for Windows 10:
// - Never acts inside Skyline's own windows, Windows UAC/Credential prompts, or password managers.
// - Blocks unrequested terminals/shells (cmd, powershell, wt) unless the user asked for one.
// - Always asks confirmation before sending, posting, deleting, buying/paying, discarding,
//   submitting, changing security settings, or executing any `!`-marked risky action.
type SafetyGate struct {
	OwnPID       uint32
	ExcludedApps []string
}

func NewSafetyGate(excludedApps []string) *SafetyGate {
	return &SafetyGate{
		OwnPID:       uint32(os.Getpid()),
		ExcludedApps: excludedApps,
	}
}

var passwordManagers = []string{
	"1password", "keepass", "keepassxc", "bitwarden", "lastpass",
	"dashlane", "enpass", "nordpass", "roboform", "keeper", "protonpass",
}

var systemSecurityApps = []string{
	"consent.exe", "credentialuibroker.exe", "lockapp.exe",
	"logonui.exe", "smartscreen.exe", "sechealthui.exe",
}

var terminalApps = []string{
	"cmd", "cmd.exe", "powershell", "powershell.exe", "pwsh", "pwsh.exe",
	"windowsterminal", "wt", "wt.exe", "conhost", "git-bash", "mintty",
}

type riskRule struct {
	kind    string
	phrases []string
}

var riskRules = []riskRule{
	{
		kind: "send",
		phrases: []string{
			"send", "send now", "send email", "send message", "resend",
			"schedule send", "place call", "start call", "call now",
		},
	},
	{
		kind: "post",
		phrases: []string{
			"publish", "post", "post now", "post comment", "post reply",
			"tweet", "share now", "go live", "merge pull request",
			"create pull request", "deploy", "force push", "broadcast",
		},
	},
	{
		kind: "delete",
		phrases: []string{
			"delete", "delete forever", "erase", "remove", "move to trash",
			"move to recycle bin", "empty recycle bin", "empty trash", "empty bin",
			"clear all", "clear history", "clear browsing data", "wipe", "purge",
			"factory reset", "reset all", "reset settings", "uninstall",
			"unsubscribe", "cancel subscription", "cancel order", "cancel booking",
			"cancel account", "close account", "deactivate account", "format drive",
			"format disk", "drop database", "drop table", "revoke", "overwrite",
		},
	},
	{
		kind: "discard",
		phrases: []string{
			"discard", "discard changes", "discard draft", "don't save",
			"dont save", "close without saving", "revert changes",
		},
	},
	{
		kind: "buy",
		phrases: []string{
			"buy", "buy now", "purchase", "pay", "pay now", "place order",
			"order now", "submit order", "complete purchase", "complete payment",
			"confirm and pay", "checkout and pay", "book and pay", "send money",
			"transfer money", "transfer funds", "start subscription", "donate",
		},
	},
	{
		kind: "submit",
		phrases: []string{
			"submit", "sign and submit", "finish and submit", "turn in",
			"confirm order", "authorize",
		},
	},
	{
		kind: "security",
		phrases: []string{
			"turn off firewall", "disable firewall", "turn off antivirus",
			"disable defender", "real-time protection", "change password",
			"delete password", "allow remote", "disable protection",
		},
	},
}

func (g *SafetyGate) Assess(act core.Action, state core.ScreenState, request string, riskyMarked bool) core.Verdict {
	switch act.Kind {
	case core.ActionWait, core.ActionSay, core.ActionAsk, core.ActionDone:
		return core.Allow()
	case core.ActionOpen:
		return g.assessOpen(act.Text, request)
	}

	if reason := g.offLimits(state); reason != "" {
		return core.Refuse(reason)
	}

	switch act.Kind {
	case core.ActionScroll:
		return core.Allow()
	case core.ActionPress, core.ActionDouble:
		el := state.ElementByID(act.TargetID)
		if el == nil {
			return core.Refuse("That item is no longer on screen.")
		}
		if el.IsSecure {
			return core.Refuse("Only you can interact with a password field.")
		}
		if risk, _ := matchRisk(el.Label); risk != "" {
			return core.Confirm(fmt.Sprintf("%s \"%s\" in %s?", capitalizeRisk(risk), cleanOneLine(el.Label, 60), displayApp(state.AppName)))
		}
		if riskyMarked {
			return core.Confirm(fmt.Sprintf("Press \"%s\" in %s?", cleanOneLine(el.Label, 60), displayApp(state.AppName)))
		}
		return core.Allow()

	case core.ActionType:
		var target *core.Element
		if act.HasTarget {
			target = state.ElementByID(act.TargetID)
		} else {
			for i := range state.Elements {
				if state.Elements[i].IsFocused {
					target = &state.Elements[i]
					break
				}
			}
		}
		if target != nil && target.IsSecure {
			return core.Refuse("Only you can type into a password field.")
		}
		if riskyMarked {
			return core.Confirm(fmt.Sprintf("Type \"%s\" into %s?", cleanOneLine(act.Text, 50), displayApp(state.AppName)))
		}
		return core.Allow()

	case core.ActionKey:
		k := strings.ToLower(act.Text)
		if k == "alt+f4" || k == "ctrl+shift+delete" || k == "shift+delete" {
			return core.Confirm(fmt.Sprintf("Press %s in %s?", act.Text, displayApp(state.AppName)))
		}
		if riskyMarked {
			return core.Confirm(fmt.Sprintf("Press %s in %s?", act.Text, displayApp(state.AppName)))
		}
		return core.Allow()

	case core.ActionClick:
		if riskyMarked {
			return core.Confirm(fmt.Sprintf("Click (%d, %d) in %s?", int(act.X), int(act.Y), displayApp(state.AppName)))
		}
		return core.Allow()

	case core.ActionDrag:
		from := state.ElementByID(act.TargetID)
		to := state.ElementByID(act.ToID)
		if from == nil || to == nil {
			return core.Refuse("One of the drag elements is no longer on screen.")
		}
		if from.IsSecure || to.IsSecure {
			return core.Refuse("Only you can use a password field.")
		}
		if risk, _ := matchRisk(to.Label); risk != "" || strings.Contains(strings.ToLower(to.Label), "recycle bin") || strings.Contains(strings.ToLower(to.Label), "trash") {
			return core.Confirm(fmt.Sprintf("Drop \"%s\" onto \"%s\"?", cleanOneLine(from.Label, 40), cleanOneLine(to.Label, 40)))
		}
		if riskyMarked {
			return core.Confirm(fmt.Sprintf("Drag \"%s\" to \"%s\"?", cleanOneLine(from.Label, 40), cleanOneLine(to.Label, 40)))
		}
		return core.Allow()

	case core.ActionMenu:
		return core.Allow()
	}

	if riskyMarked {
		return core.Confirm(fmt.Sprintf("Proceed with %s in %s?", act.Kind, displayApp(state.AppName)))
	}
	return core.Allow()
}

func (g *SafetyGate) offLimits(state core.ScreenState) string {
	if g.OwnPID != 0 && state.PID == g.OwnPID {
		return "Only you can use Skyline's own windows."
	}
	appLower := strings.ToLower(state.AppName)
	titleLower := strings.ToLower(state.WindowTitle)
	if strings.Contains(titleLower, "skyline —") || appLower == "skyline.exe" {
		return "Only you can use Skyline's own windows."
	}
	for _, sec := range systemSecurityApps {
		if strings.EqualFold(state.AppName, sec) {
			return "Only you can answer Windows security and permission prompts."
		}
	}
	for _, pm := range passwordManagers {
		if strings.Contains(appLower, pm) || strings.Contains(titleLower, pm) {
			return fmt.Sprintf("Skyline never works in %s because it holds your passwords.", displayApp(state.AppName))
		}
	}
	for _, ex := range g.ExcludedApps {
		ex = strings.TrimSpace(strings.ToLower(ex))
		if ex == "" {
			continue
		}
		if strings.Contains(appLower, ex) || strings.Contains(titleLower, ex) {
			return fmt.Sprintf("You asked Skyline to stay out of %s.", displayApp(state.AppName))
		}
	}
	return ""
}

func (g *SafetyGate) assessOpen(target, request string) core.Verdict {
	lower := strings.ToLower(strings.TrimSpace(target))
	reqLower := strings.ToLower(request)

	for _, pm := range passwordManagers {
		if strings.Contains(lower, pm) {
			return core.Refuse("Skyline will not open password managers.")
		}
	}
	for _, ex := range g.ExcludedApps {
		ex = strings.TrimSpace(strings.ToLower(ex))
		if ex != "" && strings.Contains(lower, ex) {
			return core.Refuse(fmt.Sprintf("You asked Skyline to stay out of %s.", target))
		}
	}
	for _, term := range terminalApps {
		if lower == term || strings.HasSuffix(lower, "\\"+term) {
			if !mentionsTerminal(reqLower) {
				return core.Refuse("Skyline opens a terminal only when you explicitly ask for one.")
			}
		}
	}
	return core.Allow()
}

func mentionsTerminal(req string) bool {
	for _, kw := range []string{"terminal", "command prompt", "cmd", "powershell", "shell", "console"} {
		if strings.Contains(req, kw) {
			return true
		}
	}
	return false
}

func matchRisk(label string) (string, string) {
	words := foldWords(label)
	if len(words) == 0 {
		return "", ""
	}
	joined := " " + strings.Join(words, " ") + " "
	for _, neg := range []string{" cancel ", " undo ", " don't ", " dont ", " not ", " keep "} {
		if strings.Contains(joined, neg) {
			return "", ""
		}
	}
	for _, rule := range riskRules {
		for _, p := range rule.phrases {
			pw := foldWords(p)
			if len(pw) == 0 {
				continue
			}
			needle := " " + strings.Join(pw, " ") + " "
			if strings.Contains(joined, needle) {
				return rule.kind, p
			}
		}
	}
	return "", ""
}

func foldWords(s string) []string {
	var words []string
	var cur strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else if cur.Len() > 0 {
			words = append(words, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		words = append(words, cur.String())
	}
	return words
}

func capitalizeRisk(risk string) string {
	switch risk {
	case "send":
		return "Send"
	case "post":
		return "Post"
	case "delete":
		return "Delete"
	case "discard":
		return "Discard"
	case "buy":
		return "Confirm payment/order for"
	case "submit":
		return "Submit"
	case "security":
		return "Change security setting"
	default:
		return "Confirm"
	}
}

func displayApp(name string) string {
	if strings.TrimSpace(name) == "" {
		return "this window"
	}
	return strings.TrimSuffix(name, ".exe")
}

func phraseOf(s string) string { return s }
