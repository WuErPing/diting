package paragraph

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"diting/internal/store"
)

func TestClientSummarizeDayReturnsMarkdown(t *testing.T) {
	var raw []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte(chatCompletion("```markdown\n# 2026-11-07 会议纪要\n\n## 决策事项\n\n- 周五发布。\n```", "stop")))
	}))
	defer server.Close()

	client := NewClient(ClientConfig{BaseURL: server.URL, Model: "minutes-model"})
	markdown, err := client.SummarizeDay(context.Background(), "2026-11-07", "[09:00:00] 章总: 周五发布。")
	if err != nil {
		t.Fatal(err)
	}
	want := "# 2026-11-07 会议纪要\n\n## 决策事项\n\n- 周五发布。"
	if markdown != want {
		t.Fatalf("markdown = %q, want %q", markdown, want)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["model"] != "minutes-model" {
		t.Fatalf("model = %v", body["model"])
	}
	messages, _ := body["messages"].([]any)
	system, _ := messages[0].(map[string]any)
	user, _ := messages[1].(map[string]any)
	for _, want := range []string{"Markdown", "详实", "三级标题", "4-10 个要点", "详细程度优先于简短"} {
		if !strings.Contains(system["content"].(string), want) {
			t.Fatalf("system prompt missing %q: %v", want, system["content"])
		}
	}
	if body["max_tokens"] != float64(dayMinutesMaxTokens) {
		t.Fatalf("max_tokens = %v, want %d", body["max_tokens"], dayMinutesMaxTokens)
	}
	if !strings.Contains(user["content"].(string), "2026-11-07") || !strings.Contains(user["content"].(string), "周五发布") {
		t.Fatalf("user prompt = %v", user["content"])
	}
}

type fakeDaySummarizer struct {
	markdown string
	outputs  []string
	date     string
	input    string
	inputs   []string
}

func (f *fakeDaySummarizer) Summarize(context.Context, string) (string, error) {
	return "", nil
}

func (f *fakeDaySummarizer) SummarizeDay(_ context.Context, date, text string) (string, error) {
	f.date, f.input = date, text
	f.inputs = append(f.inputs, text)
	if len(f.outputs) > 0 {
		return f.outputs[len(f.inputs)-1], nil
	}
	return f.markdown, nil
}

func TestWorkerSummarizeDayUsesOnlySelectedDaysText(t *testing.T) {
	start := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	segments := []store.Segment{
		testSegment("previous", "说话人1", "前一天", start.AddDate(0, 0, -1), start.AddDate(0, 0, -1).Add(time.Second)),
		testSegment("a", "说话人1", "确定周五发布。", start, start.Add(time.Second)),
		testSegment("blank", "说话人2", "  ", start.Add(2*time.Second), start.Add(3*time.Second)),
		testSegment("filler", "说话人13", "嗯。嗯。嗯嗯。", start.Add(3*time.Second), start.Add(4*time.Second)),
		testSegment("b", "说话人2", "章总负责验收。", start.Add(4*time.Second), start.Add(5*time.Second)),
	}
	summarizer := &fakeDaySummarizer{markdown: "# 2026-11-07 会议纪要\n"}
	worker := NewWorker(WorkerOptions{Segments: fakeSegments(segments), Summarizer: summarizer, Logf: quietLogf})
	worker.SetSpeakerResolver(func(label string) string {
		if label == "说话人1" {
			return "章总"
		}
		return label
	})

	result, err := worker.SummarizeDay(context.Background(), "2026-11-07")
	if err != nil {
		t.Fatal(err)
	}
	if result.Date != "2026-11-07" || result.Segments != 2 || result.Markdown != summarizer.markdown {
		t.Fatalf("result = %+v", result)
	}
	if summarizer.date != "2026-11-07" {
		t.Fatalf("date = %q", summarizer.date)
	}
	for _, want := range []string{"[09:00:00] 章总: 确定周五发布。", "[09:00:04] 说话人2: 章总负责验收。"} {
		if !strings.Contains(summarizer.input, want) {
			t.Fatalf("input missing %q:\n%s", want, summarizer.input)
		}
	}
	for _, unwanted := range []string{"前一天", "嗯。嗯。嗯嗯。"} {
		if strings.Contains(summarizer.input, unwanted) {
			t.Fatalf("input contains %q:\n%s", unwanted, summarizer.input)
		}
	}
}

