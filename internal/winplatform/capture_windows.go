//go:build windows

package winplatform

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"unsafe"

	"skyline-windows/internal/core"
)

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

// captureWindowJPEG captures a Windows 10 window using PrintWindow (PW_RENDERFULLCONTENT)
// with BitBlt fallback, masks password fields in black, scales down to max 1280px wide,
// and encodes as JPEG.
func captureWindowJPEG(hwnd uintptr, frame core.Rect, maskRects []core.Rect) ([]byte, int, int, error) {
	w := frame.Width
	h := frame.Height
	if w <= 0 || h <= 0 || w > 8000 || h > 8000 {
		return nil, 0, 0, fmt.Errorf("invalid window dimensions %dx%d", w, h)
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, 0, 0, fmt.Errorf("GetDC failed")
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, 0, 0, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)

	bmp, _, _ := procCreateCompatibleBitmap.Call(screenDC, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, 0, 0, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(bmp)

	oldObj, _, _ := procSelectObject.Call(memDC, bmp)
	defer procSelectObject.Call(memDC, oldObj)

	// PW_RENDERFULLCONTENT (0x00000002) renders DirectComposition / Chrome / Edge / Electron on Windows 10.
	const pwRenderFullContent = 0x00000002
	ok, _, _ := procPrintWindow.Call(hwnd, memDC, pwRenderFullContent)
	if ok == 0 {
		const srccopy = 0x00CC0020
		procBitBlt.Call(memDC, 0, 0, uintptr(w), uintptr(h), screenDC, uintptr(frame.X), uintptr(frame.Y), srccopy)
	}

	bih := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       int32(w),
		BiHeight:      -int32(h), // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 0, // BI_RGB
	}

	pixels := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(
		memDC, bmp, 0, uintptr(h),
		uintptr(unsafe.Pointer(&pixels[0])),
		uintptr(unsafe.Pointer(&bih)),
		0, // DIB_RGB_COLORS
	)
	if lines == 0 {
		return nil, 0, 0, fmt.Errorf("GetDIBits failed")
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// Convert BGRA -> RGBA
	for i := 0; i < len(pixels); i += 4 {
		img.Pix[i] = pixels[i+2]
		img.Pix[i+1] = pixels[i+1]
		img.Pix[i+2] = pixels[i]
		img.Pix[i+3] = 255
	}

	// Mask any password fields with solid black so credentials never leave the PC.
	black := color.RGBA{0, 0, 0, 255}
	for _, mr := range maskRects {
		x0 := clampInt(mr.X-frame.X, 0, w)
		y0 := clampInt(mr.Y-frame.Y, 0, h)
		x1 := clampInt(mr.X+mr.Width-frame.X, 0, w)
		y1 := clampInt(mr.Y+mr.Height-frame.Y, 0, h)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.SetRGBA(x, y, black)
			}
		}
	}

	// Downscale if wider than 1280px so Gemini/OpenRouter latency stays low.
	outImg := img
	outW, outH := w, h
	const maxW = 1280
	if w > maxW {
		outW = maxW
		outH = int(float64(h) * float64(maxW) / float64(w))
		if outH < 1 {
			outH = 1
		}
		outImg = resizeNearest(img, outW, outH)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, outImg, &jpeg.Options{Quality: 78}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), outW, outH, nil
}

func resizeNearest(src *image.RGBA, dstW, dstH int) *image.RGBA {
	srcBounds := src.Bounds()
	srcW := srcBounds.Dx()
	srcH := srcBounds.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := y * srcH / dstH
		for x := 0; x < dstW; x++ {
			sx := x * srcW / dstW
			si := sy*src.Stride + sx*4
			di := y*dst.Stride + x*4
			dst.Pix[di] = src.Pix[si]
			dst.Pix[di+1] = src.Pix[si+1]
			dst.Pix[di+2] = src.Pix[si+2]
			dst.Pix[di+3] = 255
		}
	}
	return dst
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
