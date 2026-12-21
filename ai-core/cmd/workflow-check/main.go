package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/telmengedar/gangolf/ai-core/internal/core"
	"github.com/telmengedar/gangolf/ai-core/internal/messages"
	"github.com/telmengedar/gangolf/ai-core/internal/processor"
	"github.com/telmengedar/gangolf/ai-core/internal/window"
)

const maxTurns = 40

var liveLineage = []int64{148926, 150080, 150353, 150584, 151111, 152812, 153064, 153229, 153587, 149466, 152800, 153055, 157873}

var scriptStart = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

type line struct {
	Speaker string `json:"speaker"`
	Text    string `json:"text"`
	Own     bool   `json:"own"`
	AtMs    int64  `json:"atMs"`
	InRun   bool   `json:"inRun,omitempty"`
}
type request struct {
	BaseURL        string   `json:"baseURL"`
	ProcessID      int64    `json:"processId"`
	LiveProcessIDs []int64  `json:"liveProcessIds"`
	PersonaID      int64    `json:"personaId"`
	History        []line   `json:"history"`
	Messages       []line   `json:"messages"`
	Turns          [][]line `json:"turns"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
}
type call struct {
	Turn        int               `json:"turn"`
	Input       string            `json:"input"`
	History     []window.Exchange `json:"history"`
	Chat        processor.Chat    `json:"chat"`
	Result      map[string]any    `json:"result"`
	ElapsedMs   int64             `json:"elapsedMs"`
	ErrorCode   string            `json:"errorCode,omitempty"`
	ErrorStatus int               `json:"errorStatus,omitempty"`
	Delivered   string            `json:"delivered"`
	Outcome     string            `json:"outcome"`
	Gate        string            `json:"gate,omitempty"`
	Repeat      bool              `json:"repeat,omitempty"`
	Reason      string            `json:"reason,omitempty"`
}
type post struct {
	Turn    int    `json:"turn"`
	Service string `json:"service"`
	Channel string `json:"channel"`
	Text    string `json:"text"`
}
type recordingRunner struct {
	client *processor.ProcessClient
	sink   *sink
	calls  []call
}

func (r *recordingRunner) Run(ctx context.Context, input string, history []window.Exchange, chat processor.Chat) (processor.Result, error) {
	started := time.Now()
	result, err := r.client.Run(ctx, input, history, chat)
	record := call{Turn: int(r.sink.delivered.Load()), Input: input, History: append([]window.Exchange{}, history...), Chat: chat, ElapsedMs: time.Since(started).Milliseconds(), Result: map[string]any{"reply": result.Reply, "silent": result.Silent, "chosen": result.Chosen, "failed": result.Failed}}
	var failure *processor.ProcessError
	if errors.As(err, &failure) {
		record.ErrorCode = failure.Code
		record.ErrorStatus = failure.Status
	}
	r.calls = append(r.calls, record)
	return result, err
}

type scriptedTurn struct {
	during []messages.Frame
	after  []messages.Frame
	last   time.Time
}

func (r *recordingRunner) settle(posts []post, gates *gateRecorder) {
	delivered := map[int]string{}
	for _, p := range posts {
		delivered[p.Turn] = p.Text
	}
	first, last := map[int]int{}, map[int]int{}
	for i, record := range r.calls {
		if _, seen := first[record.Turn]; !seen {
			first[record.Turn] = i
		}
		last[record.Turn] = i
	}
	for turn, i := range last {
		var final *gateEntry
		for _, entry := range gates.gates[turn] {
			if index := first[turn] + entry.call - 1; index >= first[turn] && index <= i {
				r.calls[index].Gate, r.calls[index].Repeat = entry.outcome, entry.repeat
			}
			if entry.call == i-first[turn]+1 {
				final = &entry
			}
		}
		if i > first[turn] {
			r.calls[i].Reason = gates.reasons[turn]
		}
		text, posted := delivered[turn]
		r.calls[i].Delivered, r.calls[i].Outcome = text, finalOutcome(posted, text, final)
	}
}

func finalOutcome(posted bool, text string, final *gateEntry) string {
	switch {
	case posted && text == core.SafeFallback:
		return "fallback"
	case posted && final != nil && final.outcome == "trimmed":
		return "trimmed"
	case posted:
		return "delivered"
	case final != nil && final.outcome == "withheld":
		return "withheld"
	}
	return "silent"
}

type sink struct {
	ctx       context.Context
	cancel    context.CancelFunc
	clock     *virtualClock
	watchdog  *time.Timer
	timeout   time.Duration
	history   []messages.Frame
	turns     []scriptedTurn
	frames    chan messages.Frame
	fences    int
	delivered atomic.Int64
	settling  atomic.Bool
	completed bool
	posts     []post
}

func (s *sink) Post(_ context.Context, key window.Key, text string) (messages.Receipt, error) {
	s.posts = append(s.posts, post{int(s.delivered.Load()), key.Service, key.Channel, text})
	return messages.Receipt{}, nil
}
func (s *sink) Open(context.Context) (messages.Feed, error) { return s, nil }
func (s *sink) Sync(_ context.Context, _ time.Time, consume func(messages.Frame) error) error {
	for _, frame := range s.history {
		if err := consume(frame); err != nil {
			return err
		}
	}
	return nil
}
func (s *sink) Context() context.Context { return s.ctx }
func (s *sink) Close()                   {}
func (s *sink) Next(ctx context.Context) (messages.Frame, error) {
	select {
	case frame := <-s.frames:
		return frame, nil
	default:
	}
	if s.settling.CompareAndSwap(true, false) {
		s.clock.Add(core.Settle)
		return messages.Frame{}, nil
	}
	select {
	case frame := <-s.frames:
		return frame, nil
	case <-ctx.Done():
		return messages.Frame{}, ctx.Err()
	}
}
func (s *sink) TakeAvailable() (messages.Frame, bool, error) {
	select {
	case frame := <-s.frames:
		return frame, true, nil
	default:
		return messages.Frame{}, false, nil
	}
}
func (s *sink) RequestFence(_ context.Context, id string) error {
	next := s.fences
	s.fences++
	if next == len(s.turns) {
		s.watchdog.Stop()
		s.completed = true
		s.cancel()
		return nil
	}
	turn := s.turns[next]
	s.clock.AdvanceTo(turn.last)
	s.delivered.Store(int64(next + 1))
	s.watchdog.Reset(s.timeout)
	for _, frame := range turn.during {
		s.frames <- frame
	}
	s.frames <- messages.Frame{Fence: id}
	for _, frame := range turn.after {
		s.frames <- frame
	}
	s.settling.Store(true)
	return nil
}

func (r request) conversation() [][]line {
	if len(r.Turns) > 0 {
		return r.Turns
	}
	return [][]line{r.Messages}
}

func (r request) liveBindingInvalid() bool {
	if len(r.LiveProcessIDs) == 0 || slices.ContainsFunc(r.LiveProcessIDs, func(id int64) bool { return id <= 0 }) {
		return true
	}
	return len(slices.Compact(slices.Sorted(slices.Values(r.LiveProcessIDs)))) != len(r.LiveProcessIDs)
}

func (r request) targetsProduction() bool {
	return slices.Contains(r.LiveProcessIDs, r.ProcessID) || slices.Contains(liveLineage, r.ProcessID)
}

func execute(input io.Reader, output io.Writer) error {
	model, err := processor.LoadModel(os.LookupEnv)
	if err != nil {
		return err
	}
	var req request
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return fmt.Errorf("invalid harness request")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return fmt.Errorf("invalid trailing harness input")
	}
	turns := req.conversation()
	endpoint, err := url.Parse(req.BaseURL)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || req.ProcessID <= 0 || req.PersonaID <= 0 || req.TimeoutSeconds < 1 || req.TimeoutSeconds > 180 || len(req.Messages) > 0 && len(req.Turns) > 0 || len(turns) > maxTurns || len(req.History) > window.MaxLines || req.liveBindingInvalid() || req.targetsProduction() {
		return fmt.Errorf("invalid harness binding or bound")
	}
	for index, turn := range turns {
		if len(turn) == 0 || len(turn) > window.PendingCap {
			return fmt.Errorf("invalid harness binding or bound")
		}
		fresh := 0
		for _, row := range turn {
			if row.Own {
				return fmt.Errorf("trigger cannot be an own echo")
			}
			if !row.InRun {
				fresh++
			}
		}
		if fresh == 0 || index == 0 && fresh != len(turn) {
			return fmt.Errorf("invalid harness binding or bound")
		}
	}
	if slices.ContainsFunc(req.History, func(row line) bool { return row.InRun }) {
		return fmt.Errorf("invalid harness binding or bound")
	}
	var previous int64
	for _, row := range append(append([]line{}, req.History...), slices.Concat(turns...)...) {
		if strings.TrimSpace(row.Speaker) == "" || strings.TrimSpace(row.Text) == "" || row.AtMs < previous {
			return fmt.Errorf("invalid harness line")
		}
		previous = row.AtMs
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := &virtualClock{now: scriptStart}
	timeout := time.Duration(req.TimeoutSeconds) * time.Second
	watchdog := time.AfterFunc(timeout, cancel)
	defer watchdog.Stop()
	s := &sink{ctx: ctx, cancel: cancel, clock: clock, watchdog: watchdog, timeout: timeout, frames: make(chan messages.Frame, window.PendingCap+1), posts: []post{}}
	key := window.Key{Service: "private", Channel: "workflow-check"}
	nextID := 100
	makeFrames := func(rows []line) []messages.Frame {
		frames := make([]messages.Frame, len(rows))
		for i, row := range rows {
			at := scriptStart.Add(time.Duration(row.AtMs) * time.Millisecond)
			id := strconv.Itoa(nextID)
			nextID++
			item := window.Line{ID: id, Key: key, Own: row.Own, Speaker: row.Speaker, Text: row.Text, Time: at}
			frames[i] = messages.Frame{ID: id, Time: at, Line: &item}
		}
		return frames
	}
	s.history = makeFrames(req.History)
	for _, turn := range turns {
		scripted := scriptedTurn{}
		for i, frame := range makeFrames(turn) {
			if turn[i].InRun {
				scripted.during = append(scripted.during, frame)
			} else {
				scripted.after = append(scripted.after, frame)
			}
			scripted.last = frame.Time
		}
		s.turns = append(s.turns, scripted)
	}
	capture := &captureTransport{base: http.DefaultTransport, exchanges: []processExchange{}}
	runner := &recordingRunner{client: processor.NewProcess(req.BaseURL, req.ProcessID, req.PersonaID, model, &http.Client{Transport: capture, Timeout: processor.RunTimeout}), sink: s, calls: []call{}}
	var logs strings.Builder
	gates := &gateRecorder{Handler: slog.NewTextHandler(&logs, nil), turn: &s.delivered, gates: map[int][]gateEntry{}, reasons: map[int]string{}}
	core.New(core.Config{Routes: map[window.Key][]window.Key{key: {key}}, BotName: "GangolfBot"}, s, runner, slog.New(gates), clock.Now).Run(ctx)
	runner.settle(s.posts, gates)
	return json.NewEncoder(output).Encode(struct {
		Completed        bool              `json:"completed"`
		LiveProcessIDs   []int64           `json:"liveProcessIds"`
		Calls            []call            `json:"calls"`
		Posts            []post            `json:"posts"`
		Logs             string            `json:"logs"`
		ProcessResponses []processExchange `json:"processResponses"`
	}{s.completed, req.LiveProcessIDs, runner.calls, s.posts, logs.String(), capture.exchanges})
}

func main() {
	if err := execute(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
