//go:build windows

package winplatform

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

var (
	procWaveInOpen            = winmm.NewProc("waveInOpen")
	procWaveInPrepareHeader   = winmm.NewProc("waveInPrepareHeader")
	procWaveInUnprepareHeader = winmm.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer       = winmm.NewProc("waveInAddBuffer")
	procWaveInStart           = winmm.NewProc("waveInStart")
	procWaveInStop            = winmm.NewProc("waveInStop")
	procWaveInReset           = winmm.NewProc("waveInReset")
	procWaveInClose           = winmm.NewProc("waveInClose")
)

const (
	waveFormatPCM   = 1
	waveMapper      = 0xFFFFFFFF
	whdrDone        = 0x00000001
	sampleRateHz    = 16000
	bitsPerSample   = 16
	numChannels     = 1
	chunkMs         = 100
	chunkByteLength = sampleRateHz * (bitsPerSample / 8) * numChannels * chunkMs / 1000
)

type waveFormatEx struct {
	WFormatTag      uint16
	NChannels       uint16
	NSamplesPerSec  uint32
	NAvgBytesPerSec uint32
	NBlockAlign     uint16
	WBitsPerSample  uint16
	CbSize          uint16
}

type waveHdr struct {
	LpData          uintptr
	DwBufferLength  uint32
	DwBytesRecorded uint32
	DwUser          uintptr
	DwFlags         uint32
	DwLoops         uint32
	LpNext          uintptr
	Reserved        uintptr
}

type winMMRecorder struct {
	mu        sync.Mutex
	recording bool
	hWaveIn   uintptr
	stopCh    chan struct{}
	doneCh    chan struct{}
	pcm       bytes.Buffer
}

func newWinMMRecorder() *winMMRecorder {
	return &winMMRecorder{}
}

func (r *winMMRecorder) IsRecording() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.recording
}

// Start begins recording 16kHz 16-bit mono PCM audio from the default Windows microphone.
func (r *winMMRecorder) Start(onLevel func(float64)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.recording {
		return nil
	}

	wfx := waveFormatEx{
		WFormatTag:      waveFormatPCM,
		NChannels:       numChannels,
		NSamplesPerSec:  sampleRateHz,
		WBitsPerSample:  bitsPerSample,
		NBlockAlign:     numChannels * bitsPerSample / 8,
		NAvgBytesPerSec: sampleRateHz * numChannels * bitsPerSample / 8,
		CbSize:          0,
	}

	var hWaveIn uintptr
	mmres, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&hWaveIn)),
		uintptr(waveMapper),
		uintptr(unsafe.Pointer(&wfx)),
		0, 0, 0, // CALLBACK_NULL (polled cleanly from goroutine — safe with Go GC)
	)
	if mmres != 0 {
		return fmt.Errorf("could not open Windows microphone (winmm error %d) — check Windows microphone privacy permissions", mmres)
	}

	const numBufs = 4
	bufs := make([][]byte, numBufs)
	hdrs := make([]waveHdr, numBufs)
	for i := 0; i < numBufs; i++ {
		bufs[i] = make([]byte, chunkByteLength)
		hdrs[i] = waveHdr{
			LpData:         uintptr(unsafe.Pointer(&bufs[i][0])),
			DwBufferLength: uint32(len(bufs[i])),
		}
		procWaveInPrepareHeader.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
		procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
	}

	mmres, _, _ = procWaveInStart.Call(hWaveIn)
	if mmres != 0 {
		procWaveInClose.Call(hWaveIn)
		return fmt.Errorf("waveInStart failed (code %d)", mmres)
	}

	r.pcm.Reset()
	r.hWaveIn = hWaveIn
	r.recording = true
	r.stopCh = make(chan struct{})
	r.doneCh = make(chan struct{})

	go func() {
		defer close(r.doneCh)
		ticker := time.NewTicker(30 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-r.stopCh:
				procWaveInStop.Call(hWaveIn)
				procWaveInReset.Call(hWaveIn)
				// Drain any final recorded bytes
				for i := 0; i < numBufs; i++ {
					if hdrs[i].DwBytesRecorded > 0 {
						n := int(hdrs[i].DwBytesRecorded)
						if n > len(bufs[i]) {
							n = len(bufs[i])
						}
						r.mu.Lock()
						r.pcm.Write(bufs[i][:n])
						r.mu.Unlock()
					}
					procWaveInUnprepareHeader.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
				}
				procWaveInClose.Call(hWaveIn)
				runtime.KeepAlive(bufs)
				runtime.KeepAlive(hdrs)
				return
			case <-ticker.C:
				for i := 0; i < numBufs; i++ {
					if hdrs[i].DwFlags&whdrDone != 0 {
						n := int(hdrs[i].DwBytesRecorded)
						if n > 0 && n <= len(bufs[i]) {
							chunk := bufs[i][:n]
							r.mu.Lock()
							r.pcm.Write(chunk)
							r.mu.Unlock()
							if onLevel != nil {
								onLevel(computeRMSLevel(chunk))
							}
						}
						// Re-queue buffer for continuous capture
						procWaveInUnprepareHeader.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
						hdrs[i].DwFlags = 0
						hdrs[i].DwBytesRecorded = 0
						procWaveInPrepareHeader.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
						procWaveInAddBuffer.Call(hWaveIn, uintptr(unsafe.Pointer(&hdrs[i])), unsafe.Sizeof(hdrs[i]))
					}
				}
			}
		}
	}()
	return nil
}

// Stop ends microphone recording and returns a valid RIFF/WAVE byte slice.
func (r *winMMRecorder) Stop() ([]byte, error) {
	r.mu.Lock()
	if !r.recording {
		r.mu.Unlock()
		return nil, nil
	}
	r.recording = false
	stopCh := r.stopCh
	doneCh := r.doneCh
	r.mu.Unlock()

	close(stopCh)
	<-doneCh

	r.mu.Lock()
	raw := append([]byte(nil), r.pcm.Bytes()...)
	r.pcm.Reset()
	r.mu.Unlock()

	if len(raw) == 0 {
		return nil, nil
	}
	return encodePCMToWAV(raw, sampleRateHz, numChannels, bitsPerSample), nil
}

func computeRMSLevel(pcm16 []byte) float64 {
	samples := len(pcm16) / 2
	if samples == 0 {
		return 0
	}
	var sum float64
	for i := 0; i+1 < len(pcm16); i += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm16[i : i+2]))
		f := float64(v) / 32768.0
		sum += f * f
	}
	rms := math.Sqrt(sum / float64(samples))
	// Boost gently for speech dynamics and clamp to [0, 1]
	lvl := rms * 4.2
	if lvl > 1.0 {
		lvl = 1.0
	}
	return lvl
}

func encodePCMToWAV(pcm []byte, sampleRate, channels, bits uint32) []byte {
	var out bytes.Buffer
	dataSize := uint32(len(pcm))
	byteRate := sampleRate * channels * bits / 8
	blockAlign := uint16(channels * bits / 8)

	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(36+dataSize))
	out.WriteString("WAVE")
	out.WriteString("fmt ")
	_ = binary.Write(&out, binary.LittleEndian, uint32(16))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&out, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&out, binary.LittleEndian, sampleRate)
	_ = binary.Write(&out, binary.LittleEndian, byteRate)
	_ = binary.Write(&out, binary.LittleEndian, blockAlign)
	_ = binary.Write(&out, binary.LittleEndian, uint16(bits))
	out.WriteString("data")
	_ = binary.Write(&out, binary.LittleEndian, dataSize)
	out.Write(pcm)
	return out.Bytes()
}
