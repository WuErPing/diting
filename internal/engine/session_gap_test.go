package engine

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/v2/sherpa_onnx"

	"diting/internal/store"
)

func TestCaptureGapFlushesSpeechAndResetsPreroll(t *testing.T) {
	paths := DefaultModelPaths("../../models")
	paths.SecondaryASRDir = ""
	fixture := filepath.Join(paths.ASRDir, "test_wavs", "0.wav")
	for _, path := range []string{paths.VAD, fixture, filepath.Join(paths.OfflineDir, "model.int8.onnx")} {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skipf("local speech models not installed: %s", path)
		}
	}
	wave := sherpa.ReadWave(fixture)
	if wave == nil || wave.SampleRate != SampleRate || len(wave.Samples) < 2*SampleRate {
		t.Fatal("invalid speech fixture")
	}
	t.Setenv("DITING_AUDIO_FORMAT", "wav")
	archive, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	saved := make(chan store.Segment, 4)
	e, err := New(paths, archive, Options{OnSegment: func(s store.Segment) { saved <- s }})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	vad, err := NewVAD(paths)
	if err != nil {
		t.Fatal(err)
	}
	s := &captureSession{
		pcm: make(chan []float32), done: make(chan struct{}), vad: vad,
		stream: sherpa.NewOnlineStream(e.recognizer), recognizer: e.recognizer, store: archive, engine: e,
	}
	go s.run()
	defer func() { close(s.pcm); <-s.done }()

	// Start and cut off mid-speech. No trailing silence or Stop can finish it.
	var first []byte
	for i := range 2 {
		for start := SampleRate / 2; start < 2*SampleRate; start += 320 {
			s.pcm <- wave.Samples[start : start+320]
		}
		s.pcm <- nil
		select {
		case segment := <-saved:
			audio, err := os.ReadFile(filepath.Join(archive.Root(), segment.AudioPath))
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				first = audio
			} else if !bytes.Equal(first, audio) {
				t.Fatal("identical speech after reconnect contains audio from before the gap")
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("speech was not saved at gap %d while listening remained active", i+1)
		}
	}
}
