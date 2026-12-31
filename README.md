# Skyline for Windows 10

A **100% native**, single-file Windows 10 (64-bit) desktop `.exe` port inspired by [Ashcarnage/Skyline](https://github.com/Ashcarnage/Skyline) (MIT), with native **Google AI (Gemini) API** and **OpenRouter** support — **no Chrome, no Edge, no browser window, no Electron, no Python, no Node.js**.

## Features
- **Pure Native Win32 Desktop App (`Skyline.exe`)** — renders its own Windows 10 Dark Mode desktop window, animated GDI Dune desert banner, native Settings dialog, native Skills manager, and System Tray icon directly inside a single ~6 MB `.exe`.
- **Google AI (Gemini) API + Auto-Detected Scrollable Model Picker** — paste your Google AI Studio (or OpenRouter) API key in **Settings** and Skyline automatically queries your account's available models (Gemini 4, Gemini 3, Gemini 2.5, Live models, Flash, Pro, etc.) into a searchable, scrollable picker.
- **Text + Voice Commands** — type in the command box (press `Enter`), click **Mic**, or press `Ctrl+Shift+Space` globally to record from your Windows 10 microphone (`winmm.dll`) and transcribe directly with Gemini.
- **Windows 10 Native Automation** — Per-Monitor DPI-aware UI Automation element reading, `PrintWindow`/`BitBlt` screenshots (with password fields masked black), `SendInput` clicking/typing/scrolling/dragging/key chords, and home-sandboxed direct tools (`list_files`, `find_files`, `save_text`, `move_files`, `rename_file`, `undo_files`, `paste`, `set_volume`, `system_info`).
- **Safety First** — never touches password managers, Windows UAC/security prompts, or Skyline's own window; asks confirmation before sending, posting, deleting, buying/paying, discarding, or changing security settings; press `Esc` twice anywhere for an instant emergency stop.
- **Encrypted Key Storage** — API keys are encrypted locally with Windows DPAPI (`CryptProtectData`).

## Quick Start on Windows 10
1. Copy **`Skyline.exe`** to any folder on your Windows 10 (64-bit) PC.
2. Double-click **`Skyline.exe`** (if SmartScreen warns about an unsigned binary, click **More info → Run anyway**).
3. Click **Settings / API Key**, choose **Google AI (Gemini)** (or **OpenRouter**), paste your API key — models auto-detect into the scrollable list — click your desired model, click **Test Connection**, and click **Save Settings**.

## Building from Source
```bash
go test -v ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./...
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H=windowsgui -s -w" -o Skyline.exe ./cmd/skyline
```

## License
MIT License. Adapted for Windows 10 from [Ashcarnage/Skyline](https://github.com/Ashcarnage/Skyline) (MIT).
