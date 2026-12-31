//go:build windows

package winplatform

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"skyline-windows/internal/core"
)

// Persistent PowerShell script using Windows 10 built-in .NET UIAutomationClient
// to read structured UI elements from Chrome, Edge, VS Code, Explorer, Office, UWP & Win32 apps.
const uiaWorkerScript = `
$ErrorActionPreference = 'SilentlyContinue'
Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName UIAutomationTypes

$maxItems = 260
$interactive = @(
  'ControlType.Button','ControlType.Edit','ControlType.Hyperlink','ControlType.CheckBox',
  'ControlType.RadioButton','ControlType.ComboBox','ControlType.ListItem','ControlType.MenuItem',
  'ControlType.TabItem','ControlType.TreeItem','ControlType.Text','ControlType.Document',
  'ControlType.Slider','ControlType.SplitButton','ControlType.DataItem'
)

while ($true) {
  $line = [Console]::In.ReadLine()
  if ($null -eq $line) { break }
  $line = $line.Trim()
  if ($line -eq 'QUIT') { break }
  $hwndInt = 0L
  if (-not [Int64]::TryParse($line, [ref]$hwndInt)) {
    Write-Output '{"elements":[]}'
    continue
  }
  try {
    $root = [System.Windows.Automation.AutomationElement]::FromHandle([IntPtr]$hwndInt)
    if ($null -eq $root) {
      Write-Output '{"elements":[]}'
      continue
    }
    $walker = [System.Windows.Automation.TreeWalker]::ControlViewWalker
    $queue = New-Object System.Collections.Generic.Queue[object]
    $queue.Enqueue(@($root, 0))
    $results = New-Object System.Collections.Generic.List[object]
    $url = ''
    $visited = 0

    while ($queue.Count -gt 0 -and $results.Count -lt $maxItems -and $visited -lt 900) {
      $pair = $queue.Dequeue()
      $el = $pair[0]
      $depth = $pair[1]
      $visited++

      $child = $walker.GetFirstChild($el)
      while ($null -ne $child -and $visited -lt 900) {
        if ($depth -lt 10) {
          $queue.Enqueue(@($child, $depth + 1))
        }
        $cur = $child.Current
        $off = $cur.IsOffscreen
        $rect = $cur.BoundingRectangle
        $ct = $cur.ControlType.ProgrammaticName
        $name = [string]$cur.Name
        $rectOk = (-not [Double]::IsNaN($rect.X)) -and (-not [Double]::IsNaN($rect.Y)) -and (-not [Double]::IsNaN($rect.Width)) -and (-not [Double]::IsNaN($rect.Height)) -and (-not [Double]::IsInfinity($rect.Width)) -and (-not [Double]::IsInfinity($rect.Height)) -and ($rect.Width -gt 2) -and ($rect.Height -gt 2)
        if (-not $off -and $rectOk) {
          $isPass = [bool]$cur.IsPassword
          $isEdit = ($ct -eq 'ControlType.Edit' -or $ct -eq 'ControlType.Document')
          $val = ''
          $hasVal = $false
          if (-not $isPass) {
            $vp = $null
            if ($child.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$vp)) {
              $val = [string]$vp.Current.Value
              if ($val.Length -gt 160) { $val = $val.Substring(0, 160) }
              $hasVal = $true
              if ($url -eq '' -and ($val.StartsWith('http://') -or $val.StartsWith('https://'))) {
                $url = ($val -split '\?')[0]
              }
            }
          }
          if ($name -ne '' -or $hasVal -or $isEdit -or $isPass) {
            if ($interactive -contains $ct -or $isEdit -or $isPass) {
              $results.Add([ordered]@{
                id = $results.Count + 1
                role = $ct
                label = if ($name.Length -gt 140) { $name.Substring(0,140) } else { $name }
                value = $val
                has_value = $hasVal
                frame = @{ x = [int]$rect.X; y = [int]$rect.Y; width = [int]$rect.Width; height = [int]$rect.Height }
                is_enabled = [bool]$cur.IsEnabled
                is_focused = [bool]$cur.HasKeyboardFocus
                is_secure = $isPass
                is_editable = $isEdit
              })
            }
          }
        }
        $child = $walker.GetNextSibling($child)
      }
    }
    $out = @{ address = $url; elements = @($results) } | ConvertTo-Json -Compress -Depth 4
    Write-Output $out
  } catch {
    Write-Output '{"elements":[]}'
  }
}
`

type uiaWorker struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	alive  bool
}

func startUIAWorker() *uiaWorker {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NoLogo", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", uiaWorkerScript)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if err := cmd.Start(); err != nil {
		return nil
	}
	return &uiaWorker{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdoutPipe, 1024*1024),
		alive:  true,
	}
}

func (w *uiaWorker) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.alive {
		_, _ = io.WriteString(w.stdin, "QUIT\n")
		_ = w.stdin.Close()
		_ = w.cmd.Process.Kill()
		w.alive = false
	}
}

type uiaResponse struct {
	Address  string         `json:"address"`
	Elements []core.Element `json:"elements"`
}

func (w *uiaWorker) Query(ctx context.Context, hwnd uintptr) ([]core.Element, string, error) {
	if w == nil {
		return nil, "", fmt.Errorf("UIA worker not running")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.alive {
		return nil, "", fmt.Errorf("UIA worker stopped")
	}

	if _, err := fmt.Fprintf(w.stdin, "%d\n", hwnd); err != nil {
		w.alive = false
		return nil, "", err
	}

	type readRes struct {
		line string
		err  error
	}
	ch := make(chan readRes, 1)
	go func() {
		line, err := w.stdout.ReadString('\n')
		ch <- readRes{line: line, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, "", ctx.Err()
	case <-time.After(3500 * time.Millisecond):
		return nil, "", fmt.Errorf("UIA query timed out")
	case r := <-ch:
		if r.err != nil {
			w.alive = false
			return nil, "", r.err
		}
		var parsed uiaResponse
		if err := json.Unmarshal([]byte(strings.TrimSpace(r.line)), &parsed); err != nil {
			return nil, "", err
		}
		return parsed.Elements, parsed.Address, nil
	}
}

func (p *WindowsPlatform) readElements(ctx context.Context, hwnd uintptr, frame core.Rect) ([]core.Element, string) {
	if p.uia != nil {
		if els, addr, err := p.uia.Query(ctx, hwnd); err == nil && len(els) > 0 {
			return els, addr
		}
	}
	// Instant Win32 EnumChildWindows fallback for classic Win32 dialogs / if UIA is slow.
	return enumWin32Children(hwnd), ""
}

func enumWin32Children(parent uintptr) []core.Element {
	var out []core.Element
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		if len(out) >= 200 {
			return 0
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var r winRect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		w := int(r.Right - r.Left)
		h := int(r.Bottom - r.Top)
		if w <= 2 || h <= 2 {
			return 1
		}
		cls := getClassName(hwnd)
		txt := getWindowText(hwnd)
		isEdit := strings.Contains(strings.ToLower(cls), "edit") || strings.Contains(strings.ToLower(cls), "richedit")
		if txt == "" && !isEdit {
			return 1
		}
		out = append(out, core.Element{
			ID:         len(out) + 1,
			Role:       cls,
			Label:      txt,
			Frame:      core.Rect{X: int(r.Left), Y: int(r.Top), Width: w, Height: h},
			IsEnabled:  true,
			IsEditable: isEdit,
		})
		return 1
	})
	procEnumChildWindows.Call(parent, cb, 0)
	return out
}
