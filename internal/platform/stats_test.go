package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MehmetMHY/ch/pkg/types"
	"github.com/sashabaranov/go-openai"
)

func isolateStatsCatalog(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	old := getModelsDevClient()
	modelsDevShared = &modelsDevClient{cachePath: filepath.Join(home, "models_dev.json"), metaPath: filepath.Join(home, "models_dev.meta.json")}
	t.Cleanup(func() { modelsDevShared = old })
}

func statsTestManager(t *testing.T, key, serverURL string, slow bool) *Manager {
	t.Helper()
	t.Setenv("STATS_TEST_KEY", "fake")
	cfg := &types.Config{CurrentPlatform: key, IsPipedOutput: true, Platforms: map[string]types.Platform{
		key: {Name: key, BaseURL: types.BaseURLValue{Single: serverURL + "/v1"}, EnvName: "STATS_TEST_KEY"},
	}}
	if slow {
		cfg.SlowModelPatterns = []string{".*"}
	}
	m := NewManager(cfg)
	m.EnableVerbose()
	if err := m.Initialize(); err != nil {
		t.Fatal(err)
	}
	return m
}

func statsValue(t *testing.T, text, label string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, label+":") {
			return strings.TrimSpace(strings.TrimPrefix(line, label+":"))
		}
	}
	t.Fatalf("missing %q in:\n%s", label, text)
	return ""
}

func renderTestStats(m *Manager, color bool) string {
	var out bytes.Buffer
	renderStats(&out, m.verbose.pending, m.verbose.total, color)
	return out.String()
}

func TestVerboseUsageChangesPerRequest(t *testing.T) {
	isolateStatsCatalog(t)
	responses := []string{
		`{"choices":[{"message":{"content":"hello"}}],"usage":{"prompt_tokens":12,"completion_tokens":8,"cost":0.125,"prompt_tokens_details":{"cached_tokens":4},"completion_tokens_details":{"reasoning_tokens":2}}}`,
		`{"choices":[{"message":{"content":"answer","reasoning_content":"hidden but counted"}}]}`,
		`{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":30}}`,
		`{"choices":[{"message":{"content":""}}],"usage":{"prompt_tokens":0,"completion_tokens":0,"cost":0}}`,
	}
	var index int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, responses[index])
		index++
	}))
	defer server.Close()
	m := statsTestManager(t, "together", server.URL, true)
	messages := []types.ChatMessage{{Role: "system", Content: "system"}, {Role: "user", Content: "hi"}}
	for i := range responses {
		if _, err := m.SendChatRequest(messages, "model", new(func()), new(bool)); err != nil {
			t.Fatal(err)
		}
		s := m.verbose.pending
		out := renderTestStats(m, false)
		switch i {
		case 0:
			if *s.input != 12 || *s.output != 8 || s.inputEstimated || s.outputEstimated || *s.cost != 0.125 {
				t.Fatalf("reported usage lost: %+v", s)
			}
			if statsValue(t, out, "cached tokens") != "4" || statsValue(t, out, "reasoning tokens") != "2" {
				t.Fatal(out)
			}
		case 1:
			if !s.inputEstimated || !s.outputEstimated || *s.output != estimateStatsTokens("answerhidden but counted") || s.cost != nil || s.cached != nil || s.reasoning != nil {
				t.Fatalf("stale or missing fallback data: %+v", s)
			}
			if statsValue(t, out, "total cost") != "$0.125000" || m.verbose.total.unpriced != 1 {
				t.Fatal(out)
			}
		case 2:
			if s.inputEstimated || *s.input != 30 || !s.outputEstimated || s.cost != nil {
				t.Fatalf("partial usage: %+v", s)
			}
		case 3:
			if s.inputEstimated || s.outputEstimated || *s.input != 0 || *s.output != 0 || s.cost == nil || *s.cost != 0 {
				t.Fatalf("explicit zero treated as missing: %+v", s)
			}
		}
		if statsValue(t, out, "to first token") != "N/A" || strings.Contains(out, "generation rate:") {
			t.Fatal(out)
		}
	}
	if m.verbose.total.requests != 4 || m.verbose.total.unpriced != 2 || m.verbose.total.cost != 0.125 {
		t.Fatalf("totals: %+v", m.verbose.total)
	}
	// A new process/manager never inherits totals from the conversation config.
	fresh := NewManager(m.config)
	fresh.EnableVerbose()
	if fresh.verbose.total.requests != 0 {
		t.Fatal("new run inherited totals")
	}
}

