package tools

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"skyline-windows/internal/core"
)

// SystemHooks provides Windows OS operations needed by direct tools (clipboard, open, volume, disk).
type SystemHooks interface {
	OpenPath(path string) error
	ReadClipboard() (string, error)
	PasteText(text string) error
	SetVolume(level int, mute *bool) (string, error)
	SystemSummary() string
}

type undoRecord struct {
	from string
	to   string
}

// Toolbox implements fast direct operations safely sandboxed inside the user's Home directory.
type Toolbox struct {
	Home  string
	Hooks SystemHooks

	mu   sync.Mutex
	undo []undoRecord
}

func NewToolbox(home string, hooks SystemHooks) *Toolbox {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return &Toolbox{Home: home, Hooks: hooks}
}

func (tb *Toolbox) Offered(request string) []core.ToolInfo {
	all := []core.ToolInfo{
		{Name: "list_files", Usage: `use list_files "Downloads";`, Help: "List files and folders inside a folder under your user profile (Desktop, Downloads, Documents, Pictures, etc.)."},
		{Name: "find_files", Usage: `use find_files "Documents" "invoice";`, Help: "Search recursively for filenames matching a keyword inside a folder."},
		{Name: "read_text", Usage: `use read_text "Desktop/notes.txt";`, Help: "Read a text, markdown, CSV, or JSON file (up to 32 KB)."},
		{Name: "save_text", Usage: `use save_text "Desktop/report.md" "text";`, Help: "Create or save a text file under your user profile."},
		{Name: "move_files", Usage: `use move_files "Downloads/a.pdf" "Documents/Invoices";`, Help: "Move a file into a destination folder (creates destination folder if needed; undoable)."},
		{Name: "rename_file", Usage: `use rename_file "Downloads/old.txt" "new.txt";`, Help: "Rename a file in place (undoable)."},
		{Name: "open_file", Usage: `use open_file "Documents/budget.xlsx";`, Help: "Open a file with its default Windows application."},
		{Name: "paste", Usage: `use paste "long text";`, Help: "Put text on the clipboard and press Ctrl+V into the currently focused field."},
		{Name: "read_clipboard", Usage: `use read_clipboard;`, Help: "Read the current Windows clipboard text."},
		{Name: "set_volume", Usage: `use set_volume "30";`, Help: "Set Windows master volume (0-100) or pass \"mute\" / \"unmute\"."},
		{Name: "system_info", Usage: `use system_info;`, Help: "Check Windows storage space, memory, and current date/time."},
	}
	tb.mu.Lock()
	hasUndo := len(tb.undo) > 0
	tb.mu.Unlock()
	if hasUndo {
		all = append(all, core.ToolInfo{
			Name:  "undo_files",
			Usage: `use undo_files;`,
			Help:  "Undo the most recent move_files or rename_file operation.",
		})
	}
	return all
}

