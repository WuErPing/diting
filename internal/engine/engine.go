package engine

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/v2/sherpa_onnx"

	"diting/internal/audio"
	"diting/internal/lexicon"
	"diting/internal/observability"
	"diting/internal/speaker"
	"diting/internal/store"
)

type CaptureState string

const (
	StateStopped  CaptureState = "STOPPED"
	StateRunning  CaptureState = "RUNNING"
	StateStopping CaptureState = "STOPPING"
)

const (
	ASRProviderLocal = "local"
	ASRProviderMiMo  = "mimo"
)

type Status struct {
	State         CaptureState `json:"state"`
	StartedAt     *time.Time   `json:"startedAt,omitempty"`
	LastInputAt   *time.Time   `json:"lastInputAt,omitempty"`
	Reconnecting  bool         `json:"reconnecting"`
	SegmentCount  uint64       `json:"segmentCount"`
	DroppedChunks uint64       `json:"droppedChunks"`
	LastError     string       `json:"lastError,omitempty"`
}

type Interim struct {
	SegmentID string    `json:"segmentId"`
	StartedAt time.Time `json:"startedAt"`
	Text      string    `json:"text"`
}

type Event struct {
	Type    string
	Status  Status
	Interim Interim
	Segment store.Segment
}

type Options struct {
	SpeakerRegistry  string
	SpeakerThreshold float32
	Lexicon          *lexicon.Lexicon
	OnSegment        func(store.Segment) // must not block
	ASRProvider      string
	CloudASR         AudioTranscriber
}

type Engine struct {
	paths       ModelPaths
	store       *store.Store
	recognizer  *sherpa.OnlineRecognizer
	secondary   *sherpa.OnlineRecognizer
	refiner     *sherpa.OfflineRecognizer
	speakerEx   *sherpa.SpeakerEmbeddingExtractor
	speakers    *speaker.Registry
	lexicon     *lexicon.Lexicon
	cloudASR    AudioTranscriber
	asrProvider string

	opMu            sync.Mutex
	mu              sync.RWMutex
	status          Status
	capture         *audio.Capture
	session         *captureSession
	events          chan Event
	dropped         atomic.Uint64
	speakerErrorOne sync.Once
	onSegment       func(store.Segment)
}

func New(paths ModelPaths, segmentStore *store.Store, opts Options) (*Engine, error) {
	if opts.ASRProvider == "" {
		opts.ASRProvider = ASRProviderLocal
	}
	if opts.ASRProvider != ASRProviderLocal && opts.ASRProvider != ASRProviderMiMo {
		return nil, fmt.Errorf("unknown ASR provider %q", opts.ASRProvider)
	}
	if opts.ASRProvider == ASRProviderMiMo && opts.CloudASR == nil {
		return nil, fmt.Errorf("MiMo ASR is not configured")
	}
	recognizer, err := NewOnlineRecognizer(paths)
	if err != nil {
		return nil, err
	}
	refiner, err := NewOfflineRecognizer(paths)
	if err != nil {
		sherpa.DeleteOnlineRecognizer(recognizer)
		return nil, err
	}
	engine := &Engine{
		paths:       paths,
		store:       segmentStore,
		recognizer:  recognizer,
		refiner:     refiner,
		status:      Status{State: StateStopped},
		events:      make(chan Event, 256),
		onSegment:   opts.OnSegment,
		lexicon:     opts.Lexicon,
		cloudASR:    opts.CloudASR,
		asrProvider: opts.ASRProvider,
	}
	if paths.SecondaryASRDir != "" {
		secondaryPaths := paths
		secondaryPaths.ASRDir = paths.SecondaryASRDir
		secondary, err := NewOnlineRecognizer(secondaryPaths)
		if err != nil {
			log.Printf("Auxiliary streaming model unavailable; using single-model correction: %v", err)
		} else {
			engine.secondary = secondary
		}
	}
	if opts.SpeakerRegistry != "" {
		extractor, err := NewSpeakerExtractor(paths)
		if err != nil {
			log.Printf("Speaker recognition unavailable; continuing without labels: %v", err)
		} else {
			registry, err := speaker.Open(opts.SpeakerRegistry, extractor.Dim(), opts.SpeakerThreshold)
			if err != nil {
				log.Printf("Speaker recognition unavailable; continuing without labels: %v", err)
				sherpa.DeleteSpeakerEmbeddingExtractor(extractor)
			} else {
				engine.speakerEx = extractor
				engine.speakers = registry
			}
		}
	}
	return engine, nil
}

