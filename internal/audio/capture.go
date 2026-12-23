package audio

import (
	"fmt"
	"log"
	"sync/atomic"
	"time"

	"github.com/gen2brain/malgo"
)

const (
	inputTimeout = 3 * time.Second
	retryDelay   = 2 * time.Second
)

type Capture struct {
	lastInput atomic.Int64
	stop      chan struct{}
	done      chan struct{}
}

// An opener starts the default input and returns a function that stops all
// callbacks before releasing the device.
type deviceOpener func(input func([]byte)) (closeDevice func(), err error)

// StartCapture sends a nil chunk between inputs so the consumer can finish
// any pending speech before it processes samples from the new device.
func StartCapture(output chan<- []float32, dropped *atomic.Uint64, onReconnect func(bool)) (*Capture, error) {
	return startCapture(output, dropped, onReconnect, openMicrophone)
}

func startCapture(output chan<- []float32, dropped *atomic.Uint64, onReconnect func(bool), open deviceOpener) (*Capture, error) {
	c := &Capture{stop: make(chan struct{}), done: make(chan struct{})}
	input := func(data []byte) {
		if len(data) < 2 {
			return
		}
		// Silence and queue pressure both mean the device is still delivering PCM.
		c.lastInput.Store(time.Now().UnixNano())
		select {
		case output <- S16ToFloat32(data):
		default:
			dropped.Add(1)
		}
	}
	startDevice := func() (func(), error) { return open(input) }
	closeDevice, err := startDevice()
	if err != nil {
		return nil, err
	}
	go c.watch(closeDevice, startDevice, output, onReconnect)
	return c, nil
}

func (c *Capture) LastInputAt() time.Time {
	if ns := c.lastInput.Load(); ns != 0 {
		return time.Unix(0, ns)
	}
	return time.Time{}
}

func (c *Capture) Close() {
	close(c.stop)
	<-c.done
}

// Only this goroutine closes or reopens the device. Never call CoreAudio
// lifecycle functions from a device callback.
func (c *Capture) watch(closeDevice func(), startDevice func() (func(), error), output chan<- []float32, onReconnect func(bool)) {
	defer close(c.done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	// Use a monotonic deadline. The wall clock timestamp is only a progress
	// marker, so clock adjustments cannot simulate an outage or recovery.
	lastChange := time.Now()
	seen := c.lastInput.Load()
	reconnecting := false
	for {
		select {
		case <-c.stop:
			closeDevice()
			return
		case <-ticker.C:
		}
		if stamp := c.lastInput.Load(); stamp != seen {
			seen = stamp
			lastChange = time.Now()
			if reconnecting {
				reconnecting = false
				onReconnect(false)
				log.Print("Microphone input resumed")
			}
			continue
		}
		if time.Since(lastChange) < inputTimeout {
			continue
		}

		if !reconnecting {
			onReconnect(true)
			log.Printf("No microphone input for %s, reopening default device", inputTimeout)
		}
		closeDevice()
		seen = c.lastInput.Load()
		if !reconnecting && seen != 0 {
			select {
			case <-c.stop:
				return
			case output <- nil:
			}
		}
		reconnecting = true
		closeDevice = c.reopen(startDevice)
		if closeDevice == nil {
			return
		}
		lastChange = time.Now()
	}
}

func (c *Capture) reopen(startDevice func() (func(), error)) func() {
	for {
		select {
		case <-c.stop:
			return nil
		default:
		}
		closeDevice, err := startDevice()
		if err == nil {
			return closeDevice
		}
		log.Printf("Microphone reconnect failed: %v", err)
		select {
		case <-c.stop:
			return nil
		case <-time.After(retryDelay):
		}
	}
}

func openMicrophone(input func([]byte)) (func(), error) {
	context, err := malgo.InitContext(nil, malgo.ContextConfig{}, func(message string) {
		log.Printf("Audio device: %s", message)
	})
	if err != nil {
		return nil, fmt.Errorf("initialize audio context: %w", err)
	}

	config := malgo.DefaultDeviceConfig(malgo.Capture)
	config.Capture.Format = malgo.FormatS16
	config.Capture.Channels = 1
	config.SampleRate = 16000
	config.PeriodSizeInMilliseconds = 20

	callbacks := malgo.DeviceCallbacks{
		Data: func(_, data []byte, _ uint32) { input(data) },
	}
	device, err := malgo.InitDevice(context.Context, config, callbacks)
	if err != nil {
		_ = context.Uninit()
		context.Free()
		return nil, fmt.Errorf("open microphone: %w", err)
	}
	if err := device.Start(); err != nil {
		device.Uninit()
		_ = context.Uninit()
		context.Free()
		return nil, fmt.Errorf("start microphone: %w", err)
	}
	return func() {
		device.Uninit()
		_ = context.Uninit()
		context.Free()
	}, nil
}