func (tb *Toolbox) resolveSafePath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty path")
	}
	homeAbs, err := filepath.Abs(tb.Home)
	if err != nil {
		return "", err
	}
	var candidate string
	if strings.HasPrefix(raw, "~/") || strings.HasPrefix(raw, `~\`) {
		candidate = filepath.Join(homeAbs, raw[2:])
	} else if filepath.IsAbs(raw) {
		candidate = raw
	} else {
		candidate = filepath.Join(homeAbs, raw)
	}
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(homeAbs, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("for safety, file tools only operate inside your user folder (%s)", homeAbs)
	}
	return abs, nil
}

func (tb *Toolbox) Assess(call core.ToolCall) core.Verdict {
	switch call.Name {
	case "save_text":
		if len(call.Args) >= 1 {
			p, err := tb.resolveSafePath(call.Args[0])
			if err != nil {
				return core.Refuse(err.Error())
			}
			if _, statErr := os.Stat(p); statErr == nil {
				return core.Confirm(fmt.Sprintf("Replace existing file %s?", filepath.Base(p)))
			}
		}
	case "list_files", "find_files", "read_text", "open_file":
		if len(call.Args) >= 1 {
			if _, err := tb.resolveSafePath(call.Args[0]); err != nil {
				return core.Refuse(err.Error())
			}
		}
	case "move_files", "rename_file":
		if len(call.Args) >= 1 {
			if _, err := tb.resolveSafePath(call.Args[0]); err != nil {
				return core.Refuse(err.Error())
			}
		}
		if call.Name == "move_files" && len(call.Args) >= 2 {
			if _, err := tb.resolveSafePath(call.Args[1]); err != nil {
				return core.Refuse(err.Error())
			}
		}
	}
	return core.Allow()
}

func (tb *Toolbox) Run(ctx context.Context, call core.ToolCall) core.ToolResult {
	switch call.Name {
	case "list_files":
		target := "."
		if len(call.Args) >= 1 {
			target = call.Args[0]
		}
		dir, err := tb.resolveSafePath(target)
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		var lines []string
		for i, e := range entries {
			if i >= 120 {
				lines = append(lines, fmt.Sprintf("... (%d more)", len(entries)-120))
				break
			}
			kind := "file"
			if e.IsDir() {
				kind = "folder"
			}
			info, _ := e.Info()
			sizeStr := ""
			if info != nil && !e.IsDir() {
				sizeStr = fmt.Sprintf(" (%d B)", info.Size())
			}
			lines = append(lines, fmt.Sprintf("%s [%s]%s", e.Name(), kind, sizeStr))
		}
		return core.ToolResult{
			OK:     true,
			Detail: fmt.Sprintf("listed %d items in %s", len(entries), target),
			Note:   fmt.Sprintf("Files in %s:\n%s", dir, strings.Join(lines, "\n")),
		}

	case "find_files":
		if len(call.Args) < 2 {
			return core.ToolResult{OK: false, Detail: `usage: use find_files "Folder" "keyword"`}
		}
		dir, err := tb.resolveSafePath(call.Args[0])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		needle := strings.ToLower(call.Args[1])
		var matches []string
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || len(matches) >= 50 {
				return nil
			}
			if strings.Contains(strings.ToLower(d.Name()), needle) {
				rel, _ := filepath.Rel(tb.Home, p)
				matches = append(matches, rel)
			}
			return nil
		})
		return core.ToolResult{
			OK:     true,
			Detail: fmt.Sprintf("found %d matches for %q", len(matches), call.Args[1]),
			Note:   "Search matches:\n" + strings.Join(matches, "\n"),
		}

	case "read_text":
		if len(call.Args) < 1 {
			return core.ToolResult{OK: false, Detail: `usage: use read_text "path"`}
		}
		p, err := tb.resolveSafePath(call.Args[0])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		if len(data) > 32*1024 {
			data = append(data[:32*1024], []byte("\n...(truncated)")...)
		}
		return core.ToolResult{
			OK:     true,
			Detail: fmt.Sprintf("read %d bytes from %s", len(data), filepath.Base(p)),
			Note:   fmt.Sprintf("Contents of %s:\n%s", call.Args[0], string(data)),
		}

	case "save_text":
		if len(call.Args) < 2 {
			return core.ToolResult{OK: false, Detail: `usage: use save_text "path" "content"`}
		}
		p, err := tb.resolveSafePath(call.Args[0])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		if err := os.WriteFile(p, []byte(call.Args[1]), 0o644); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		return core.ToolResult{OK: true, Detail: fmt.Sprintf("saved %s (%d bytes)", call.Args[0], len(call.Args[1]))}

	case "move_files":
		if len(call.Args) < 2 {
			return core.ToolResult{OK: false, Detail: `usage: use move_files "src" "dest_folder"`}
		}
		src, err := tb.resolveSafePath(call.Args[0])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		dstDir, err := tb.resolveSafePath(call.Args[1])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		dst := filepath.Join(dstDir, filepath.Base(src))
		if _, err := os.Stat(dst); err == nil {
			return core.ToolResult{OK: false, Detail: "destination file already exists: " + filepath.Base(dst)}
		}
		if err := os.Rename(src, dst); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		tb.mu.Lock()
		tb.undo = append(tb.undo, undoRecord{from: src, to: dst})
		tb.mu.Unlock()
		return core.ToolResult{OK: true, Detail: fmt.Sprintf("moved %s to %s", filepath.Base(src), call.Args[1])}

	case "rename_file":
		if len(call.Args) < 2 {
			return core.ToolResult{OK: false, Detail: `usage: use rename_file "src" "new_name"`}
		}
		src, err := tb.resolveSafePath(call.Args[0])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		newName := filepath.Base(strings.TrimSpace(call.Args[1]))
		if newName == "" || newName == "." || newName == ".." {
			return core.ToolResult{OK: false, Detail: "invalid new filename"}
		}
		dst := filepath.Join(filepath.Dir(src), newName)
		if _, err := os.Stat(dst); err == nil {
			return core.ToolResult{OK: false, Detail: "target filename already exists"}
		}
		if err := os.Rename(src, dst); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		tb.mu.Lock()
		tb.undo = append(tb.undo, undoRecord{from: src, to: dst})
		tb.mu.Unlock()
		return core.ToolResult{OK: true, Detail: fmt.Sprintf("renamed %s to %s", filepath.Base(src), newName)}

	case "undo_files":
		tb.mu.Lock()
		if len(tb.undo) == 0 {
			tb.mu.Unlock()
			return core.ToolResult{OK: false, Detail: "nothing to undo"}
		}
		rec := tb.undo[len(tb.undo)-1]
		tb.undo = tb.undo[:len(tb.undo)-1]
		tb.mu.Unlock()
		if err := os.Rename(rec.to, rec.from); err != nil {
			return core.ToolResult{OK: false, Detail: "undo failed: " + err.Error()}
		}
		return core.ToolResult{OK: true, Detail: fmt.Sprintf("restored %s", filepath.Base(rec.from))}

	case "open_file":
		if len(call.Args) < 1 {
			return core.ToolResult{OK: false, Detail: `usage: use open_file "path"`}
		}
		p, err := tb.resolveSafePath(call.Args[0])
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		if tb.Hooks == nil {
			return core.ToolResult{OK: false, Detail: "OS open hook unavailable"}
		}
		if err := tb.Hooks.OpenPath(p); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		return core.ToolResult{OK: true, Detail: "opened " + filepath.Base(p)}

	case "paste":
		if len(call.Args) < 1 {
			return core.ToolResult{OK: false, Detail: `usage: use paste "text"`}
		}
		if tb.Hooks == nil {
			return core.ToolResult{OK: false, Detail: "clipboard hook unavailable"}
		}
		if err := tb.Hooks.PasteText(call.Args[0]); err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		return core.ToolResult{OK: true, Detail: fmt.Sprintf("pasted %d characters", len(call.Args[0]))}

	case "read_clipboard":
		if tb.Hooks == nil {
			return core.ToolResult{OK: false, Detail: "clipboard hook unavailable"}
		}
		txt, err := tb.Hooks.ReadClipboard()
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		return core.ToolResult{OK: true, Detail: fmt.Sprintf("read %d chars from clipboard", len(txt)), Note: "Clipboard:\n" + txt}

	case "set_volume":
		if len(call.Args) < 1 {
			return core.ToolResult{OK: false, Detail: `usage: use set_volume "30" or "mute"`}
		}
		if tb.Hooks == nil {
			return core.ToolResult{OK: false, Detail: "volume hook unavailable"}
		}
		arg := strings.ToLower(strings.TrimSpace(call.Args[0]))
		if arg == "mute" {
			m := true
			msg, err := tb.Hooks.SetVolume(-1, &m)
			if err != nil {
				return core.ToolResult{OK: false, Detail: err.Error()}
			}
			return core.ToolResult{OK: true, Detail: msg}
		}
		if arg == "unmute" {
			m := false
			msg, err := tb.Hooks.SetVolume(-1, &m)
			if err != nil {
				return core.ToolResult{OK: false, Detail: err.Error()}
			}
			return core.ToolResult{OK: true, Detail: msg}
		}
		lvl, err := strconv.Atoi(strings.TrimSuffix(arg, "%"))
		if err != nil || lvl < 0 || lvl > 100 {
			return core.ToolResult{OK: false, Detail: "volume must be 0-100, mute, or unmute"}
		}
		msg, err := tb.Hooks.SetVolume(lvl, nil)
		if err != nil {
			return core.ToolResult{OK: false, Detail: err.Error()}
		}
		return core.ToolResult{OK: true, Detail: msg}

	case "system_info":
		if tb.Hooks != nil {
			info := tb.Hooks.SystemSummary()
			return core.ToolResult{OK: true, Detail: "checked system info", Note: info}
		}
		return core.ToolResult{OK: true, Detail: "checked system info", Note: fmt.Sprintf("OS: %s/%s, CPUs: %d", runtime.GOOS, runtime.GOARCH, runtime.NumCPU())}
	}
	return core.ToolResult{OK: false, Detail: "unknown tool: " + call.Name}
}
