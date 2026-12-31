package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"skyline-windows/internal/core"
)

func TestToolboxHomeSandboxAndUndo(t *testing.T) {
	home := t.TempDir()
	tb := NewToolbox(home, nil)

	// Path traversal outside Home must be refused
	if v := tb.Assess(core.ToolCall{Name: "read_text", Args: []string{"../../etc/passwd"}}); v.Kind != core.VerdictRefuse {
		t.Fatalf("expected refuse outside home, got %+v", v)
	}

	// Save a new file (allowed without confirm)
	if v := tb.Assess(core.ToolCall{Name: "save_text", Args: []string{"Desktop/hello.txt", "hi"}}); v.Kind != core.VerdictAllow {
		t.Fatalf("expected allow for new file, got %+v", v)
	}
	res := tb.Run(context.Background(), core.ToolCall{Name: "save_text", Args: []string{"Desktop/hello.txt", "hi"}})
	if !res.OK {
		t.Fatalf("save_text failed: %s", res.Detail)
	}

	// Overwriting existing file must require confirmation
	if v := tb.Assess(core.ToolCall{Name: "save_text", Args: []string{"Desktop/hello.txt", "new"}}); v.Kind != core.VerdictConfirm {
		t.Fatalf("expected confirm on overwrite, got %+v", v)
	}

	// Move & Undo
	mv := tb.Run(context.Background(), core.ToolCall{Name: "move_files", Args: []string{"Desktop/hello.txt", "Archive"}})
	if !mv.OK {
		t.Fatalf("move_files failed: %s", mv.Detail)
	}
	if _, err := os.Stat(filepath.Join(home, "Archive", "hello.txt")); err != nil {
		t.Fatalf("expected file in Archive: %v", err)
	}
	undo := tb.Run(context.Background(), core.ToolCall{Name: "undo_files"})
	if !undo.OK {
		t.Fatalf("undo_files failed: %s", undo.Detail)
	}
	if _, err := os.Stat(filepath.Join(home, "Desktop", "hello.txt")); err != nil {
		t.Fatalf("expected file restored to Desktop: %v", err)
	}
}