func (e *Engine) Events() <-chan Event {
	return e.events
}

func (e *Engine) Status() Status {
	e.mu.RLock()
	defer e.mu.RUnlock()
	status := e.status
	status.DroppedChunks = e.dropped.Load()
	if e.capture != nil {
		if last := e.capture.LastInputAt(); !last.IsZero() {
			status.LastInputAt = &last
		}
	}
	return status
}

func (e *Engine) Start() error {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	if e.status.State == StateRunning {
		return nil
	}
	if e.status.State == StateStopping {
		return fmt.Errorf("capture is stopping")
	}

	vad, err := NewVAD(e.paths)
	if err != nil {
		e.setError(err)
		return err
	}
	stream := sherpa.NewOnlineStream(e.recognizer)
	pcm := make(chan []float32, 256)
	done := make(chan struct{})
	session := &captureSession{
		pcm:        pcm,
		done:       done,
		vad:        vad,
		stream:     stream,
		recognizer: e.recognizer,
		store:      e.store,
		engine:     e,
	}
	capture, err := audio.StartCapture(pcm, &e.dropped, e.setReconnecting)
	if err != nil {
		sherpa.DeleteOnlineStream(stream)
		sherpa.DeleteVoiceActivityDetector(vad)
		e.setError(err)
		return err
	}

	e.session = session
	e.setCaptureState(StateRunning, capture)
	observability.CaptureState.Set(1)
	go session.run()
	return nil
}

func (e *Engine) Stop() {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	if e.session == nil {
		return
	}

	capture := e.capture
	e.setCaptureState(StateStopping, nil)
	observability.CaptureState.Set(2)
	session := e.session
	capture.Close()
	close(session.pcm)
	<-session.done
	e.session = nil
	e.setCaptureState(StateStopped, nil)
	observability.CaptureState.Set(0)
}

func (e *Engine) Close() {
	e.Stop()
	if e.speakers != nil {
		if err := e.speakers.Save(); err != nil {
			log.Printf("Failed to save voiceprint registry: %v", err)
		}
	}
	if e.speakerEx != nil {
		sherpa.DeleteSpeakerEmbeddingExtractor(e.speakerEx)
	}
	sherpa.DeleteOnlineRecognizer(e.recognizer)
	if e.secondary != nil {
		sherpa.DeleteOnlineRecognizer(e.secondary)
	}
	sherpa.DeleteOfflineRecognizer(e.refiner)
}

func (e *Engine) RefineWAV(samples []float32) string {
	return e.refine(samples)
}

func (e *Engine) IdentifySamples(samples []float32, duration time.Duration) string {
	if e.speakerEx == nil || e.speakers == nil || len(samples) < SampleRate/2 {
		return ""
	}
	embedding, quality := ExtractSpeakerEmbedding(e.speakerEx, samples)
	if len(embedding) == 0 {
		e.speakerErrorOne.Do(func() {
			log.Printf("Voiceprint extraction failed; subsequent segments will not have speaker labels")
		})
		return ""
	}
	return e.speakers.IdentifyWithQuality(embedding, duration, quality)
}

