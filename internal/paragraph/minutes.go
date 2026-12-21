package paragraph

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"diting/internal/store"
)

var (
	ErrDaySummaryUnavailable = errors.New("按天会议纪要不可用")
	ErrDayNotFound           = errors.New("当天没有可总结的转写")
)

type DayMinutesResult struct {
	Date     string `json:"date"`
	Segments int    `json:"segments"`
	Markdown string `json:"markdown"`
}

type daySummarizer interface {
	SummarizeDay(ctx context.Context, date, text string) (string, error)
}

const (
	minutesMeetingGap            = 30 * time.Minute
	minutesVoiceprintChangeTurns = 4
)

func (w *Worker) SummarizeDay(ctx context.Context, date string) (DayMinutesResult, error) {
	result := DayMinutesResult{Date: date}
	summarizer, ok := w.opts.Summarizer.(daySummarizer)
	if w.opts.DaySummarizer != nil {
		summarizer, ok = w.opts.DaySummarizer.(daySummarizer)
	}
	if !ok || w.opts.Segments == nil {
		return result, ErrDaySummaryUnavailable
	}
	w.processMu.Lock()
	defer w.processMu.Unlock()

	segments, err := w.opts.Segments.All()
	if err != nil {
		return result, err
	}
	selected := make([]store.Segment, 0, len(segments))
	for _, segment := range segments {
		text := strings.TrimSpace(segment.Text)
		if segment.StartedAt.Local().Format("2006-01-02") != date || text == "" || IsFillerOnly(text) {
			continue
		}
		segment.Text = text
		selected = append(selected, segment)
	}
	if len(selected) == 0 {
		return result, ErrDayNotFound
	}
	sort.SliceStable(selected, func(i, j int) bool {
		return selected[i].StartedAt.Before(selected[j].StartedAt)
	})
	result.Segments = len(selected)
	meetings := splitDayMeetings(selected, w.speakerResolve)
	markdown := make([]string, 0, len(meetings))
	for _, meeting := range meetings {
		var transcript strings.Builder
		if len(meetings) > 1 {
			endedAt := meeting[len(meeting)-1].EndedAt
			if endedAt.Before(meeting[0].StartedAt) {
				endedAt = meeting[0].StartedAt
			}
			fmt.Fprintf(&transcript, "会议时段：%s-%s\n\n",
				meeting[0].StartedAt.Local().Format("15:04"), endedAt.Local().Format("15:04"))
		}
		for _, segment := range meeting {
			fmt.Fprintf(&transcript, "[%s] ", segment.StartedAt.Local().Format("15:04:05"))
			if segment.Speaker != "" {
				fmt.Fprintf(&transcript, "%s: ", w.speakerResolve(segment.Speaker))
			}
			transcript.WriteString(segment.Text)
			transcript.WriteByte('\n')
		}
		summary, err := summarizer.SummarizeDay(ctx, date, transcript.String())
		if err != nil {
			return DayMinutesResult{Date: date}, err
		}
		markdown = append(markdown, summary)
	}
	result.Markdown = strings.Join(markdown, "\n\n---\n\n")
	return result, nil
}

func splitDayMeetings(segments []store.Segment, resolve func(string) string) [][]store.Segment {
	var meetings [][]store.Segment
	start := 0
	for i := 1; i <= len(segments); i++ {
		if i < len(segments) {
			endedAt := segments[i-1].EndedAt
			if endedAt.IsZero() {
				endedAt = segments[i-1].StartedAt
			}
			if segments[i].StartedAt.Sub(endedAt) < minutesMeetingGap {
				continue
			}
		}
		meetings = append(meetings, splitMeetingAtSpeakerGroupChange(segments[start:i], resolve)...)
		start = i
	}
	return meetings
}

func splitMeetingAtSpeakerGroupChange(segments []store.Segment, resolve func(string) string) [][]store.Segment {
	var meetings [][]store.Segment
	current := make([]store.Segment, 0, len(segments))
	currentSpeakers := make(map[string]struct{})
	var candidate []store.Segment
	candidateSpeakers := make(map[string]struct{})
	candidateTurns := 0

	mergeCandidate := func() {
		current = append(current, candidate...)
		for speaker := range candidateSpeakers {
			currentSpeakers[speaker] = struct{}{}
		}
		candidate = nil
		candidateSpeakers = make(map[string]struct{})
		candidateTurns = 0
	}

	for _, segment := range segments {
		speaker := segment.Speaker
		if speaker != "" && resolve != nil {
			speaker = resolve(speaker)
		}
		if speaker == "" {
			if len(candidate) > 0 {
				candidate = append(candidate, segment)
			} else {
				current = append(current, segment)
			}
			continue
		}
		_, knownSpeaker := currentSpeakers[speaker]
		if len(currentSpeakers) < 2 || knownSpeaker {
			mergeCandidate()
			current = append(current, segment)
			currentSpeakers[speaker] = struct{}{}
			continue
		}

		candidate = append(candidate, segment)
		candidateSpeakers[speaker] = struct{}{}
		candidateTurns++
		if candidateTurns >= minutesVoiceprintChangeTurns && len(candidateSpeakers) >= 2 {
			meetings = append(meetings, current)
			current = candidate
			currentSpeakers = candidateSpeakers
			candidate = nil
			candidateSpeakers = make(map[string]struct{})
			candidateTurns = 0
		}
	}
	mergeCandidate()
	if len(current) > 0 {
		meetings = append(meetings, current)
	}
	return meetings
}

const dayMinutesSystemPrompt = "你是专业会议纪要助手。根据输入的某一天完整会议转写，整理为简洁、具体的中文 Markdown 会议纪要。" +
	"只输出 Markdown 正文，不要代码围栏。一级标题使用“# YYYY-MM-DD 会议纪要”并替换为输入日期；" +
	"输入包含会议时段时，一级标题使用“# YYYY-MM-DD HH:mm-HH:mm 会议纪要”并替换为输入日期和时段；" +
	"二级标题固定为“会议概览”“关键讨论”“决策事项”“行动项”。行动项使用 `- [ ]` 任务列表，" +
	"已知时注明负责人和截止时间，未知时省略，不得编造。没有内容的章节写“无”。" +
	"保留关键结论、决定、待办、负责人和时间，不补充原文没有的信息，不评价。"

func (c *Client) SummarizeDay(ctx context.Context, date, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", ErrDayNotFound
	}
	request := chatRequest{
		Model: c.currentModel(),
		Messages: []chatMessage{
			{Role: "system", Content: dayMinutesSystemPrompt},
			{Role: "user", Content: fmt.Sprintf("日期：%s\n\n%s", date, text)},
		},
		Temperature: 0,
		MaxTokens:   4096,
		Stream:      false,
	}
	c.applyMiMoParams(&request, "enabled")
	content, err := c.complete(ctx, request)
	if err != nil {
		return "", err
	}
	markdown := trimMarkdownFence(content)
	if markdown == "" {
		return "", fmt.Errorf("模型服务 返回空会议纪要")
	}
	return markdown, nil
}

var markdownFencePattern = regexp.MustCompile("(?s)^\\s*```(?:markdown|md)?\\s*(.*?)\\s*```\\s*$")

func trimMarkdownFence(content string) string {
	content = strings.TrimSpace(content)
	if match := markdownFencePattern.FindStringSubmatch(content); match != nil {
		return strings.TrimSpace(match[1])
	}
	return content
}
