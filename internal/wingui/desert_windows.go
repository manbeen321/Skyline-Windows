//go:build windows

package wingui

import (
	"math"
	"time"
	"unsafe"

	"skyline-windows/internal/core"
)

type rgbColor struct{ r, g, b float64 }

type desertLight struct {
	sky   [3]rgbColor
	sunX  float64
	sunY  float64
	sunR  float64
	sand  [3]rgbColor
	flare float64
}

func hexRGB(h uint32) rgbColor {
	return rgbColor{
		r: float64((h >> 16) & 255),
		g: float64((h >> 8) & 255),
		b: float64(h & 255),
	}
}

func lerpF(a, b, t float64) float64 { return a + (b-a)*t }
func lerpC(a, b rgbColor, t float64) rgbColor {
	return rgbColor{lerpF(a.r, b.r, t), lerpF(a.g, b.g, t), lerpF(a.b, b.b, t)}
}

var moodLights = map[core.Mood]desertLight{
	core.MoodIdle:      {sky: [3]rgbColor{hexRGB(0xd9c79a), hexRGB(0xefdaa0), hexRGB(0xfcf3cf)}, sunX: 0.72, sunY: 0.46, sunR: 0.16, sand: [3]rgbColor{hexRGB(0xd3a264), hexRGB(0x8a5222), hexRGB(0x3a1a0a)}, flare: 0.12},
	core.MoodListening: {sky: [3]rgbColor{hexRGB(0xc98a35), hexRGB(0xe9c065), hexRGB(0xfef0b8)}, sunX: 0.65, sunY: 0.42, sunR: 0.22, sand: [3]rgbColor{hexRGB(0xdc9f4e), hexRGB(0x8f4e1a), hexRGB(0x34150a)}, flare: 0.28},
	core.MoodThinking:  {sky: [3]rgbColor{hexRGB(0x14222f), hexRGB(0x3f5f74), hexRGB(0xe0a262)}, sunX: 0.50, sunY: 0.45, sunR: 0.14, sand: [3]rgbColor{hexRGB(0xa9693a), hexRGB(0x4c2a1a), hexRGB(0x160a08)}, flare: 0.35},
	core.MoodActing:    {sky: [3]rgbColor{hexRGB(0x8f3f0c), hexRGB(0xd78529), hexRGB(0xffd98a)}, sunX: 0.58, sunY: 0.42, sunR: 0.34, sand: [3]rgbColor{hexRGB(0xd5802e), hexRGB(0x7a3710), hexRGB(0x260d05)}, flare: 0.35},
	core.MoodAsking:    {sky: [3]rgbColor{hexRGB(0x14222f), hexRGB(0x3f5f74), hexRGB(0xe0a262)}, sunX: 0.72, sunY: 0.52, sunR: 0.15, sand: [3]rgbColor{hexRGB(0xa9693a), hexRGB(0x4c2a1a), hexRGB(0x160a08)}, flare: 0.28},
	core.MoodDone:      {sky: [3]rgbColor{hexRGB(0xe6bd6c), hexRGB(0xf8e6ac), hexRGB(0xfffbe2)}, sunX: 0.55, sunY: 0.28, sunR: 0.19, sand: [3]rgbColor{hexRGB(0xe2b36c), hexRGB(0x9b602b), hexRGB(0x3f1c0b)}, flare: 0.85},
	core.MoodProblem:   {sky: [3]rgbColor{hexRGB(0x8a7a68), hexRGB(0xa8937a), hexRGB(0xbfa88a)}, sunX: 0.68, sunY: 0.36, sunR: 0.17, sand: [3]rgbColor{hexRGB(0xa08262), hexRGB(0x664a36), hexRGB(0x2a1a12)}, flare: 0.0},
	core.MoodStopped:   {sky: [3]rgbColor{hexRGB(0x15141d), hexRGB(0x3f2926), hexRGB(0x8a5233)}, sunX: 0.65, sunY: 0.88, sunR: 0.14, sand: [3]rgbColor{hexRGB(0x6d452b), hexRGB(0x3a2015), hexRGB(0x180a07)}, flare: 0.0},
}