func TestVerboseStreamingUsageOnlyChunks(t *testing.T) {
	isolateStatsCatalog(t)
	var includeUsage bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			StreamOptions struct {
				IncludeUsage bool `json:"include_usage"`
			} `json:"stream_options"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		includeUsage = payload.StreamOptions.IncludeUsage
		w.Header().Set("Content-Type", "text/event-stream")
		for _, raw := range []string{
			`{"choices":[{"delta":{"role":"assistant"}}]}`,
			`{"choices":[{"delta":{"reasoning":"think"}}]}`,
			`{"choices":[{"delta":{"content":"answer"}}]}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":9,"cost":0.5}}`,
			`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":9,"cost":0.5}}`,
		} {
			io.WriteString(w, "data: "+raw+"\n\n")
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	m := statsTestManager(t, "together", server.URL, false)
	response, _, err := captureStreamingStdout(t, func() (string, error) {
		return m.SendChatRequest([]types.ChatMessage{{Role: "user", Content: "hi"}}, "model", new(func()), new(bool))
	})
	if err != nil || response != "answer" {
		t.Fatalf("response=%q err=%v", response, err)
	}
	s := m.verbose.pending
	if !includeUsage || s.first.IsZero() || *s.input != 20 || *s.output != 9 || *s.cost != 0.5 || m.verbose.total.input != 20 {
		t.Fatalf("stream snapshots were lost/double counted: %+v", s)
	}
	if s.text.String() != "thinkanswer" {
		t.Fatal("received reasoning not counted")
	}
}

func TestVerboseOllamaOptionalMetrics(t *testing.T) {
	isolateStatsCatalog(t)
	var native = true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if native {
			io.WriteString(w, `{"choices":[{"message":{"content":"hello"}}],"total_duration":3000000000,"load_duration":100000000,"prompt_eval_count":10,"prompt_eval_duration":500000000,"eval_count":50,"eval_duration":2000000000}`)
		} else {
			io.WriteString(w, `{"choices":[{"message":{"content":"hello"}}]}`)
		}
	}))
	defer server.Close()
	m := statsTestManager(t, "ollama", server.URL, true)
	for i := range 3 {
		native = i != 1
		if _, err := m.SendChatRequest([]types.ChatMessage{{Role: "user", Content: "hi"}}, "local", new(func()), new(bool)); err != nil {
			t.Fatal(err)
		}
		out := renderTestStats(m, false)
		if statsValue(t, out, "request cost") != "$0.000000" {
			t.Fatal(out)
		}
		if native {
			if statsValue(t, out, "eval duration") != "2s" || statsValue(t, out, "prompt eval rate") != "20.00 tokens/seconds" {
				t.Fatal(out)
			}
		} else if m.verbose.pending.evalDuration != nil || !m.verbose.pending.outputEstimated {
			t.Fatal("reused unavailable local metrics")
		}
		if strings.Contains(out, "generation rate:") {
			t.Fatal("generation rate must not be printed, including for Ollama")
		}
	}
	m.config.CurrentBaseURL = "https://ollama.example/v1"
	s := m.startStats(nil, "remote", false, false)
	m.finishStats(s, true)
	if s.local || s.cost != nil {
		t.Fatal("remote Ollama incorrectly priced as free")
	}
}

