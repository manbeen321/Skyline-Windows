//go:build windows && amd64

package winplatform

import (
	"testing"
	"unsafe"
)

// Compile-time & unit-test ABI verification for all Win32 x64 structs.
var (
	_ [40]byte  = [unsafe.Sizeof(inputEvent{})]byte{}
	_ [32]byte  = [unsafe.Sizeof(mouseInput{})]byte{}
	_ [24]byte  = [unsafe.Sizeof(keybdInput{})]byte{}
	_ [48]byte  = [unsafe.Sizeof(waveHdr{})]byte{}
	_ [80]byte  = [unsafe.Sizeof(wndClassExW{})]byte{}
	_ [48]byte  = [unsafe.Sizeof(msgStruct{})]byte{}
	_ [976]byte = [unsafe.Sizeof(notifyIconDataW{})]byte{}
	_ [32]byte  = [unsafe.Sizeof(iconInfo{})]byte{}
)

func TestWin64StructSizes(t *testing.T) {
	if unsafe.Sizeof(inputEvent{}) != 40 {
		t.Fatalf("INPUT size mismatch")
	}
}
