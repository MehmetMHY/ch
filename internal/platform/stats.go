package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/MehmetMHY/ch/pkg/types"
	"github.com/sashabaranov/go-openai"
)

// StatsLabelWidth keeps /state and verbose values in the same column.
const StatsLabelWidth = 17

// verboseRun belongs to the platform manager, not the conversation. Clearing,
// backtracking, restoring sessions, and switching providers never reset it.
// Parallel compression workers update it under the same lock.
type verboseRun struct {
	mu             sync.Mutex
	enabled        bool // Print response blocks and permit pricing network refreshes.
	total          runTotals
	charges        []types.SessionCharge // Active session only, including restored requests.
	pending        *requestStats
	pricingMu      sync.Mutex
	pricingNextTry time.Time
}

type runTotals struct {
	requests, priced, unpriced                              int
	input, output                                           int64
	inputEstimated, outputEstimated, partial, costEstimated bool
	cost                                                    float64
	duration                                                time.Duration
}

type requestStats struct {
	platform, model                                            string
	local, streaming, auxiliary, complete, images              bool
	start, first, last                                         time.Time
	duration                                                   time.Duration
	input, output, cached, cacheWrite, reasoning               *int64
	inputEstimated, outputEstimated, costEstimated             bool
	cost                                                       *float64
	text                                                       strings.Builder
	serverDuration, loadDuration, promptDuration, evalDuration *int64
	promptCount, evalCount                                     *int64
}

// EnableVerbose enables response statistics output and optional pricing refreshes.
// Accounting already runs quietly for /state and is never reset by this call.
func (m *Manager) EnableVerbose() {
	if m.verbose == nil {
		m.verbose = &verboseRun{}
	}
	m.verbose.enabled = true
}

// RunCostSummary returns the current process's cost subtotal without fetching
// metadata or consuming the pending verbose response. Nil managers have no data.
func (m *Manager) RunCostSummary() string {
	if m == nil || m.verbose == nil {
		return "unknown"
	}
	m.verbose.mu.Lock()
	defer m.verbose.mu.Unlock()
	return m.verbose.total.costSummary()
}

func (t runTotals) costSummary() string {
	if t.requests == 0 {
		zero := 0.0
		return statsCostValue(&zero, false)
	}
	if t.priced == 0 {
		return "unknown"
	}
	return statsCostValue(&t.cost, t.costEstimated)
}

func (m *Manager) startStats(messages []openai.ChatCompletionMessage, model string, streaming, auxiliary bool) *requestStats {
	if m.verbose == nil {
		return nil
	}
	s := &requestStats{platform: m.config.CurrentPlatform, model: model, streaming: streaming, auxiliary: auxiliary}
	s.local = localOllama(s.platform, m.config.CurrentBaseURL)
	var input int64 = 3 // Assistant reply framing.
	for _, message := range messages {
		input += 4 + estimateStatsTokens(message.Content)
		for _, part := range message.MultiContent {
			if part.Type == openai.ChatMessagePartTypeText {
				input += estimateStatsTokens(part.Text)
			}
			if part.Type == openai.ChatMessagePartTypeImageURL {
				s.images = true
			}
		}
	}
	s.input, s.inputEstimated = &input, true
	s.start = time.Now()
	return s
}