func TestWorkerSummarizeDayUsesDedicatedSummarizer(t *testing.T) {
	start := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	paragraphSummarizer := &fakeDaySummarizer{markdown: "# 段落摘要模型"}
	minutesSummarizer := &fakeDaySummarizer{markdown: "# 独立纪要模型"}
	worker := NewWorker(WorkerOptions{
		Segments:   fakeSegments([]store.Segment{testSegment("a", "说话人1", "确定周五发布。", start, start.Add(time.Second))}),
		Summarizer: paragraphSummarizer, DaySummarizer: minutesSummarizer, Logf: quietLogf,
	})
	result, err := worker.SummarizeDay(context.Background(), "2026-11-07")
	if err != nil {
		t.Fatal(err)
	}
	if result.Markdown != minutesSummarizer.markdown || len(minutesSummarizer.inputs) != 1 || len(paragraphSummarizer.inputs) != 0 {
		t.Fatalf("result = %+v, paragraph calls = %d, minutes calls = %d", result, len(paragraphSummarizer.inputs), len(minutesSummarizer.inputs))
	}
}

func TestWorkerSummarizeDaySplitsAtThirtyMinuteGap(t *testing.T) {
	start := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	for _, test := range []struct {
		name string
		gap  time.Duration
		want int
	}{
		{name: "below threshold", gap: 30*time.Minute - time.Second, want: 1},
		{name: "at threshold", gap: 30 * time.Minute, want: 2},
		{name: "above threshold", gap: 45 * time.Minute, want: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			segments := []store.Segment{
				testSegment("a", "说话人1", "上午确定预算。", start, start.Add(time.Second)),
				testSegment("b", "说话人1", "下午确定发布。", start.Add(time.Second+test.gap), start.Add(2*time.Second+test.gap)),
			}
			summarizer := &fakeDaySummarizer{outputs: []string{"# 上午纪要", "# 下午纪要"}}
			worker := NewWorker(WorkerOptions{Segments: fakeSegments(segments), Summarizer: summarizer, Logf: quietLogf})

			result, err := worker.SummarizeDay(context.Background(), "2026-11-07")
			if err != nil {
				t.Fatal(err)
			}
			if len(summarizer.inputs) != test.want {
				t.Fatalf("model calls = %d, want %d", len(summarizer.inputs), test.want)
			}
			if result.Segments != 2 {
				t.Fatalf("segments = %d, want 2", result.Segments)
			}
			if test.want == 2 {
				if strings.Contains(summarizer.inputs[0], "下午确定发布") || strings.Contains(summarizer.inputs[1], "上午确定预算") {
					t.Fatalf("meeting inputs crossed boundary: %#v", summarizer.inputs)
				}
				if !strings.Contains(summarizer.inputs[0], "会议时段：09:00-09:00") {
					t.Fatalf("first input has no time range: %s", summarizer.inputs[0])
				}
				want := "# 上午纪要\n\n---\n\n# 下午纪要"
				if result.Markdown != want {
					t.Fatalf("markdown = %q, want %q", result.Markdown, want)
				}
			}
		})
	}
}

