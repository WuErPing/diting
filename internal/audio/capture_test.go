package audio

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestCaptureRecoversAfterInputStalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pcm := make(chan []float32, 8)
		inputs := make(chan func([]byte), 2)
		var opens, active atomic.Int32
		var states []bool
		capture, err := startCapture(pcm, new(atomic.Uint64), func(b bool) {
			states = append(states, b)
		}, func(input func([]byte)) (func(), error) {
			if active.Load() != 0 {
				t.Error("opened a second microphone before closing the first")
			}
			if opens.Add(1) == 2 {
				return nil, errors.New("no default input yet")
			}
			active.Add(1)
			inputs <- input
			return func() { active.Add(-1) }, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		send := <-inputs
		send([]byte{1, 0})
		before := capture.LastInputAt()
		if before.IsZero() {
			t.Fatal("missing audio heartbeat")
		}
		time.Sleep(2 * time.Second)
		send(nil)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !slices.Equal(states, []bool{true}) || opens.Load() != 2 || active.Load() != 0 {
			t.Fatalf("expected interruption and failed reopen, states=%v opens=%d active=%d", states, opens.Load(), active.Load())
		}
		if len(pcm) != 2 || len(<-pcm) != 1 || <-pcm != nil {
			t.Fatal("missing ordered boundary after the last audio chunk")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if active.Load() != 1 || !slices.Equal(states, []bool{true}) || !capture.LastInputAt().Equal(before) {
			t.Fatal("opening a device alone must not signal recovery")
		}
		send = <-inputs
		send([]byte{2, 0})
		time.Sleep(time.Second)
		synctest.Wait()
		if !slices.Equal(states, []bool{true, false}) || !capture.LastInputAt().After(before) || len(pcm) != 1 {
			t.Fatalf("audio did not resume, states=%v", states)
		}
		capture.Close()
		if active.Load() != 0 {
			t.Fatal("device still open after stop")
		}
	})
}

func TestCaptureSilenceAndQueuePressureAreNotOutages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var send func([]byte)
		var dropped atomic.Uint64
		capture, err := startCapture(make(chan []float32, 1), &dropped, func(bool) {
			t.Error("unexpected reconnect")
		}, func(input func([]byte)) (func(), error) {
			send = input
			return func() {}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer capture.Close()
		for range 20 {
			send(make([]byte, 640))
			time.Sleep(time.Second)
		}
		if dropped.Load() != 19 {
			t.Fatalf("dropped %d chunks", dropped.Load())
		}
	})
}

func TestCaptureStopCancelsRetryWithoutFirstFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts int
		capture, err := startCapture(make(chan []float32, 1), new(atomic.Uint64), func(bool) {}, func(func([]byte)) (func(), error) {
			attempts++
			if attempts == 1 {
				return func() {}, nil
			}
			return nil, errors.New("unplugged")
		})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(4 * time.Second)
		capture.Close()
		time.Sleep(time.Minute)
		if attempts != 2 {
			t.Fatalf("got %d opens, want initial open and one retry", attempts)
		}
	})
}

func TestCaptureKeepsRetryingSilentDevicesWithoutRepeatingGap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pcm := make(chan []float32, 8)
		var attempts int
		var states []bool
		capture, err := startCapture(pcm, new(atomic.Uint64), func(b bool) {
			states = append(states, b)
		}, func(input func([]byte)) (func(), error) {
			attempts++
			if attempts == 1 || attempts == 4 {
				input([]byte{1, 0})
			}
			return func() {}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(11 * time.Second)
		capture.Close()
		if attempts != 4 || !slices.Equal(states, []bool{true, false}) {
			t.Fatalf("opens=%d transitions=%v", attempts, states)
		}
		if len(pcm) != 3 || len(<-pcm) != 1 || <-pcm != nil || len(<-pcm) != 1 {
			t.Fatal("expected exactly one boundary between the old and new audio")
		}
	})
}