func moodDisplayName(m core.Mood) string {
	switch m {
	case core.MoodListening:
		return "LISTENING"
	case core.MoodThinking:
		return "THINKING"
	case core.MoodActing:
		return "WORKING"
	case core.MoodAsking:
		return "YOUR ANSWER?"
	case core.MoodDone:
		return "DONE"
	case core.MoodProblem:
		return "PROBLEM"
	case core.MoodStopped:
		return "STOPPED"
	default:
		return "READY"
	}
}

// desertRenderer renders Skyline's animated Dune banner natively using GDI32 DIB sections (zero browser).
type desertRenderer struct {
	mood       core.Mood
	moodSince  time.Time
	cur        desertLight
	audioLevel float64
	phase      float64
}

func newDesertRenderer() *desertRenderer {
	return &desertRenderer{
		mood:      core.MoodIdle,
		moodSince: time.Now(),
		cur:       moodLights[core.MoodIdle],
	}
}

func (d *desertRenderer) setMood(m core.Mood) {
	if m != "" && m != d.mood {
		d.mood = m
		d.moodSince = time.Now()
	}
}

func (d *desertRenderer) step() {
	tgt, ok := moodLights[d.mood]
	if !ok {
		tgt = moodLights[core.MoodIdle]
	}
	const k = 0.10
	for i := 0; i < 3; i++ {
		d.cur.sky[i] = lerpC(d.cur.sky[i], tgt.sky[i], k)
		d.cur.sand[i] = lerpC(d.cur.sand[i], tgt.sand[i], k)
	}
	age := time.Since(d.moodSince).Seconds()
	sx, sy, sr := tgt.sunX, tgt.sunY, tgt.sunR
	if d.mood == core.MoodThinking {
		p := math.Mod(0.25+age*0.24, 1.0)
		sx = 0.12 + 0.76*p
		sy = 0.78 - 0.50*math.Sin(p*math.Pi)
	} else if d.mood == core.MoodListening {
		sr = 0.20 + d.audioLevel*0.12
	} else if d.mood == core.MoodActing {
		sr = 0.30 + 0.04*math.Sin(age*3.0)
	}
	d.cur.sunX = lerpF(d.cur.sunX, sx, 0.12)
	d.cur.sunY = lerpF(d.cur.sunY, sy, 0.12)
	d.cur.sunR = lerpF(d.cur.sunR, sr, 0.12)
	d.cur.flare = lerpF(d.cur.flare, tgt.flare, 0.10)
	d.audioLevel *= 0.85
	d.phase += 0.08
}