func TestVerboseEstimationAndMalformedStats(t *testing.T) {
	for _, tc := range []struct {
		text string
		want int64
	}{
		{"", 0}, {"a", 1}, {"hello world!", 3}, {"日本語です", 2}, {`{"key": 123}`, 5},
	} {
		if got := estimateStatsTokens(tc.text); got != tc.want {
			t.Errorf("estimate %q = %d, want %d", tc.text, got, tc.want)
		}
	}
	isolateStatsCatalog(t)
	m := NewManager(&types.Config{CurrentPlatform: "custom"})
	m.EnableVerbose()
	s := m.startStats([]openai.ChatCompletionMessage{{Role: "system", Content: "abcd"}, {Role: "user", Content: "abcd", MultiContent: []openai.ChatMessagePart{{Type: openai.ChatMessagePartTypeImageURL}}}}, "m", true, false)
	if *s.input != 13 || !s.images {
		t.Fatalf("framing or image accounting incorrect: %+v", s)
	}
	s.observe([]byte(`{"choices":[{"delta":{"role":"assistant"}}],"usage":{"prompt_tokens":-1,"completion_tokens":2.5,"cost":"NaN"}}`))
	if !s.first.IsZero() || !s.inputEstimated || s.output != nil || s.cost != nil {
		t.Fatal("invalid statistics accepted")
	}
	s.observe([]byte(`{"choices":[{"delta":{"reasoning":"thinking"}}],"usage":{"completion_tokens":0,"cost":"nonsense"}}`))
	m.finishStats(s, true)
	if s.first.IsZero() || !s.outputEstimated || *s.output == 0 || s.cost != nil || !m.verbose.total.partial {
		t.Fatalf("bad fallback: %+v", s)
	}
	for _, value := range []string{`null`, `-1`, `1.2`, `"NaN"`, `"Inf"`, `9223372036854775808`} {
		if statsCount([]byte(value)) != nil {
			t.Errorf("invalid count accepted: %s", value)
		}
	}
}

func TestVerboseCatalogPricing(t *testing.T) {
	for _, tc := range []struct {
		name, price, usage string
		want               *float64
	}{
		{"ordinary", `{"input":2,"output":4}`, `{"prompt_tokens":1000,"completion_tokens":100}`, statsFloat(0.0024)},
		{"cache and reasoning", `{"input":2,"output":4,"cache_read":0.5,"reasoning":6}`, `{"prompt_tokens":1000,"completion_tokens":100,"prompt_tokens_details":{"cached_tokens":200},"completion_tokens_details":{"reasoning_tokens":20}}`, statsFloat(0.00214)},
		{"explicit free", `{"input":0,"output":0}`, `{"prompt_tokens":1000,"completion_tokens":100}`, statsFloat(0)},
		{"missing output price", `{"input":2}`, `{"prompt_tokens":1000,"completion_tokens":100}`, nil},
		{"negative price", `{"input":-1,"output":4}`, `{"prompt_tokens":1000,"completion_tokens":100}`, nil},
		{"large context tier", `{"input":2,"output":4,"context_over_200k":{"input":4,"output":8}}`, `{"prompt_tokens":200001,"completion_tokens":100}`, statsFloat(0.800804)},
		{"provider wins", `{"input":2,"output":4}`, `{"prompt_tokens":1000,"completion_tokens":100,"cost":0.8}`, statsFloat(0.8)},
		{"native cache input", `{"input":2,"output":4,"cache_read":0.5,"cache_write":3}`, `{"input_tokens":100,"cache_read_input_tokens":200,"cache_creation_input_tokens":50,"output_tokens":100}`, statsFloat(0.00085)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateStatsCatalog(t)
			var price ModelsDevCost
			if err := json.Unmarshal([]byte(tc.price), &price); err != nil {
				t.Fatal(err)
			}
			writeCacheFile(t, ModelsDevCatalog{"togetherai": {Models: map[string]ModelsDevModel{"m": {Cost: &price}}}})
			m := NewManager(&types.Config{CurrentPlatform: "together", Platforms: map[string]types.Platform{"together": {ModelsDevProvider: "togetherai"}}})
			m.EnableVerbose()
			s := m.startStats(nil, "models/m", false, false)
			s.observe([]byte(`{"usage":` + tc.usage + `}`))
			m.finishStats(s, true)
			if (s.cost == nil) != (tc.want == nil) || (tc.want != nil && math.Abs(*s.cost-*tc.want) > 1e-10) {
				t.Fatalf("cost=%v want=%v", s.cost, tc.want)
			}
			if tc.want != nil && tc.name != "provider wins" && !s.costEstimated {
				t.Fatal("catalog cost not marked estimated")
			}
		})
	}
}