func (e *Engine) SetASRProvider(provider string) error {
	if provider != ASRProviderLocal && provider != ASRProviderMiMo {
		return fmt.Errorf("ASR provider must be %q or %q", ASRProviderLocal, ASRProviderMiMo)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if provider == ASRProviderMiMo && e.cloudASR == nil {
		return fmt.Errorf("MiMo ASR is not configured")
	}
	e.asrProvider = provider
	return nil
}

func (e *Engine) refine(samples []float32) string {
	return e.refineWithAlternatives(samples, e.onlineTranscript(samples), e.secondaryTranscript(samples))
}

func (e *Engine) cloudTranscript(samples []float32) (string, error) {
	e.mu.RLock()
	provider := e.asrProvider
	cloud := e.cloudASR
	e.mu.RUnlock()
	if provider != ASRProviderMiMo {
		return "", nil
	}
	text, err := cloud.Transcribe(samples)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

func (e *Engine) refineWithAlternatives(samples []float32, online, secondary string) string {
	e.mu.RLock()
	provider := e.asrProvider
	e.mu.RUnlock()
	if provider == ASRProviderMiMo {
		if text, err := e.cloudTranscript(samples); err == nil {
			return e.lexicon.Apply(text)
		} else {
			log.Printf("MiMo ASR temporarily unavailable; using local recognition for this segment: %v", err)
		}
	}
	stream := sherpa.NewOfflineStream(e.refiner)
	defer sherpa.DeleteOfflineStream(stream)
	stream.AcceptWaveform(SampleRate, samples)
	e.refiner.Decode(stream)
	offline := strings.TrimSpace(stream.GetResult().Text)
	return e.lexicon.Apply(reconcileTranscript(offline, strings.TrimSpace(online), strings.TrimSpace(secondary)))
}

func (e *Engine) onlineTranscript(samples []float32) string {
	return decodeOnlineTranscript(e.recognizer, samples)
}

func (e *Engine) secondaryTranscript(samples []float32) string {
	if e.secondary == nil {
		return ""
	}
	return decodeOnlineTranscript(e.secondary, samples)
}

func decodeOnlineTranscript(recognizer *sherpa.OnlineRecognizer, samples []float32) string {
	stream := sherpa.NewOnlineStream(recognizer)
	defer sherpa.DeleteOnlineStream(stream)
	stream.AcceptWaveform(SampleRate, samples)
	stream.InputFinished()
	for recognizer.IsReady(stream) {
		recognizer.Decode(stream)
	}
	return strings.TrimSpace(recognizer.GetResult(stream).Text)
}

func (e *Engine) Speakers() []speaker.View {
	if e.speakers == nil {
		return nil
	}
	return e.speakers.Views()
}

func (e *Engine) SpeakerName(label string) string {
	if e.speakers == nil {
		return label
	}
	return e.speakers.DisplayName(label)
}

func (e *Engine) SetSpeakerAlias(label, alias string) error {
	if e.speakers == nil {
		return speaker.ErrUnknownSpeaker
	}
	return e.speakers.SetAlias(label, alias)
}

func (e *Engine) CanonicalSpeaker(label string) string {
	if e.speakers == nil {
		return label
	}
	return e.speakers.CanonicalLabel(label)
}

func (e *Engine) SetSpeakerMerge(label, target string) error {
	if e.speakers == nil {
		return speaker.ErrUnknownSpeaker
	}
	return e.speakers.SetMerge(label, target)
}

func (e *Engine) setCaptureState(state CaptureState, capture *audio.Capture) {
	e.mu.Lock()
	e.capture = capture
	e.status = Status{State: state, SegmentCount: e.status.SegmentCount}
	if state == StateRunning {
		now := time.Now()
		e.status.StartedAt = &now
	}
	e.mu.Unlock()
	e.publish(Event{Type: "status", Status: e.Status()})
}

func (e *Engine) setReconnecting(reconnecting bool) {
	e.mu.Lock()
	if e.status.State != StateRunning {
		e.mu.Unlock()
		return
	}
	e.status.Reconnecting = reconnecting
	e.mu.Unlock()
	e.publish(Event{Type: "status", Status: e.Status()})
}

func (e *Engine) setError(err error) {
	e.mu.Lock()
	e.status.LastError = err.Error()
	e.mu.Unlock()
	e.publish(Event{Type: "error", Status: e.Status()})
}

func (e *Engine) segmentSaved() {
	e.mu.Lock()
	e.status.SegmentCount++
	e.status.LastError = ""
	e.mu.Unlock()
	observability.SegmentsSaved.Inc()
}

func (e *Engine) publish(event Event) {
	select {
	case e.events <- event:
	default:
	}
}

func (e *Engine) notifySegment(segment store.Segment) {
	if e.onSegment == nil {
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("Paragraph merge notification failed: %v", recovered)
		}
	}()
	e.onSegment(segment)
}

func (e *Engine) ProcessWAV(samples []float32) error {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	if e.session != nil {
		return fmt.Errorf("capture is running")
	}

	vad, err := NewVAD(e.paths)
	if err != nil {
		return err
	}
	stream := sherpa.NewOnlineStream(e.recognizer)
	session := &captureSession{
		pcm:        make(chan []float32, 256),
		done:       make(chan struct{}),
		vad:        vad,
		stream:     stream,
		recognizer: e.recognizer,
		store:      e.store,
		engine:     e,
	}
	e.session = session
	defer func() { e.session = nil }()
	go session.run()
	for start := 0; start < len(samples); start += 320 {
		end := min(start+320, len(samples))
		session.pcm <- samples[start:end]
	}
	close(session.pcm)
	<-session.done
	return nil
}