// paintBanner draws the animated Dune desert + text overlay onto hdc inside [0,0,w,h].
func (d *desertRenderer) paintBanner(hdc uintptr, w, h int, titleFont, labelFont, statusFont uintptr, providerText, statusText string) {
	if w <= 4 || h <= 4 {
		return
	}
	bih := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       int32(w),
		BiHeight:      -int32(h),
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 0,
	}
	var bits unsafe.Pointer
	hBmp, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bih)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBmp == 0 || bits == nil {
		return
	}
	defer procDeleteObject.Call(hBmp)

	pix := unsafe.Slice((*byte)(bits), w*h*4)

	sx := d.cur.sunX * float64(w)
	sy := d.cur.sunY * float64(h)
	sr := d.cur.sunR * float64(h)
	glowR := sr * (2.6 + d.cur.flare*1.2)
	waveAmp := 2.0
	if d.mood == core.MoodListening {
		waveAmp = 3.5 + d.audioLevel*13.0
	}

	// Precompute dune ridge heights per column for speed
	d1 := make([]float64, w)
	d2 := make([]float64, w)
	d3 := make([]float64, w)
	fh := float64(h)
	for x := 0; x < w; x++ {
		fx := float64(x)
		d1[x] = fh*0.66 + math.Sin(fx*0.011+d.phase*0.5)*(7+waveAmp*0.5)
		d2[x] = fh*0.76 + math.Sin(fx*0.015+d.phase*0.9+1.7)*(6+waveAmp*0.8)
		d3[x] = fh*0.86 + math.Sin(fx*0.021+d.phase*1.3+3.4)*(4+waveAmp)
	}

	for y := 0; y < h; y++ {
		fy := float64(y)
		t := fy / (fh * 0.85)
		if t > 1 {
			t = 1
		}
		var skyC rgbColor
		if t < 0.55 {
			skyC = lerpC(d.cur.sky[0], d.cur.sky[1], t/0.55)
		} else {
			skyC = lerpC(d.cur.sky[1], d.cur.sky[2], (t-0.55)/0.45)
		}
		// Subtle dark vignette at top & bottom for readable ClearType text
		scrim := 1.0
		if y < h/3 {
			scrim = 0.65 + 0.35*(fy/float64(h/3))
		} else if y > h*2/3 {
			scrim = 1.0 - 0.38*((fy-float64(h*2/3))/float64(h/3))
		}

		dy := fy - sy
		rowOff := y * w * 4
		for x := 0; x < w; x++ {
			var c rgbColor
			if fy >= d3[x] {
				c = d.cur.sand[2]
			} else if fy >= d2[x] {
				c = d.cur.sand[1]
			} else if fy >= d1[x] {
				c = d.cur.sand[0]
			} else {
				c = skyC
				dx := float64(x) - sx
				dist := math.Hypot(dx, dy)
				if dist < sr {
					c = rgbColor{255, 248, 222}
				} else if dist < glowR {
					g := 1.0 - (dist-sr)/(glowR-sr)
					g = g * g * (0.55 + d.cur.flare*0.35)
					c = lerpC(c, rgbColor{255, 222, 138}, g)
				}
			}
			r := clampByte(c.r * scrim)
			g := clampByte(c.g * scrim)
			b := clampByte(c.b * scrim)
			idx := rowOff + x*4
			pix[idx+0] = b
			pix[idx+1] = g
			pix[idx+2] = r
			pix[idx+3] = 255
		}
	}

	memDC, _, _ := procCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return
	}
	defer procDeleteDC.Call(memDC)
	oldBmp, _, _ := procSelectObject.Call(memDC, hBmp)
	defer procSelectObject.Call(memDC, oldBmp)

	// Draw crisp ClearType text directly onto the offscreen buffer (zero flicker)
	procSetBkMode.Call(memDC, 1) // TRANSPARENT

	// Brand: SKYLINE (top-left)
	oldFont, _, _ := procSelectObject.Call(memDC, titleFont)
	drawShadowText(memDC, "SKYLINE", rect{16, 12, int32(w / 2), 40}, colCream, 0x00000020)
	// Provider pill (top-right)
	procSelectObject.Call(memDC, labelFont)
	drawShadowText(memDC, providerText, rect{int32(w / 3), 14, int32(w - 16), 38}, colGold, 0x00000002|0x00000020|0x00008000)

	// Mood badge (bottom-left above status)
	drawShadowText(memDC, moodDisplayName(d.mood), rect{16, int32(h - 52), int32(w - 16), int32(h - 32)}, colTick, 0x00000020)

	// Status line (bottom-left)
	procSelectObject.Call(memDC, statusFont)
	drawShadowText(memDC, statusText, rect{16, int32(h - 30), int32(w - 16), int32(h - 6)}, colCream, 0x00000020|0x00008000)
	procSelectObject.Call(memDC, oldFont)

	const srccopy = 0x00CC0020
	procBitBlt.Call(hdc, 0, 0, uintptr(w), uintptr(h), memDC, 0, 0, srccopy)
}

func drawShadowText(hdc uintptr, s string, r rect, colorRef uintptr, flags uint32) {
	u16 := utf16Ptr(s)
	shadowR := rect{r.Left + 1, r.Top + 1, r.Right + 1, r.Bottom + 1}
	procSetTextColor.Call(hdc, rgbRef(16, 8, 4))
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16)), ^uintptr(0), uintptr(unsafe.Pointer(&shadowR)), uintptr(flags|0x00000800))
	procSetTextColor.Call(hdc, colorRef)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(u16)), ^uintptr(0), uintptr(unsafe.Pointer(&r)), uintptr(flags|0x00000800))
}

func clampByte(v float64) byte {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return byte(v)
}