func localOllama(platform, baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || platform != "ollama" {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

// estimateStatsTokens is intentionally local and deterministic. It estimates
// text, not image pixels or unexposed reasoning, and never calls a token API.
func estimateStatsTokens(text string) int64 {
	n := utf8.RuneCountInString(text)
	if n == 0 {
		return 0
	}
	syntax := 0
	for _, r := range text {
		if strings.ContainsRune("{}[]();=<>_:/\\", r) {
			syntax++
		}
	}
	divisor := 4.0
	if float64(syntax)/float64(n) > 0.08 {
		divisor = 2.8
	}
	return int64(math.Ceil(float64(n) / divisor))
}

func statsObject(raw json.RawMessage) map[string]json.RawMessage {
	var object map[string]json.RawMessage
	_ = json.Unmarshal(raw, &object)
	return object
}

func statsNumber(raw json.RawMessage) *float64 {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	text := string(raw)
	if raw[0] == '"' {
		if json.Unmarshal(raw, &text) != nil {
			return nil
		}
	}
	n, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return nil
	}
	return &n
}

func statsCount(raw json.RawMessage) *int64 {
	n := statsNumber(raw)
	if n == nil || *n >= float64(math.MaxInt64) || math.Trunc(*n) != *n {
		return nil
	}
	v := int64(*n)
	return &v
}

func updateStatsCount(dst **int64, objects ...json.RawMessage) {
	for _, raw := range objects {
		if n := statsCount(raw); n != nil {
			*dst = n
			return
		}
	}
}

// observe reads each response independently. Streaming usage is a cumulative
// snapshot, not a delta: replacing fields prevents double counting final chunks.
func (s *requestStats) observe(raw []byte) {
	if s == nil {
		return
	}
	object := statsObject(raw)
	usage := statsObject(object["usage"])
	if usage == nil {
		usage = statsObject(statsObject(object["x_groq"])["usage"])
	}
	if n := statsCount(usage["prompt_tokens"]); n != nil {
		s.input, s.inputEstimated = n, false
	} else if n := statsCount(usage["input_tokens"]); n != nil {
		s.input, s.inputEstimated = n, false
	}
	if n := statsCount(usage["completion_tokens"]); n != nil {
		s.output, s.outputEstimated = n, false
	} else if n := statsCount(usage["output_tokens"]); n != nil {
		s.output, s.outputEstimated = n, false
	}
	updateStatsCount(&s.cached, statsObject(usage["prompt_tokens_details"])["cached_tokens"], statsObject(usage["input_tokens_details"])["cached_tokens"], usage["prompt_cache_hit_tokens"], usage["cache_read_input_tokens"])
	updateStatsCount(&s.cacheWrite, usage["cache_creation_input_tokens"])
	updateStatsCount(&s.reasoning, statsObject(usage["completion_tokens_details"])["reasoning_tokens"])
	// Anthropic-style input_tokens excludes separately reported cached input.
	if statsCount(usage["prompt_tokens"]) == nil && statsCount(usage["input_tokens"]) != nil {
		n := *s.input
		if s.cached != nil {
			n += *s.cached
		}
		if s.cacheWrite != nil {
			n += *s.cacheWrite
		}
		s.input = &n
	}
	for _, rawCost := range []json.RawMessage{usage["cost"], object["cost"]} {
		if cost := statsNumber(rawCost); cost != nil {
			s.cost = cost
			break
		}
	}
	updateStatsCount(&s.serverDuration, object["total_duration"])
	updateStatsCount(&s.loadDuration, object["load_duration"])
	updateStatsCount(&s.promptDuration, object["prompt_eval_duration"])
	updateStatsCount(&s.evalDuration, object["eval_duration"])
	updateStatsCount(&s.promptCount, object["prompt_eval_count"])
	updateStatsCount(&s.evalCount, object["eval_count"])
	if s.promptCount != nil {
		s.input, s.inputEstimated = s.promptCount, false
	}
	if s.evalCount != nil {
		s.output, s.outputEstimated = s.evalCount, false
	}
	var choices []struct {
		Message statsText `json:"message"`
		Delta   statsText `json:"delta"`
	}
	_ = json.Unmarshal(object["choices"], &choices)
	if len(choices) > 0 {
		text := choices[0].Message
		if s.streaming {
			text = choices[0].Delta
		}
		part := text.Content + text.Reasoning + text.ReasoningContent
		if part != "" {
			now := time.Now()
			if s.streaming && s.first.IsZero() {
				s.first = now
			}
			s.last = now
			s.text.WriteString(part)
		}
	}
}

type statsText struct {
	Content          string `json:"content"`
	Reasoning        string `json:"reasoning"`
	ReasoningContent string `json:"reasoning_content"`
}

// Oversized or unusual response bodies still get the SDK's positive counts and
// returned text. Missing SDK fields are never mistaken for reported zero usage.
func (s *requestStats) observeSDKFallback(resp openai.ChatCompletionResponse) {
	if s.inputEstimated && resp.Usage.PromptTokens > 0 {
		n := int64(resp.Usage.PromptTokens)
		s.input, s.inputEstimated = &n, false
	}
	if s.output == nil && resp.Usage.CompletionTokens > 0 {
		n := int64(resp.Usage.CompletionTokens)
		s.output = &n
	}
	if s.text.Len() == 0 && len(resp.Choices) > 0 {
		s.text.WriteString(resp.Choices[0].Message.Content)
	}
}

func (m *Manager) finishStats(s *requestStats, complete bool) {
	if s == nil {
		return
	}
	// Stop the inference clock before optional pricing metadata or rendering.
	s.duration, s.complete = time.Since(s.start), complete
	if s.output != nil && *s.output == 0 && s.text.Len() > 0 {
		s.output = nil
	}
	if s.output == nil {
		n := estimateStatsTokens(s.text.String())
		s.output, s.outputEstimated = &n, true
	}
	if s.local && s.cost == nil {
		zero := 0.0
		s.cost = &zero
	} else if s.cost == nil && complete && !(s.images && s.inputEstimated) {
		s.cost = m.estimateStatsCost(s)
		s.costEstimated = s.cost != nil
	}
	run := m.verbose
	run.mu.Lock()
	defer run.mu.Unlock()
	charge := types.SessionCharge{USD: s.cost, Estimated: s.costEstimated}
	if s.cost == nil && complete && !(s.images && s.inputEstimated) {
		charge.Platform, charge.Model = s.platform, s.model
		charge.Input, charge.Output = *s.input, *s.output
		charge.Cached, charge.CacheWrite, charge.Reasoning = s.cached, s.cacheWrite, s.reasoning
	}
	run.charges = append(run.charges, charge)
	t := &run.total
	t.requests++
	t.input += *s.input
	t.output += *s.output
	t.inputEstimated = t.inputEstimated || s.inputEstimated
	t.outputEstimated = t.outputEstimated || s.outputEstimated
	t.partial = t.partial || !complete || (s.images && s.inputEstimated)
	t.duration += s.duration
	if s.cost != nil {
		t.priced++
		t.cost += *s.cost
		t.costEstimated = t.costEstimated || s.costEstimated
	}
	if s.cost == nil || (!complete && !s.local) {
		t.unpriced++
	}
	if !s.auxiliary && run.enabled {
		run.pending = s
	}
}

func validStatsPrice(price *float64) bool {
	return price != nil && *price >= 0 && !math.IsNaN(*price) && !math.IsInf(*price, 0)
}

func (m *Manager) estimateStatsCost(s *requestStats) *float64 {
	// Optional pricing must not repeatedly stall offline chats or parallel chunks.
	// Retry network eligibility after one minute; disk/memory prices stay usable.
	run := m.verbose
	run.pricingMu.Lock()
	cfg := *m.config
	if !run.enabled || time.Now().Before(run.pricingNextTry) {
		cfg.ModelsDevEnabled = false
	}
	catalog := getModelsDevClient().catalogWithTimeout(&cfg, 3*time.Second)
	if cfg.ModelsDevEnabled {
		run.pricingNextTry = time.Now().Add(time.Minute)
	}
	run.pricingMu.Unlock()
	return m.catalogCost(catalog, s)
}

func (m *Manager) catalogCost(catalog ModelsDevCatalog, s *requestStats) *float64 {
	provider := catalog[resolveModelsDevProvider(s.platform, m.config)]
	model, ok := provider.Models[s.model]
	if !ok {
		model = provider.Models[normalizeModelIDForLookup(s.model)]
	}
	price := model.Cost
	if price == nil {
		return nil
	}
	if *s.input > 200000 && price.ContextOver200K != nil {
		price = price.ContextOver200K
	}
	if !validStatsPrice(price.Input) || !validStatsPrice(price.Output) {
		return nil
	}
	in, out := float64(*s.input), float64(*s.output)
	cost := in**price.Input + out**price.Output
	if s.cached != nil && validStatsPrice(price.CacheRead) {
		cost += math.Min(in, float64(*s.cached)) * (*price.CacheRead - *price.Input)
	}
	if s.cacheWrite != nil && validStatsPrice(price.CacheWrite) {
		cost += math.Min(in, float64(*s.cacheWrite)) * (*price.CacheWrite - *price.Input)
	}
	if s.reasoning != nil && validStatsPrice(price.Reasoning) {
		cost += math.Min(out, float64(*s.reasoning)) * (*price.Reasoning - *price.Output)
	}
	cost /= 1000000
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return nil
	}
	return &cost
}

