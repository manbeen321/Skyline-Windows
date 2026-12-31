//go:build !windows

package winplatform

import (
	"context"
	"fmt"
	"runtime"

	"skyline-windows/internal/core"
)

type stubRecorder struct{}

func (s *stubRecorder) Start(func(float64)) error { return fmt.Errorf("microphone recording requires Windows") }
func (s *stubRecorder) Stop() ([]byte, error)     { return nil, nil }
func (s *stubRecorder) IsRecording() bool         { return false }

type stubPlatform struct{ rec stubRecorder }

func NewPlatform() Platform { return &stubPlatform{} }

func (s *stubPlatform) Init()     {}
func (s *stubPlatform) Shutdown() {}
func (s *stubPlatform) Read(context.Context, bool) (core.ScreenState, error) {
	return core.ScreenState{AppName: "Preview", WindowTitle: "Non-Windows Preview"}, nil
}
func (s *stubPlatform) OpenApps() []string { return nil }
func (s *stubPlatform) Perform(context.Context, core.Action, core.ScreenState) core.ActionResult {
	return core.ActionResult{OK: false, Detail: "GUI automation runs on Windows 10"}
}
func (s *stubPlatform) Highlight(core.Rect, string)                               {}
func (s *stubPlatform) Recorder() AudioRecorder                                   { return &s.rec }
func (s *stubPlatform) StartTrayAndHotkeys(string, func(), func(), func(), func()) {}
func (s *stubPlatform) WatchDoubleEsc(func() bool, func())                        {}
func (s *stubPlatform) OpenPath(string) error                                     { return fmt.Errorf("requires Windows") }
func (s *stubPlatform) ReadClipboard() (string, error)                            { return "", fmt.Errorf("requires Windows") }
func (s *stubPlatform) PasteText(string) error                                    { return fmt.Errorf("requires Windows") }
func (s *stubPlatform) SetVolume(int, *bool) (string, error)                      { return "", fmt.Errorf("requires Windows") }
func (s *stubPlatform) SystemSummary() string {
	return fmt.Sprintf("Preview on %s/%s", runtime.GOOS, runtime.GOARCH)
}
