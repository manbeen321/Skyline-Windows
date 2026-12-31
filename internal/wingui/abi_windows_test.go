//go:build windows && amd64

package wingui

import (
	"testing"
	"unsafe"
)

// Compile-time Windows x64 ABI verification for Win32 GUI structs.
var (
	_ [80]byte = [unsafe.Sizeof(wndClassExW{})]byte{}
	_ [48]byte = [unsafe.Sizeof(msgStruct{})]byte{}
	_ [72]byte = [unsafe.Sizeof(paintStruct{})]byte{}
	_ [40]byte = [unsafe.Sizeof(bitmapInfoHeader{})]byte{}
)

func TestWinguiStructSizes(t *testing.T) {
	if unsafe.Sizeof(paintStruct{}) != 72 {
		t.Fatalf("PAINTSTRUCT size mismatch")
	}
}