func statsFloat(n float64) *float64 { return &n }

type statsRoundTripper func(*http.Request) (*http.Response, error)

func (f statsRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVerbosePricingNetworkFallback(t *testing.T) {
	for _, mode := range []string{"fetch", "offline", "stale", "disabled", "reported"} {
		t.Run(mode, func(t *testing.T) {
			isolateStatsCatalog(t)
			calls := 0
			old := http.DefaultTransport
			http.DefaultTransport = statsRoundTripper(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != ModelsDevURL {
					t.Errorf("unexpected network request: %s", r.URL)
				}
				if mode != "fetch" {
					return nil, errors.New("offline")
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"custom":{"models":{"m":{"cost":{"input":1,"output":2}}}}}`))}, nil
			})
			t.Cleanup(func() { http.DefaultTransport = old })
			if mode == "stale" {
				writeCacheFile(t, ModelsDevCatalog{"custom": {Models: map[string]ModelsDevModel{"m": {Cost: &ModelsDevCost{Input: statsFloat(1), Output: statsFloat(2)}}}}})
			}
			m := NewManager(&types.Config{CurrentPlatform: "custom", ModelsDevEnabled: mode != "disabled"})
			m.EnableVerbose()
			for range 2 {
				s := m.startStats(nil, "m", false, false)
				usage := `{"usage":{"prompt_tokens":100,"completion_tokens":20}}`
				if mode == "reported" {
					usage = `{"usage":{"prompt_tokens":100,"completion_tokens":20,"cost":0.01}}`
				}
				s.observe([]byte(usage))
				m.finishStats(s, true)
				if (s.cost != nil) != (mode == "fetch" || mode == "stale" || mode == "reported") {
					t.Fatalf("wrong fallback for %s", mode)
				}
			}
			wantCalls := 1
			if mode == "disabled" || mode == "reported" {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatalf("network calls=%d want=%d", calls, wantCalls)
			}
		})
	}
}

func TestVerboseAuxiliaryRequestsAndConcurrency(t *testing.T) {
	isolateStatsCatalog(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":"summary"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"cost":0.01}}`)
	}))
	defer server.Close()
	m := statsTestManager(t, "custom", server.URL, true)
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			if _, err := m.SendSilentChatRequestWithContext(context.Background(), []types.ChatMessage{{Role: "user", Content: "summarize"}}, "m"); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	if m.verbose.pending != nil || m.verbose.total.requests != 8 || m.verbose.total.input != 80 || math.Abs(m.verbose.total.cost-0.08) > 1e-10 {
		t.Fatalf("auxiliary totals: %+v", m.verbose.total)
	}
	if _, err := m.SendSilentChatRequest(nil, "m", new(func()), new(bool)); err != nil {
		t.Fatal(err)
	}
	if m.verbose.pending != nil || m.verbose.total.requests != 9 {
		t.Fatal("silent request printed or was not accounted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.SendSilentChatRequestWithContext(ctx, nil, "m"); err == nil {
		t.Fatal("cancel ignored")
	}
	if m.verbose.total.requests != 10 || !m.verbose.total.partial || m.verbose.total.unpriced != 1 {
		t.Fatal("cancelled auxiliary request lost")
	}
}

type statsDoer func(*http.Request) (*http.Response, error)

func (f statsDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type statsInterruptedBody struct {
	first  bool
	cancel func()
}

func (b *statsInterruptedBody) Read(p []byte) (int, error) {
	if !b.first {
		b.first = true
		return copy(p, "data: {\"choices\":[{\"delta\":{\"content\":\"partial answer\"}}]}\n\n"), nil
	}
	b.cancel()
	return 0, context.Canceled
}
func (*statsInterruptedBody) Close() error { return nil }

func TestVerboseInterruptedAndFailedRequests(t *testing.T) {
	isolateStatsCatalog(t)
	m := NewManager(&types.Config{CurrentPlatform: "custom", IsPipedOutput: true})
	m.EnableVerbose()
	var cancel func()
	cfg := openai.DefaultConfig("fake")
	cfg.HTTPClient = statsDoer(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: &statsInterruptedBody{cancel: cancel}}, nil
	})
	m.client = openai.NewClientWithConfig(cfg)
	response, _, err := captureStreamingStdout(t, func() (string, error) {
		return m.SendChatRequest([]types.ChatMessage{{Role: "user", Content: "hello"}}, "m", &cancel, new(bool))
	})
	if err != nil || response != "partial answer" {
		t.Fatalf("cancel changed existing behavior: %q %v", response, err)
	}
	if s := m.verbose.pending; s.complete || s.cost != nil || !s.outputEstimated || s.first.IsZero() {
		t.Fatalf("partial stats lost: %+v", s)
	}
	if !strings.Contains(renderTestStats(m, false), "billing may be incomplete") {
		t.Fatal("missing partial warning")
	}
	m.config.SlowModelPatterns = []string{".*"}
	cfg.HTTPClient = statsHTTPClient{statsDoer(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"error":{"message":"unavailable"},"usage":{"prompt_tokens":9,"completion_tokens":3,"cost":0.02}}`))}, nil
	})}
	m.client = openai.NewClientWithConfig(cfg)
	if _, err := m.SendChatRequest(nil, "m", new(func()), new(bool)); err == nil {
		t.Fatal("provider error suppressed")
	}
	if m.verbose.total.requests != 2 || math.Abs(m.verbose.total.cost-0.02) > 1e-10 || m.verbose.total.unpriced != 2 {
		t.Fatalf("failed reported usage lost: %+v", m.verbose.total)
	}
}

func TestVerboseRendering(t *testing.T) {
	isolateStatsCatalog(t)
	m := NewManager(&types.Config{CurrentPlatform: "custom"})
	m.EnableVerbose()
	s := m.startStats(nil, "m", true, false)
	s.observe([]byte(`{"choices":[{"delta":{"reasoning":"reason"}}]}`))
	s.first, s.last = s.start.Add(time.Second), s.start.Add(3*time.Second)
	s.observe([]byte(`{"usage":{"prompt_tokens":100,"completion_tokens":50,"cost":0.1}}`))
	m.finishStats(s, true)
	s.duration = 4 * time.Second
	out := renderTestStats(m, false)
	if statsValue(t, out, "to first token") != "1s" || statsValue(t, out, "output speed") != "12.50 tokens/seconds" {
		t.Fatal(out)
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line[17] != ' ' || line[18] == ' ' || strings.ContainsRune(line, '\t') {
			t.Fatalf("unaligned value: %q", line)
		}
	}
	colored := renderTestStats(m, true)
	if !strings.Contains(colored, "\033[96mrequest:") || !strings.Contains(colored, "\033[92m100") || !strings.Contains(colored, "\033[92m12.50 tokens/seconds") {
		t.Fatal("colors do not match CLI style")
	}
	if statsRate(1, 0, false) != "N/A" || statsRate(0, time.Second, false) != "N/A" || statsCostValue(statsFloat(1e-9), false) != "<$0.000001" {
		t.Fatal("zero/tiny formatting")
	}
}

func TestVerboseBufferedResponseRate(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		streaming               bool
		first, last             time.Duration
		duration                time.Duration
		output                  int64
		estimated               bool
		evalCount, evalDuration *int64
		wantThroughput          string
	}{
		{name: "reported burst", streaming: true, first: 1849 * time.Millisecond, last: 1849*time.Millisecond + 171*time.Microsecond, duration: 1850 * time.Millisecond, output: 10, wantThroughput: "5.41 tokens/seconds"},
		{name: "single chunk", streaming: true, first: 1849 * time.Millisecond, last: 1849 * time.Millisecond, duration: 1850 * time.Millisecond, output: 10, wantThroughput: "5.41 tokens/seconds"},
		{name: "estimated burst", streaming: true, first: 1849 * time.Millisecond, last: 1849*time.Millisecond + 171*time.Microsecond, duration: 1850 * time.Millisecond, output: 10, estimated: true, wantThroughput: "~5.41 tokens/seconds"},
		{name: "non-streaming", duration: 1850 * time.Millisecond, output: 10, wantThroughput: "5.41 tokens/seconds"},
		{name: "native timing", streaming: true, first: 1849 * time.Millisecond, last: 1849*time.Millisecond + 171*time.Microsecond, duration: 1850 * time.Millisecond, output: 10, evalCount: statsInt(10), evalDuration: statsInt(int64(time.Second)), wantThroughput: "5.41 tokens/seconds"},
		{name: "zero native duration", streaming: true, duration: 1850 * time.Millisecond, output: 10, evalCount: statsInt(10), evalDuration: statsInt(0), wantThroughput: "5.41 tokens/seconds"},
		{name: "zero request duration", output: 10, wantThroughput: "N/A"},
		{name: "zero output", duration: 1850 * time.Millisecond, wantThroughput: "N/A"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Unix(1000, 0)
			s := &requestStats{platform: "test", model: "m", complete: true, streaming: tc.streaming, start: start, duration: tc.duration, input: statsInt(134), output: statsInt(tc.output), outputEstimated: tc.estimated, evalCount: tc.evalCount, evalDuration: tc.evalDuration}
			if tc.first != 0 {
				s.first = start.Add(tc.first)
			}
			if tc.last != 0 {
				s.last = start.Add(tc.last)
			}
			var out bytes.Buffer
			renderStats(&out, s, runTotals{requests: 1}, false)
			if strings.Contains(out.String(), "generation rate:") || statsValue(t, out.String(), "output speed") != tc.wantThroughput {
				t.Fatal(out.String())
			}
		})
	}
}

func statsInt(n int64) *int64 { return &n }

func TestVerboseCompactRendering(t *testing.T) {
	for _, complete := range []bool{true, false} {
		s := &requestStats{
			platform: "unknown-provider", model: "m", complete: complete,
			input: statsInt(10), output: statsInt(5), duration: 2 * time.Second,
			inputEstimated: true, outputEstimated: true, costEstimated: true,
			cost: statsFloat(0.001), evalCount: statsInt(5), evalDuration: statsInt(int64(time.Second)),
			cached: statsInt(1), cacheWrite: statsInt(2), reasoning: statsInt(1),
			serverDuration: statsInt(int64(2 * time.Second)), loadDuration: statsInt(int64(time.Second)),
			promptDuration: statsInt(int64(time.Second)), promptCount: statsInt(10),
		}
		var plain bytes.Buffer
		renderStats(&plain, s, runTotals{requests: 1}, false)
		for label, want := range map[string]string{
			"request": "unknown-provider/m", "input tokens": "~10", "output tokens": "~5",
			"output speed":  "~2.50 tokens/seconds",
			"request cost":  "~$0.001000",
			"cached tokens": "1", "cache writes": "2", "prompt eval time": "1s",
			"total input": "0", "total output": "0", "total duration": "0s",
		} {
			if got := statsValue(t, plain.String(), label); got != want {
				t.Errorf("%s = %q, want %q", label, got, want)
			}
		}
		for _, removed := range []string{" (estimated)", " (end-to-end)", " (complete)", "generation rate:", "\033["} {
			if strings.Contains(plain.String(), removed) {
				t.Errorf("unexpected %q in %s", removed, plain.String())
			}
		}
		for _, line := range strings.Split(strings.TrimSpace(plain.String()), "\n") {
			if len(line) < 19 || line[17] != ' ' || line[18] == ' ' || strings.ContainsRune(line, '\t') {
				t.Fatalf("misaligned compact row: %q", line)
			}
		}
		if strings.Contains(plain.String(), "request note:") == complete {
			t.Fatal("failed plain-text requests must retain their warning")
		}
		var colored bytes.Buffer
		renderStats(&colored, s, runTotals{requests: 1}, true)
		requestColor := "\033[92m"
		if !complete {
			requestColor = "\033[91m"
		}
		if !strings.Contains(colored.String(), requestColor+"unknown-provider/m\033[0m") || !strings.Contains(colored.String(), "\033[93m~10\033[0m") {
			t.Fatalf("request status or estimate colors incorrect: %q", colored.String())
		}
	}
}

func TestVerboseBodyBoundAndDisabledMode(t *testing.T) {
	isolateStatsCatalog(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if _, ok := payload["stream_options"]; ok {
			t.Error("disabled verbose added stream options")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	m := statsTestManager(t, "ollama", server.URL, false)
	m.verbose = nil
	_, _, err := captureStreamingStdout(t, func() (string, error) { return m.SendChatRequest(nil, "m", new(func()), new(bool)) })
	if err != nil || requests.Load() != 1 {
		t.Fatal("disabled mode behavior changed")
	}
	text := strings.Repeat("x", 4*1024*1024+1)
	body := &statsBody{ReadCloser: io.NopCloser(strings.NewReader(text)), stats: &requestStats{}}
	data, err := io.ReadAll(body)
	if err != nil || string(data) != text || !body.truncated || body.data.Len() != 0 {
		t.Fatal("bounded observer changed response or retained oversized body")
	}
	if err := body.Close(); err != nil {
		t.Fatal(err)
	}
	// Stats fields and the runtime opt-in never appear in session JSON.
	data, err = json.Marshal(types.SessionFile{})
	if err != nil || strings.Contains(string(data), "verbose") || strings.Contains(string(data), "usage") {
		t.Fatal(string(data))
	}
}

func TestVerbosePrintConsumesPendingOnce(t *testing.T) {
	isolateStatsCatalog(t)
	m := NewManager(&types.Config{CurrentPlatform: "custom"})
	m.EnableVerbose()
	s := m.startStats(nil, "m", false, false)
	m.finishStats(s, true)
	f, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stderr
	os.Stderr = f
	t.Cleanup(func() { os.Stderr = old })
	m.PrintVerboseStats()
	m.PrintVerboseStats()
	data, err := os.ReadFile(f.Name())
	if err != nil || strings.Count(string(data), "request:") != 1 || strings.Contains(string(data), "\033[") {
		t.Fatalf("duplicated/colored redirected stats: %s %v", data, err)
	}
}

func TestQuietRunCostAccounting(t *testing.T) {
	isolateStatsCatalog(t)
	writeCacheFile(t, ModelsDevCatalog{"custom": {Models: map[string]ModelsDevModel{
		"cached": {Cost: &ModelsDevCost{Input: statsFloat(1), Output: statsFloat(2)}},
	}}})
	fetches := 0
	old := http.DefaultTransport
	http.DefaultTransport = statsRoundTripper(func(r *http.Request) (*http.Response, error) {
		fetches++
		return nil, errors.New("quiet accounting must not fetch metadata")
	})
	t.Cleanup(func() { http.DefaultTransport = old })
	m := NewManager(&types.Config{CurrentPlatform: "custom", ModelsDevEnabled: true})
	if got := m.RunCostSummary(); got != "$0.000000" {
		t.Fatalf("fresh run cost=%s", got)
	}
	for _, tc := range []struct {
		model, usage, want string
		auxiliary          bool
	}{
		{"reported", `{"prompt_tokens":100,"completion_tokens":20,"cost":0.01}`, "$0.010000", false},
		{"cached", `{"prompt_tokens":100,"completion_tokens":20}`, "~$0.010140", false},
		{"missing", `{"prompt_tokens":100,"completion_tokens":20}`, "~$0.010140", false},
		{"auxiliary", `{"prompt_tokens":100,"completion_tokens":20,"cost":0.02}`, "~$0.030140", true},
	} {
		s := m.startStats(nil, tc.model, false, tc.auxiliary)
		s.observe([]byte(`{"usage":` + tc.usage + `}`))
		m.finishStats(s, true)
		if got := m.RunCostSummary(); got != tc.want {
			t.Errorf("model %s: cost=%s want=%s", tc.model, got, tc.want)
		}
		if m.verbose.pending != nil {
			t.Fatal("quiet accounting retained a verbose output block")
		}
	}
	if fetches != 0 {
		t.Fatalf("quiet accounting fetched pricing %d times", fetches)
	}
	if getModelsDevClient().catalogTime.Unix() != 0 {
		t.Fatal("cache-only accounting changed the catalog's refresh age")
	}
	before := m.RunCostSummary()
	saved := &types.SessionFile{Charges: m.SessionCharges()}
	if m.SessionCostSummary() != before {
		t.Fatal("session omitted auxiliary or estimated costs")
	}
	m.EnableVerbose()
	if m.RunCostSummary() != before || m.verbose.total.requests != 4 {
		t.Fatal("enabling verbose reset already tracked costs")
	}
	s := m.startStats(nil, "reported", false, false)
	s.observe([]byte(`{"usage":{"prompt_tokens":1,"completion_tokens":1,"cost":0.01}}`))
	m.finishStats(s, true)
	_ = m.RunCostSummary()
	if m.verbose.pending != s {
		t.Fatal("reading cost consumed the pending verbose response")
	}
	m.RestoreSessionCharges(saved)
	m.RestoreSessionCharges(saved)
	if m.SessionCostSummary() != before || m.RunCostSummary() != "~$0.040140" {
		t.Fatal("restore must replace session costs and preserve run totals")
	}
	if got := NewManager(m.config).RunCostSummary(); got != "$0.000000" {
		t.Fatalf("new run inherited costs: %s", got)
	}
	if got := (*Manager)(nil).RunCostSummary(); got != "unknown" {
		t.Fatalf("nil manager cost=%s", got)
	}
}

func TestQuietRequestsCaptureReportedCosts(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "non-streaming", true: "streaming"}[stream], func(t *testing.T) {
			isolateStatsCatalog(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if _, ok := body["stream_options"]; ok {
					t.Error("quiet accounting changed streaming options")
				}
				if stream {
					w.Header().Set("Content-Type", "text/event-stream")
					io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"}}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"cost\":0.01}}\n\ndata: [DONE]\n\n")
				} else {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":2,"cost":0.01}}`)
				}
			}))
			defer server.Close()
			t.Setenv("STATS_TEST_KEY", "fake")
			cfg := &types.Config{CurrentPlatform: "together", IsPipedOutput: true, Platforms: map[string]types.Platform{
				"together": {Name: "together", BaseURL: types.BaseURLValue{Single: server.URL + "/v1"}, EnvName: "STATS_TEST_KEY"},
			}}
			if !stream {
				cfg.SlowModelPatterns = []string{".*"}
			}
			m := NewManager(cfg)
			if err := m.Initialize(); err != nil {
				t.Fatal(err)
			}
			_, _, err := captureStreamingStdout(t, func() (string, error) { return m.SendChatRequest(nil, "m", new(func()), new(bool)) })
			if err != nil {
				t.Fatal(err)
			}
			if m.RunCostSummary() != "$0.010000" || m.verbose.pending != nil || m.verbose.enabled {
				t.Fatalf("quiet cost missing or verbose enabled: %s", m.RunCostSummary())
			}
		})
	}
}