func statsTokenValue(n int64, estimated bool) string {
	if estimated {
		return fmt.Sprintf("~%d", n)
	}
	return strconv.FormatInt(n, 10)
}

func statsCostValue(cost *float64, estimated bool) string {
	if cost == nil {
		return "unknown"
	}
	value := fmt.Sprintf("$%.6f", *cost)
	if *cost > 0 && *cost < 0.000001 {
		value = "<$0.000001"
	}
	if estimated {
		value = "~" + value
	}
	return value
}

func statsDuration(d time.Duration) string {
	if d > 0 && d < time.Millisecond {
		return "<1ms"
	}
	return d.Round(time.Millisecond).String()
}

func statsRate(count int64, d time.Duration, estimated bool) string {
	if count <= 0 || d <= 0 {
		return "N/A"
	}
	value := fmt.Sprintf("%.2f tokens/seconds", float64(count)/d.Seconds())
	if estimated {
		value = "~" + value
	}
	return value
}

func renderStats(w io.Writer, s *requestStats, t runTotals, color bool) {
	row := func(label, value string) {
		label += ":"
		if !color {
			fmt.Fprintf(w, "%-*s %s\n", StatsLabelWidth, label, value)
			return
		}
		valueColor := "\033[92m"
		if label == "request:" {
			if !s.complete {
				valueColor = "\033[91m"
			}
		} else if strings.Contains(value, "unknown") || strings.Contains(value, "partial") || strings.HasPrefix(value, "~") || value == "N/A" {
			valueColor = "\033[93m"
		}
		fmt.Fprintf(w, "\033[96m%-*s\033[0m %s%s\033[0m\n", StatsLabelWidth, label, valueColor, value)
	}
	fmt.Fprintln(w)
	row("request", s.platform+"/"+s.model)
	if !s.complete {
		row("request note", "partial (failed/interrupted; billing may be incomplete)")
	}
	row("input tokens", statsTokenValue(*s.input, s.inputEstimated))
	row("output tokens", statsTokenValue(*s.output, s.outputEstimated))
	row("request tokens", statsTokenValue(*s.input+*s.output, s.inputEstimated || s.outputEstimated))
	if s.cached != nil {
		row("cached tokens", strconv.FormatInt(*s.cached, 10))
	}
	if s.cacheWrite != nil {
		row("cache writes", strconv.FormatInt(*s.cacheWrite, 10))
	}
	if s.reasoning != nil {
		row("reasoning tokens", strconv.FormatInt(*s.reasoning, 10))
	}
	row("request duration", statsDuration(s.duration))
	ttft := "N/A"
	if !s.first.IsZero() {
		ttft = statsDuration(s.first.Sub(s.start))
	}
	row("to first token", ttft)
	row("output speed", statsRate(*s.output, s.duration, s.outputEstimated))
	for _, metric := range []struct {
		name  string
		value *int64
	}{
		{"server duration", s.serverDuration}, {"load duration", s.loadDuration},
		{"prompt eval time", s.promptDuration}, {"eval duration", s.evalDuration},
	} {
		if metric.value != nil {
			row(metric.name, statsDuration(time.Duration(*metric.value)))
		}
	}
	if s.promptDuration != nil && s.promptCount != nil {
		row("prompt eval rate", statsRate(*s.promptCount, time.Duration(*s.promptDuration), false))
	}
	row("request cost", statsCostValue(s.cost, s.costEstimated))
	row("total requests", strconv.Itoa(t.requests))
	row("total input", statsTokenValue(t.input, t.inputEstimated))
	row("total output", statsTokenValue(t.output, t.outputEstimated))
	row("total duration", statsDuration(t.duration))
	row("total cost", t.costSummary())
	if s.inputEstimated || s.outputEstimated {
		row("usage note", "estimates exclude image pixels and unexposed reasoning")
	}
	if t.partial {
		row("totals note", "partial usage; unavailable billed tokens cannot be recovered")
	}
}