func TestWorkerSummarizeDaySplitsAtClearSpeakerGroupChange(t *testing.T) {
	start := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	segments := []store.Segment{
		testSegment("a", "说话人1", "产品组先讨论预算。", start, start.Add(time.Second)),
		testSegment("b", "说话人2", "产品组同意预算。", start.Add(2*time.Second), start.Add(3*time.Second)),
		testSegment("c", "说话人3", "研发组开始评审。", start.Add(4*time.Second), start.Add(5*time.Second)),
		testSegment("d", "说话人4", "研发组确认方案。", start.Add(6*time.Second), start.Add(7*time.Second)),
		testSegment("e", "说话人3", "研发组分配任务。", start.Add(8*time.Second), start.Add(9*time.Second)),
		testSegment("f", "说话人4", "研发组确认时间。", start.Add(10*time.Second), start.Add(11*time.Second)),
	}
	summarizer := &fakeDaySummarizer{outputs: []string{"# 产品组纪要", "# 研发组纪要"}}
	worker := NewWorker(WorkerOptions{Segments: fakeSegments(segments), Summarizer: summarizer, Logf: quietLogf})

	result, err := worker.SummarizeDay(context.Background(), "2026-11-07")
	if err != nil {
		t.Fatal(err)
	}
	if len(summarizer.inputs) != 2 {
		t.Fatalf("model calls = %d, want 2", len(summarizer.inputs))
	}
	if !strings.Contains(summarizer.inputs[0], "产品组") || strings.Contains(summarizer.inputs[0], "研发组") {
		t.Fatalf("first meeting input = %s", summarizer.inputs[0])
	}
	if !strings.Contains(summarizer.inputs[1], "研发组") || strings.Contains(summarizer.inputs[1], "产品组") {
		t.Fatalf("second meeting input = %s", summarizer.inputs[1])
	}
	if result.Markdown != "# 产品组纪要\n\n---\n\n# 研发组纪要" || result.Segments != 6 {
		t.Fatalf("result = %+v", result)
	}
}

func TestWorkerSummarizeDayKeepsOrdinarySpeakerTurnsTogether(t *testing.T) {
	start := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	segments := []store.Segment{
		testSegment("a", "说话人1", "先讨论预算。", start, start.Add(time.Second)),
		testSegment("b", "说话人2", "同意预算。", start.Add(2*time.Second), start.Add(3*time.Second)),
		testSegment("c", "说话人3", "补充风险。", start.Add(4*time.Second), start.Add(5*time.Second)),
		testSegment("d", "说话人1", "确认风险。", start.Add(6*time.Second), start.Add(7*time.Second)),
	}
	summarizer := &fakeDaySummarizer{markdown: "# 同一场会议纪要"}
	worker := NewWorker(WorkerOptions{Segments: fakeSegments(segments), Summarizer: summarizer, Logf: quietLogf})

	result, err := worker.SummarizeDay(context.Background(), "2026-11-07")
	if err != nil {
		t.Fatal(err)
	}
	if len(summarizer.inputs) != 1 || result.Markdown != summarizer.markdown {
		t.Fatalf("model calls = %d, result = %+v", len(summarizer.inputs), result)
	}
}

func TestWorkerSummarizeDayRejectsFillerOnlyTranscripts(t *testing.T) {
	start := time.Date(2026, 11, 7, 9, 0, 0, 0, time.Local)
	segments := []store.Segment{
		testSegment("a", "说话人13", "嗯。", start, start.Add(time.Second)),
		testSegment("b", "说话人13", "嗯。嗯嗯。", start.Add(2*time.Second), start.Add(3*time.Second)),
	}
	worker := NewWorker(WorkerOptions{
		Segments: fakeSegments(segments), Summarizer: &fakeDaySummarizer{}, Logf: quietLogf,
	})
	if _, err := worker.SummarizeDay(context.Background(), "2026-11-07"); !errors.Is(err, ErrDayNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func TestWorkerSummarizeDayRequiresTranscripts(t *testing.T) {
	worker := NewWorker(WorkerOptions{
		Segments:   fakeSegments{},
		Summarizer: &fakeDaySummarizer{},
		Logf:       quietLogf,
	})
	if _, err := worker.SummarizeDay(context.Background(), "2026-11-07"); !errors.Is(err, ErrDayNotFound) {
		t.Fatalf("error = %v", err)
	}

	worker = NewWorker(WorkerOptions{Segments: fakeSegments{}, Logf: quietLogf})
	if _, err := worker.SummarizeDay(context.Background(), "2026-11-07"); !errors.Is(err, ErrDaySummaryUnavailable) {
		t.Fatalf("unavailable error = %v", err)
	}
}
