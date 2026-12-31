//go:build !windows

package wingui

import "fmt"

// RunNativeApp is a no-op stub on non-Windows hosts so unit tests compile cleanly.
func RunNativeApp(ctrl *Controller) {
	fmt.Println("Skyline native Win32 GUI runs on Windows 10 x64.")
}
