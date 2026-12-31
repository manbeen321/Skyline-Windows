package winplatform

import (
	"context"

	"skyline-windows/internal/core"
	"skyline-windows/internal/tools"
)

// AudioRecorder captures microphone audio as 16kHz 16-bit mono PCM WAV.
type AudioRecorder interface {
	Start(onLevel func(float64)) error
	Stop() ([]byte, error)
	IsRecording() bool
}

// Platform bundles all native Windows 10 OS integrations behind a clean facade.
type Platform interface {
	tools.SystemHooks
	Init()
	Shutdown()
	Read(ctx context.Context, withImage bool) (core.ScreenState, error)
	OpenApps() []string
	Perform(ctx context.Context, act core.Action, state core.ScreenState) core.ActionResult
	Highlight(rect core.Rect, label string)
	Recorder() AudioRecorder
	StartTrayAndHotkeys(hotkey string, onOpen, onVoice, onStop, onQuit func())
	WatchDoubleEsc(enabled func() bool, onStop func())
}