// PrintVerboseStats is called after rendering the answer and stopping spinners.
// Auxiliary requests only affect totals and never produce their own blocks.
func (m *Manager) PrintVerboseStats() {
	if m.verbose == nil || !m.verbose.enabled {
		return
	}
	m.verbose.mu.Lock()
	s, total := m.verbose.pending, m.verbose.total
	m.verbose.pending = nil
	m.verbose.mu.Unlock()
	if s == nil {
		return
	}
	stat, err := os.Stderr.Stat()
	color := err == nil && stat.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb" && os.Getenv("NO_COLOR") == ""
	renderStats(os.Stderr, s, total, color)
}

type statsContextKey struct{}

// The SDK omits provider-specific cost fields and cannot distinguish absent
// usage from reported zero. Observe bounded non-streaming JSON without changing
// SDK decoding, error handling, cancellation, or streaming behavior.
type statsHTTPClient struct{ openai.HTTPDoer }

func (c statsHTTPClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := c.HTTPDoer.Do(req)
	s, _ := req.Context().Value(statsContextKey{}).(*requestStats)
	if err == nil && s != nil && !s.streaming {
		resp.Body = &statsBody{ReadCloser: resp.Body, stats: s}
	}
	return resp, err
}

type statsBody struct {
	io.ReadCloser
	stats     *requestStats
	data      bytes.Buffer
	truncated bool
}

func (b *statsBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if !b.truncated {
		if b.data.Len()+n <= 4*1024*1024 {
			_, _ = b.data.Write(p[:n])
		} else {
			b.truncated = true
			b.data.Reset()
		}
	}
	return n, err
}

func (b *statsBody) Close() error {
	if !b.truncated {
		b.stats.observe(b.data.Bytes())
	}
	return b.ReadCloser.Close()
}

func statsContext(ctx context.Context, s *requestStats) context.Context {
	if s == nil {
		return ctx
	}
	return context.WithValue(ctx, statsContextKey{}, s)
}
