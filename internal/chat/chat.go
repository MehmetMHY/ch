package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MehmetMHY/ch/internal/config"
	"github.com/MehmetMHY/ch/internal/platform"
	"github.com/MehmetMHY/ch/internal/ui"
	"github.com/MehmetMHY/ch/pkg/types"
	"github.com/ergochat/readline"
	"github.com/google/uuid"
	"github.com/tiktoken-go/tokenizer"
)

// Manager handles chat operations
type Manager struct {
	state               *types.AppState
	platformManager     *platform.Manager
	forkSessionOnSave   bool
	forkSessionBaseline string
}

const (
	latestSessionPointerFilename = "ch_session_latest.ptr"
	// (9-1-2026) hardcoded MRU cap keeps -c O(1) without config bloat
	latestSessionPointerLimit = 10

	// compressPrompt is the system instruction sent to the model when
	// generating a continuation summary. It asks for a dense, specific
	// summary that preserves all actionable context for future turns.
	compressPrompt = "Summarize this conversation for future continuation. " +
		"Preserve user goals, decisions, constraints, file paths, commands, " +
		"errors, code changes, open tasks, and unresolved questions. " +
		"Be dense and specific. Do not add preamble."

	// compressChunkPrompt is used for individual chunks in the map-reduce
	// path when the conversation is too large for a single request.
	compressChunkPrompt = "You are summarizing ONE part of a longer conversation " +
		"between a user and an AI assistant. Concisely summarize the topics, " +
		"questions, and answers in this part. It is only a fragment, so do " +
		"not worry about overall conclusions. Do not add commentary or a " +
		"preamble, just the summary."

	// compressCombinePrompt is used to merge partial summaries into one.
	compressCombinePrompt = "The following are summaries of consecutive parts " +
		"of a single conversation between a user and an AI assistant. " +
		"Combine them into one concise summary capturing the main topics, " +
		"questions asked, and any conclusions reached, so it can be found " +
		"later for continuation. Do not add commentary or a preamble, " +
		"just the summary."

	// compressDefaultMaxChars is the conservative char-based limit for
	// chunk size when no model context window is known. At ~4 chars/token
	// this is ~20K tokens, safe for any model with a 32K+ context window.
	compressDefaultMaxChars = 80000

	// compressCharPerToken is the rough char-to-token ratio used to
	// convert a token context window into a char-based chunk size.
	compressCharPerToken = 4

	// compressContextFraction is the fraction of the model's context
	// window used for chunk input. The remainder covers the system prompt,
	// the output summary, and a safety margin.
	compressContextFraction = 0.4

	// compressMaxRetries is the maximum number of times the compression
	// will retry with progressively smaller chunks when a request fails
	// with a context-length-type error. Each retry halves the chunk size.
	compressMaxRetries = 3

	// compressMinChunkChars is the floor for chunk size during retries.
	// Below this, further halving would produce absurdly tiny requests,
	// so we give up instead.
	compressMinChunkChars = 1000

	// compressParallelism is the maximum number of concurrent chunk
	// summarization requests. This limits API rate-limit pressure while
	// still parallelizing the slow map phase. For a local Ollama model
	// the bottleneck is local inference, so higher concurrency helps less;
	// for cloud providers it cuts wall time roughly in proportion.
	compressParallelism = 4
)

// looksLikeContextLengthError checks whether an error message indicates
// the request exceeded the model's context window. This is used to
// trigger an adaptive retry with smaller chunks. The check is intentionally
// broad: it matches common phrasing across providers (OpenAI, Anthropic,
// Google, Groq, etc.) without requiring exact error codes.
func looksLikeContextLengthError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, pattern := range []string{
		"context length",
		"maximum context",
		"too long",
		"too many tokens",
		"token limit",
		"maximum number of tokens",
		"exceeds the model",
		"reduce the length",
		"context window",
		"input length",
		"max_tokens",
	} {
		if strings.Contains(msg, pattern) {
			return true
		}
	}
	return false
}

// NewManager creates a new chat manager
func NewManager(state *types.AppState) *Manager {
	return &Manager{
		state: state,
	}
}

// SetPlatformManager wires a platform manager so chat helpers can issue
// auxiliary requests (e.g. AI-generated filename suggestions during !e).
func (m *Manager) SetPlatformManager(pm *platform.Manager) {
	m.platformManager = pm
}

func (m *Manager) SessionCostSummary() string {
	return m.platformManager.SessionCostSummary()
}

// AddUserMessage adds a user message to the chat
func (m *Manager) AddUserMessage(content string) {
	m.state.Messages = append(m.state.Messages, types.ChatMessage{
		Role:    "user",
		Content: content,
	})
}

// AddAssistantMessage adds an assistant message to the chat
func (m *Manager) AddAssistantMessage(content string) {
	m.state.Messages = append(m.state.Messages, types.ChatMessage{
		Role:    "assistant",
		Content: content,
	})
}

// AddToHistory adds an entry to the chat history
func (m *Manager) AddToHistory(user, bot string) {
	m.state.ChatHistory = append(m.state.ChatHistory, types.ChatHistory{
		Time:            time.Now().Unix(),
		User:            user,
		Bot:             bot,
		Platform:        m.state.Config.CurrentPlatform,
		Model:           m.state.Config.CurrentModel,
		ReasoningEffort: m.activeReasoningEffort(),
	})
}

// AddToHistoryWithContext adds an entry with full context content that gets
// persisted in sessions and used in exports/clipboard instead of the summary
func (m *Manager) AddToHistoryWithContext(user, bot, context string) {
	m.state.ChatHistory = append(m.state.ChatHistory, types.ChatHistory{
		Time:            time.Now().Unix(),
		User:            user,
		Bot:             bot,
		Platform:        m.state.Config.CurrentPlatform,
		Model:           m.state.Config.CurrentModel,
		Context:         context,
		ReasoningEffort: m.activeReasoningEffort(),
	})
}

func (m *Manager) activeReasoningEffort() string {
	if m.platformManager != nil {
		return m.platformManager.GetReasoningEffortForModel(m.state.Config.CurrentModel)
	}
	return m.state.ReasoningEffort
}

// EffectiveUserContent returns Context if set, otherwise User
func EffectiveUserContent(entry types.ChatHistory) string {
	if entry.Context != "" {
		return entry.Context
	}
	return entry.User
}

// RemoveLastUserMessage removes the last message only when it is a user message.
func (m *Manager) RemoveLastUserMessage() {
	if len(m.state.Messages) > 0 && m.state.Messages[len(m.state.Messages)-1].Role == "user" {
		m.state.Messages = m.state.Messages[:len(m.state.Messages)-1]
	}
}

// RemovePendingUserMessage removes the exact pending user message added before
// a provider request. It avoids trimming valid history if another path changed
// the latest message while the request was in flight.
func (m *Manager) RemovePendingUserMessage(content string) bool {
	if len(m.state.Messages) == 0 {
		return false
	}

	last := m.state.Messages[len(m.state.Messages)-1]
	if last.Role != "user" || last.Content != content {
		return false
	}

	m.state.Messages = m.state.Messages[:len(m.state.Messages)-1]
	return true
}

// ClearHistory clears conversation content and attachments, preserving runtime settings.
func (m *Manager) ClearHistory() {
	m.state.Messages = []types.ChatMessage{
		{Role: "system", Content: m.state.Config.SystemPrompt},
	}
	m.state.ChatHistory = []types.ChatHistory{
		{Time: time.Now().Unix(), User: m.state.Config.SystemPrompt, Bot: "", Platform: m.state.Config.CurrentPlatform, Model: m.state.Config.CurrentModel},
	}
	m.state.Compressions = nil
	m.state.Images = nil
}

// ExportFullHistory exports the entire chat history to a JSON file.
func (m *Manager) ExportFullHistory() (string, error) {
	if len(m.state.ChatHistory) <= 1 {
		return "", fmt.Errorf("no chat history to export")
	}

	chatID := uuid.New().String()
	filename := fmt.Sprintf("ch_%s.json", chatID)

	currentDir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	fullPath := filepath.Join(currentDir, filename)

	var entries []types.ExportEntry
	for _, entry := range m.state.ChatHistory[1:] {
		if entry.User != "" || entry.Bot != "" || entry.Context != "" {
			entries = append(entries, types.ExportEntry{
				Platform:        entry.Platform,
				ModelName:       entry.Model,
				UserPrompt:      EffectiveUserContent(entry),
				BotResponse:     entry.Bot,
				Timestamp:       entry.Time,
				ReasoningEffort: entry.ReasoningEffort,
			})
		}
	}

	jsonData, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return "", fmt.Errorf("failed to marshal JSON: %v", err)
	}

	err = os.WriteFile(fullPath, jsonData, 0600)
	if err != nil {
		return "", err
	}

	// Track newly created file for smart prioritization
	m.AddRecentlyCreatedFile(fullPath)

	return fullPath, nil
}

// ExportLastResponse saves the last bot response to a text file.
func (m *Manager) ExportLastResponse() (string, error) {
	if len(m.state.ChatHistory) <= 1 {
		return "", fmt.Errorf("no chat history to save")
	}

	lastEntry := m.state.ChatHistory[len(m.state.ChatHistory)-1]
	if lastEntry.Bot == "" {
		return "", fmt.Errorf("no response to save")
	}

	filename := fmt.Sprintf("ch_response_%d.txt", time.Now().Unix())

	currentDir, err := os.Getwd()
	if err != nil {
		return "", err
	}

	fullPath := filepath.Join(currentDir, filename)

	err = os.WriteFile(fullPath, []byte(lastEntry.Bot), 0600)
	if err != nil {
		return "", err
	}

	// Track newly created file for smart prioritization
	m.AddRecentlyCreatedFile(fullPath)

	return fullPath, nil
}

// SaveSessionState saves the current session state to a file with epoch timestamp
func (m *Manager) SaveSessionState() error {
	if m.forkSessionOnSave && m.state.Config.SaveAllSessions {
		if m.sessionSaveFingerprint() == m.forkSessionBaseline {
			return nil
		}

		m.state.SessionFilePath = ""
		m.state.SessionStartTime = 0
		m.forkSessionOnSave = false
		m.forkSessionBaseline = ""
	}

	fullPath, err := m.PrepareSessionFilePath()
	if err != nil {
		return err
	}

	// Marshal to JSON
	jsonData, err := json.MarshalIndent(m.currentSession(), "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal session: %v", err)
	}

	if err := writeSessionFile(fullPath, jsonData, "session file"); err != nil {
		return err
	}
	if m.state.Config.SaveAllSessions {
		if err := writeLatestSessionPointer(filepath.Dir(fullPath), filepath.Base(fullPath)); err != nil {
			return err
		}
	}

	return nil
}

// writeSessionFile publishes a complete file using a private staging file in
// the same directory. It does not coordinate concurrent updates to the target.
func writeSessionFile(path string, data []byte, label string) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".ch-save-*.tmp")
	if err != nil {
		return fmt.Errorf("failed to write %s: %w", label, err)
	}
	published := false
	defer func() {
		if !published {
			_ = os.Remove(file.Name())
		}
	}()

	n, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return fmt.Errorf("failed to write %s: %w", label, writeErr)
	}
	if n != len(data) {
		return fmt.Errorf("failed to write %s: %w", label, io.ErrShortWrite)
	}
	if closeErr != nil {
		return fmt.Errorf("failed to write %s: %w", label, closeErr)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("failed to rename %s: %w", label, err)
	}
	published = true
	return nil
}

// currentSession captures the resumable state shared by automatic saving and raw export.
func (m *Manager) currentSession() types.SessionFile {
	return types.SessionFile{
		Timestamp:               time.Now().Unix(),
		Platform:                m.state.Config.CurrentPlatform,
		Model:                   m.state.Config.CurrentModel,
		BaseURL:                 m.state.Config.CurrentBaseURL,
		ChatHistory:             m.state.ChatHistory,
		Charges:                 m.platformManager.SessionCharges(),
		ReasoningEffort:         m.state.ReasoningEffort,
		ReasoningEffortExplicit: m.state.ReasoningEffortExplicit,
		Compressions:            m.state.Compressions,
		Images:                  m.state.Images,
		ImagesOff:               m.state.ImagesOff,
	}
}

func writeLatestSessionPointer(tmpDir, filename string) error {
	if !isTimestampedSessionFilename(filename) {
		return fmt.Errorf("invalid latest session filename: %s", filename)
	}

	filenames := []string{filename}
	for _, existing := range readLatestSessionPointerFilenames(tmpDir) {
		if existing == filename {
			continue
		}
		filenames = append(filenames, existing)
		if len(filenames) == latestSessionPointerLimit {
			break
		}
	}

	pointerPath := filepath.Join(tmpDir, latestSessionPointerFilename)
	return writeSessionFile(pointerPath, []byte(strings.Join(filenames, "\n")+"\n"), "latest session pointer")
}

func readLatestSessionPointerFilenames(tmpDir string) []string {
	pointerPath := filepath.Join(tmpDir, latestSessionPointerFilename)
	data, err := os.ReadFile(pointerPath) // #nosec G304 -- Latest session pointer path is under Ch's own temp session directory.
	if err != nil {
		return nil
	}

	seen := make(map[string]bool)
	var filenames []string
	for _, line := range strings.Split(string(data), "\n") {
		filename := strings.TrimSpace(line)
		if filename == "" || seen[filename] || !isTimestampedSessionFilename(filename) {
			continue
		}
		seen[filename] = true
		filenames = append(filenames, filename)
		if len(filenames) == latestSessionPointerLimit {
			break
		}
	}
	return filenames
}

func isTimestampedSessionFilename(filename string) bool {
	if filepath.Base(filename) != filename {
		return false
	}
	if !strings.HasPrefix(filename, "ch_session_") || !strings.HasSuffix(filename, ".json") || filename == "ch_session_latest.json" {
		return false
	}
	timestamp := strings.TrimSuffix(strings.TrimPrefix(filename, "ch_session_"), ".json")
	if timestamp == "" {
		return false
	}
	for _, r := range timestamp {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// PrepareSessionFilePath chooses the file used for saving the current session.
func (m *Manager) PrepareSessionFilePath() (string, error) {
	if m.state.SessionFilePath != "" {
		return m.state.SessionFilePath, nil
	}

	tmpDir, err := config.GetTempDir()
	if err != nil {
		return "", fmt.Errorf("failed to get temp directory: %v", err)
	}

	filename := "ch_session_latest.json"
	if m.state.Config.SaveAllSessions {
		if m.state.SessionStartTime == 0 {
			m.state.SessionStartTime = time.Now().Unix()
		}

		for {
			filename = fmt.Sprintf("ch_session_%d.json", m.state.SessionStartTime)
			fullPath := filepath.Join(tmpDir, filename)
			if _, err := os.Stat(fullPath); os.IsNotExist(err) {
				m.state.SessionFilePath = fullPath
				return m.state.SessionFilePath, nil
			} else if err != nil {
				return "", fmt.Errorf("failed to check session file: %v", err)
			}
			m.state.SessionStartTime++
		}
	}

	m.state.SessionFilePath = filepath.Join(tmpDir, filename)
	return m.state.SessionFilePath, nil
}

// ForkSessionOnNextSave makes a restored history continue into a new
// timestamped session after it changes, preserving the loaded source file.
func (m *Manager) ForkSessionOnNextSave() {
	if !m.state.Config.SaveAllSessions {
		return
	}
	m.forkSessionOnSave = true
	m.forkSessionBaseline = m.sessionSaveFingerprint()
}

func (m *Manager) sessionSaveFingerprint() string {
	session := m.currentSession()
	session.Timestamp = 0

	data, err := json.Marshal(session)
	if err != nil {
		return ""
	}
	return string(data)
}

// CurrentSessionFileName returns the display name for the current session file.
func (m *Manager) CurrentSessionFileName() string {
	if m.state.SessionFilePath == "" {
		return ""
	}
	return filepath.Base(m.state.SessionFilePath)
}

// LoadLatestSessionState loads the session state from disk
func (m *Manager) LoadLatestSessionState() (*types.SessionFile, error) {
	tmpDir, err := config.GetTempDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get temp directory: %v", err)
	}

	if m.state.Config.SaveAllSessions {
		if session, ok := loadLatestSessionFromPointer(tmpDir); ok {
			return session, nil
		}

		// Legacy fallback for temp dirs created before the latest-session pointer existed.
		files, err := os.ReadDir(tmpDir)
		if err != nil {
			return nil, fmt.Errorf("failed to read temp directory: %v", err)
		}

		var latestFile string
		var latestTime int64 = 0

		// Find all session files and get the most recent one
		for _, file := range files {
			if file.IsDir() {
				continue
			}
			filename := file.Name()
			// Match both old format and new format
			if strings.HasPrefix(filename, "ch_session_") && strings.HasSuffix(filename, ".json") {
				fullPath := filepath.Join(tmpDir, filename)

				// Read the file to check timestamp
				data, err := os.ReadFile(fullPath) // #nosec G304 -- Session discovery reads files from Ch's own temp session directory.
				if err != nil {
					continue
				}

				var session types.SessionFile
				err = json.Unmarshal(data, &session)
				if err != nil {
					continue
				}

				// Check if this is the most recent session
				if session.Timestamp > latestTime {
					latestTime = session.Timestamp
					latestFile = fullPath
				}
			}
		}

		if latestFile == "" {
			return nil, fmt.Errorf("no session file found")
		}

		session, err := loadSessionFile(latestFile)
		if err != nil {
			return nil, err
		}
		if filename := filepath.Base(latestFile); isTimestampedSessionFilename(filename) {
			_ = writeLatestSessionPointer(tmpDir, filename)
		}
		return session, nil
	} else {
		// Load the single session file
		fullPath := filepath.Join(tmpDir, "ch_session_latest.json")

		// Check if file exists
		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			return nil, fmt.Errorf("no session file found")
		}

		session, err := loadSessionFile(fullPath)
		if err != nil {
			return nil, err
		}
		return session, nil
	}
}

func loadLatestSessionFromPointer(tmpDir string) (*types.SessionFile, bool) {
	for i, filename := range readLatestSessionPointerFilenames(tmpDir) {
		session, err := loadSessionFile(filepath.Join(tmpDir, filename))
		if err == nil {
			if i > 0 {
				_ = writeLatestSessionPointer(tmpDir, filename)
			}
			return session, true
		}
	}
	return nil, false
}

func loadSessionFile(fullPath string) (*types.SessionFile, error) {
	data, err := os.ReadFile(fullPath) // #nosec G304,G703 -- Session path is selected from Ch's own temp session directory after pointer filename validation.
	if err != nil {
		return nil, fmt.Errorf("failed to read session file: %v", err)
	}

	var session types.SessionFile
	err = json.Unmarshal(data, &session)
	if err != nil {
		return nil, fmt.Errorf("failed to parse session file (corrupt): %v", err)
	}

	session.SourceFile = fullPath
	return &session, nil
}

// RestoreSessionState restores the application state from a SessionFile
func (m *Manager) RestoreSessionState(session *types.SessionFile) {
	m.platformManager.RestoreSessionCharges(session)
	m.state.Config.CurrentPlatform = session.Platform
	m.state.Config.CurrentModel = session.Model
	m.state.Config.CurrentBaseURL = session.BaseURL
	m.state.ChatHistory = session.ChatHistory
	m.state.SessionFilePath = session.SourceFile
	m.state.ReasoningEffort = session.ReasoningEffort
	m.state.ReasoningEffortExplicit = session.ReasoningEffortExplicit
	m.state.Compressions = session.Compressions
	m.state.Images = session.Images
	m.state.ImagesOff = session.ImagesOff

	m.rebuildMessages()
}

// rebuildMessages reconstructs the active Messages slice from the full
// ChatHistory and the newest valid compression record. When a compression
// is active, Messages starts with the system prompt, then a single user
// message containing the summary, then every turn after the compression's
// through_index. When no compression is active, Messages is rebuilt from
// the full ChatHistory exactly as before.
func (m *Manager) rebuildMessages() {
	m.pruneImages()
	m.state.Messages = []types.ChatMessage{
		{Role: "system", Content: m.state.Config.SystemPrompt},
	}

	startIndex := 1 // skip system prompt entry

	active := m.activeCompression()
	if active != nil {
		var imageIDs []string
		for _, entry := range m.state.ChatHistory[:active.ThroughIndex+1] {
			imageIDs = append(imageIDs, entry.ImageIDs...)
		}
		m.state.Messages = append(m.state.Messages, types.ChatMessage{
			Role:     "user",
			Content:  fmt.Sprintf("Compressed conversation summary:\n\n%s", active.Summary),
			ImageIDs: imageIDs,
		})
		startIndex = active.ThroughIndex + 1
	}

	for i := startIndex; i < len(m.state.ChatHistory); i++ {
		entry := m.state.ChatHistory[i]
		if entry.User != "" || entry.Context != "" || len(entry.ImageIDs) != 0 {
			m.state.Messages = append(m.state.Messages, types.ChatMessage{Role: "user", Content: EffectiveUserContent(entry), ImageIDs: entry.ImageIDs})
		}
		if entry.Bot != "" {
			m.state.Messages = append(m.state.Messages, types.ChatMessage{Role: "assistant", Content: entry.Bot})
		}
	}
}

// activeCompression returns the newest compression record whose
// through_index is still within the current ChatHistory bounds, or nil
// if there are no valid compressions. This handles backtrack pruning:
// if the history was truncated below a compression's through_index,
// that compression is no longer active and an older one (or none) is
// used instead.
func (m *Manager) activeCompression() *types.CompressionRecord {
	if len(m.state.Compressions) == 0 {
		return nil
	}
	for i := len(m.state.Compressions) - 1; i >= 0; i-- {
		c := &m.state.Compressions[i]
		if c.ThroughIndex >= 0 && c.ThroughIndex < len(m.state.ChatHistory) {
			return c
		}
	}
	return nil
}

// CompressHistory compresses the active conversation into a summary
// using the current model. The full ChatHistory is never mutated; instead
// a new CompressionRecord is appended and Messages is rebuilt to contain
// only the summary (plus any future turns). This reduces token usage for
// subsequent provider requests while preserving the full transcript for
// exports, search, and session files.
//
// Robustness: if the summarization request fails, is cancelled, or returns
// an empty response, no state is mutated. The summary is only appended
// after a successful response, and Messages is only rebuilt after the
// append. A crash at any point leaves the on-disk session unchanged
// (the atomic save in SaveSessionState handles the write side).
func (m *Manager) CompressHistory(terminal *ui.Terminal) error {
	// A single loaded file or codedump can be millions of tokens in one
	// turn, so turn count is not a useful gate. The token threshold
	// (compress_min_tokens, default 4000) is the sole gatekeeper: if the
	// active context is large enough to benefit from compression, !z fires.
	//
	// The token check is intentionally before the platform-manager check
	// so a low-token conversation is rejected without requiring a
	// platform manager to be wired.
	tokenCount, err := m.countActiveTokens()
	if err != nil {
		return fmt.Errorf("error counting tokens: %v", err)
	}
	minTokens := m.state.Config.CompressMinTokens
	if minTokens <= 0 {
		minTokens = 4000
	}
	if tokenCount < minTokens {
		return fmt.Errorf("compression skipped: only %d tokens, minimum is %d", tokenCount, minTokens)
	}

	if m.platformManager == nil {
		return fmt.Errorf("platform manager not initialized")
	}

	// Build a transcript from the active Messages (which already includes
	// any previous compression summary plus recent turns). This lets
	// multiple compressions compose naturally.
	transcript := m.buildCompressionTranscript()

	// Determine max chunk size in chars. Use the model's context window
	// from Models.dev metadata if available, otherwise fall back to a
	// conservative default.
	maxChunkChars := m.resolveMaxChunkChars()

	// Wire streaming flags so the global SIGINT handler treats Ctrl+C
	// as a request cancellation rather than exiting the program.
	m.state.IsStreaming = true
	m.state.StreamingCancel = func() {}

	defer func() {
		m.state.IsStreaming = false
		m.state.StreamingCancel = nil
	}()

	// Summarize the transcript, using map-reduce for oversized inputs.
	// The summarization adapts to the model's context window: if a
	// request fails with a context-length error, it retries with
	// progressively smaller chunks (up to compressMaxRetries times).
	summary, err := m.summarizeWithRetry(transcript, maxChunkChars, terminal)
	if err != nil {
		return fmt.Errorf("compression failed: %v", err)
	}

	if summary == "" {
		return fmt.Errorf("compression failed: empty summary")
	}

	// Print the summary with a colored header so the user sees what was
	// captured.
	throughIndex := len(m.state.ChatHistory) - 1
	fmt.Printf("\033[93mcompressed summary (through turn %d):\033[0m\n", throughIndex)
	fmt.Printf("\033[93m%s\033[0m\n", summary)

	// Append the compression record. This is the commit point: after this
	// append, rebuildMessages will use the new summary.
	m.state.Compressions = append(m.state.Compressions, types.CompressionRecord{
		Time:         time.Now().Unix(),
		ThroughIndex: throughIndex,
		Summary:      summary,
		Platform:     m.state.Config.CurrentPlatform,
		Model:        m.state.Config.CurrentModel,
	})

	// Rebuild Messages from the newest compression.
	m.rebuildMessages()

	return nil
}

// resolveMaxChunkChars determines the maximum chunk size (in characters)
// for map-reduce compression. It uses the model's context window from
// Models.dev metadata when available (40% of context, converted to chars
// at ~4 chars/token), falling back to a conservative default that is
// safe for any model with a 32K+ context window.
func (m *Manager) resolveMaxChunkChars() int {
	if m.state.Config == nil {
		return compressDefaultMaxChars
	}
	ctxWindow := platform.ResolveContextWindow(
		m.state.Config.CurrentPlatform,
		m.state.Config.CurrentModel,
		m.state.Config,
	)
	if ctxWindow <= 0 {
		return compressDefaultMaxChars
	}
	maxChars := int(float64(ctxWindow) * compressCharPerToken * compressContextFraction)
	if maxChars < 1000 {
		return 1000 // floor: never use absurdly tiny chunks
	}
	return maxChars
}

// summarizeWithRetry wraps summarizeTranscript with an adaptive retry
// mechanism. If the initial attempt fails with a context-length-type
// error (detected via looksLikeContextLengthError), it halves the chunk
// size and retries, up to compressMaxRetries times. The minimum chunk
// size is compressMinChunkChars; below that, further retries would
// produce absurdly tiny requests and the original error is returned.
//
// This safeguard handles the case where no Models.dev metadata is
// available and the fallback chunk size (compressDefaultMaxChars,
// ~20K tokens) is too large for the model's actual context window.
// It also covers edge cases where metadata exists but the provider
// enforces a tighter limit than advertised.
func (m *Manager) summarizeWithRetry(transcript string, maxChunkChars int, terminal *ui.Terminal) (string, error) {
	currentMax := maxChunkChars
	var lastErr error

	for attempt := 0; attempt <= compressMaxRetries; attempt++ {
		summary, err := m.summarizeTranscript(transcript, currentMax, terminal)
		if err == nil {
			return summary, nil
		}
		lastErr = err

		// Only retry if the error looks like a context-length issue.
		if !looksLikeContextLengthError(err) {
			return "", err
		}

		// Halve the chunk size for the next attempt.
		currentMax = currentMax / 2
		if currentMax < compressMinChunkChars {
			// Can't go smaller; return the last error.
			break
		}

		// Print a notice so the user knows what's happening.
		if attempt == 0 {
			fmt.Printf("\033[93mcompression: retrying with smaller chunks...\033[0m\n")
		}
	}

	return "", fmt.Errorf("compression failed after %d retries (last error: %v)", compressMaxRetries, lastErr)
}

// summarizeTranscript summarizes the transcript text. If it fits in a
// single request (under maxChunkChars), it sends one request. If it is
// too large, it splits the transcript into chunks, summarizes each chunk
// in parallel (up to compressParallelism concurrent requests), then
// combines the partial summaries into one final summary.
//
// Robustness: if any chunk or the combine request fails or is cancelled,
// the entire operation aborts and returns an error without mutating any
// state. A shared parent cancellation function is wired to
// m.state.StreamingCancel so Ctrl+C cancels all in-flight chunk requests
// at once. Each chunk goroutine uses its own local streaming flags to
// avoid racing on m.state's shared fields.
func (m *Manager) summarizeTranscript(transcript string, maxChunkChars int, terminal *ui.Terminal) (string, error) {
	if len(transcript) <= maxChunkChars {
		return m.summarizeOnce(transcript, compressPrompt)
	}

	chunks := m.splitTranscript(transcript, maxChunkChars)

	// Print chunk count so the user knows what to expect for large
	// conversations.
	if len(chunks) > 1 {
		fmt.Printf("\033[93mcompressing: %d chunks, %d parallel\033[0m\n", len(chunks), compressParallelism)
	}

	// Parallel map phase: summarize chunks with a fixed worker pool. A shared
	// parent context lets Ctrl+C (via m.state.StreamingCancel) cancel active
	// requests and prevents queued chunks from starting afterward.
	type chunkResult struct {
		index   int
		summary string
		err     error
	}
	type chunkJob struct {
		index int
		text  string
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.state.IsStreaming = true
	m.state.StreamingCancel = cancel

	results := make([]chunkResult, len(chunks))
	jobs := make(chan chunkJob)
	var wg sync.WaitGroup
	var resultsMu sync.Mutex
	var firstErr error
	var firstErrOnce sync.Once

	// Progress tracking: print completed/total as each chunk finishes.
	var completed atomic.Int64
	total := int64(len(chunks))
	var printMu sync.Mutex
	recordErr := func(err error) {
		firstErrOnce.Do(func() {
			firstErr = err
			cancel()
		})
	}

	workerCount := compressParallelism
	if len(chunks) < workerCount {
		workerCount = len(chunks)
	}
	for worker := 0; worker < workerCount; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case job, ok := <-jobs:
					if !ok {
						return
					}
					requestMessages := []types.ChatMessage{
						{Role: "system", Content: compressChunkPrompt},
						{Role: "user", Content: job.text},
					}

					response, err := m.platformManager.SendSilentChatRequestWithContext(
						ctx,
						requestMessages,
						m.state.Config.CurrentModel,
					)

					done := completed.Add(1)
					if total > 1 {
						printMu.Lock()
						fmt.Printf("\r\033[K\033[93mcompressing: %d/%d\033[0m", done, total)
						if done == total {
							fmt.Println()
						}
						printMu.Unlock()
					}

					if err != nil {
						wrapped := fmt.Errorf("chunk %d/%d failed: %v", job.index+1, len(chunks), err)
						resultsMu.Lock()
						results[job.index] = chunkResult{index: job.index, err: wrapped}
						resultsMu.Unlock()
						recordErr(wrapped)
						return
					}
					summary := strings.TrimSpace(response)
					if summary == "" {
						wrapped := fmt.Errorf("chunk %d/%d returned empty summary", job.index+1, len(chunks))
						resultsMu.Lock()
						results[job.index] = chunkResult{index: job.index, err: wrapped}
						resultsMu.Unlock()
						recordErr(wrapped)
						return
					}
					resultsMu.Lock()
					results[job.index] = chunkResult{index: job.index, summary: summary}
					resultsMu.Unlock()
				}
			}
		}()
	}

feedDone:
	for i, chunk := range chunks {
		select {
		case <-ctx.Done():
			break feedDone
		case jobs <- chunkJob{index: i, text: chunk}:
		}
	}
	close(jobs)
	wg.Wait()
	if total > 1 && completed.Load() < total {
		printMu.Lock()
		fmt.Println()
		printMu.Unlock()
	}
	if firstErr != nil {
		return "", firstErr
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("request was interrupted")
	}

	// Collect results in order; abort on first error.
	var partials []string
	for _, r := range results {
		if r.err != nil {
			return "", r.err
		}
		partials = append(partials, r.summary)
	}

	// Reduce: combine partial summaries. The combined text of all
	// partials should be much smaller than the original, so it almost
	// always fits in one request. If it somehow still exceeds the chunk
	// limit (extremely unlikely), recursively reduce again.
	combined := strings.Join(partials, "\n\n")
	return m.summarizeTranscript(combined, maxChunkChars, terminal)
}

// summarizeOnce sends a single silent summarization request with the
// given system prompt and user content. It manages the streaming flags
// so Ctrl+C is treated as cancellation. Returns the trimmed summary
// or an error.
func (m *Manager) summarizeOnce(content, systemPrompt string) (string, error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Re-arm streaming flags so the global SIGINT handler treats Ctrl+C as a
	// request cancellation rather than exiting the program.
	m.state.IsStreaming = true
	m.state.StreamingCancel = cancel
	defer func() {
		m.state.IsStreaming = false
		m.state.StreamingCancel = nil
	}()

	requestMessages := []types.ChatMessage{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: content},
	}

	response, err := m.platformManager.SendSilentChatRequestWithContext(
		ctx,
		requestMessages,
		m.state.Config.CurrentModel,
	)

	if err != nil {
		return "", err
	}

	return strings.TrimSpace(response), nil
}

// splitTranscript divides the transcript into chunks of at most
// maxChunkChars. It splits on paragraph boundaries (double newlines)
// when possible to avoid cutting mid-turn. If a single paragraph exceeds
// the chunk limit, it falls back to a hard character split.
func (m *Manager) splitTranscript(transcript string, maxChunkChars int) []string {
	if maxChunkChars <= 0 {
		return []string{transcript}
	}

	paragraphs := strings.Split(transcript, "\n\n")

	var chunks []string
	var current strings.Builder

	for _, para := range paragraphs {
		// If adding this paragraph would exceed the limit and we already
		// have content, flush the current chunk.
		if current.Len() > 0 && current.Len()+len(para)+2 > maxChunkChars {
			chunks = append(chunks, current.String())
			current.Reset()
		}

		// If the paragraph itself exceeds the limit, hard-split it.
		if len(para) > maxChunkChars {
			if current.Len() > 0 {
				chunks = append(chunks, current.String())
				current.Reset()
			}
			for start := 0; start < len(para); start += maxChunkChars {
				end := start + maxChunkChars
				if end > len(para) {
					end = len(para)
				}
				chunks = append(chunks, para[start:end])
			}
			continue
		}

		if current.Len() > 0 {
			current.WriteString("\n\n")
		}
		current.WriteString(para)
	}

	if current.Len() > 0 {
		chunks = append(chunks, current.String())
	}

	// Edge case: empty transcript or no chunks produced.
	if len(chunks) == 0 {
		return []string{transcript}
	}

	return chunks
}

// buildCompressionTranscript renders the active Messages as plain text
// for the summarization request. It skips the system prompt and labels
// each role. When a previous compression is active, the transcript
// includes that summary as a user turn, so the new summary can build on
// it.
func (m *Manager) buildCompressionTranscript() string {
	var b strings.Builder
	for _, msg := range m.state.Messages {
		if msg.Role == "system" {
			continue
		}
		role := "USER"
		if msg.Role == "assistant" {
			role = "ASSISTANT"
		}
		b.WriteString(role + ": " + msg.Content + "\n\n")
		if len(msg.ImageIDs) != 0 {
			b.WriteString("[Original images are retained separately. Their visual contents are not included in this text transcript.]\n\n")
		}
	}
	return b.String()
}

// countActiveTokens estimates the token count of the active Messages
// using the cl100k_base tokenizer, matching the approach used in
// handleShowState.
func (m *Manager) countActiveTokens() (int, error) {
	var totalContent string
	for _, msg := range m.state.Messages {
		totalContent += msg.Content + " "
	}
	enc, err := tokenizer.Get(tokenizer.Cl100kBase)
	if err != nil {
		return 0, err
	}
	return enc.Count(totalContent)
}

// LoadCustomHistoryFile loads a session from a custom history file path
func (m *Manager) LoadCustomHistoryFile(filePath string) (*types.SessionFile, error) {
	// Check if file exists
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		return nil, fmt.Errorf("history file does not exist: %s", filePath)
	}

	// Read the file
	data, err := os.ReadFile(filePath) // #nosec G304 -- Loading an explicitly provided session history file is intentional CLI behavior.
	if err != nil {
		return nil, fmt.Errorf("failed to read history file: %v", err)
	}

	// Unmarshal the JSON
	var session types.SessionFile
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, fmt.Errorf("failed to parse history file: %v", err)
	}

	session.SourceFile = filePath
	return &session, nil
}

// SearchSessions searches through all saved sessions using fzf
func (m *Manager) SearchSessions(terminal *ui.Terminal, args []string) (*types.SessionFile, error) {
	if !m.state.Config.SaveAllSessions {
		return nil, fmt.Errorf("session search requires save_all_sessions to be enabled in config")
	}

	var exact bool
	var minTime, maxTime int64
	var targetFile string

	// Parse arguments
	for _, arg := range args {
		if arg == "exact" {
			exact = true
			continue
		}

		if strings.HasSuffix(arg, ".json") {
			targetFile = arg
			continue
		}

		// Relative time (e.g., 1d, 1w, 1m, 1y)
		reRel := regexp.MustCompile(`^(\d+)([dwmy])$`)
		if matches := reRel.FindStringSubmatch(arg); matches != nil {
			val, _ := strconv.ParseInt(matches[1], 10, 64)
			unit := matches[2]
			var duration int64
			switch unit {
			case "d":
				duration = val * 24 * 3600
			case "w":
				duration = val * 7 * 24 * 3600
			case "m":
				duration = val * 30 * 24 * 3600
			case "y":
				duration = val * 365 * 24 * 3600
			}
			minTime = time.Now().Unix() - duration
			continue
		}

		// Range (e.g., 1776500000-1776542796)
		reRange := regexp.MustCompile(`^(\d+)-(\d+)$`)
		if matches := reRange.FindStringSubmatch(arg); matches != nil {
			minTime, _ = strconv.ParseInt(matches[1], 10, 64)
			maxTime, _ = strconv.ParseInt(matches[2], 10, 64)
			continue
		}

		// Single epoch (start point)
		reEpoch := regexp.MustCompile(`^(\d+)$`)
		if matches := reEpoch.FindStringSubmatch(arg); matches != nil {
			minTime, _ = strconv.ParseInt(matches[1], 10, 64)
			continue
		}
	}

	tmpDir, err := config.GetTempDir()
	if err != nil {
		return nil, fmt.Errorf("failed to get temp directory: %v", err)
	}

	// Handle direct file load if specified
	if targetFile != "" {
		// Check if it's a full path or just a filename
		fullPath := targetFile
		if !filepath.IsAbs(targetFile) && !strings.Contains(targetFile, string(filepath.Separator)) {
			fullPath = filepath.Join(tmpDir, targetFile)
		}
		return m.LoadCustomHistoryFile(fullPath)
	}

	// Find all session files
	pattern := filepath.Join(tmpDir, "ch_session_*.json")
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return nil, fmt.Errorf("no sessions found")
	}

	// Build list of all entries from all sessions (parallel reads)
	type SessionEntry struct {
		FilePath  string
		Preview   string
		Timestamp int64
	}

	type sessionResult struct {
		entries []SessionEntry
	}

	results := make([]sessionResult, len(matches))
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(1, runtime.NumCPU()/2))

	for idx, sessionPath := range matches {
		wg.Add(1)
		go func(i int, path string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			data, err := os.ReadFile(path) // #nosec G304 -- History search reads session files discovered under Ch's own temp directory.
			if err != nil {
				return
			}

			var session types.SessionFile
			if err := json.Unmarshal(data, &session); err != nil {
				return
			}

			if minTime > 0 && session.Timestamp < minTime {
				return
			}
			if maxTime > 0 && session.Timestamp > maxTime {
				return
			}

			var local []SessionEntry
			for j, entry := range session.ChatHistory {
				if j == 0 {
					continue // skip system prompt
				}

				if entry.User != "" {
					local = append(local, SessionEntry{
						FilePath:  path,
						Preview:   formatSessionSearchPreview(path, entry.Time, "user", entry.User),
						Timestamp: entry.Time,
					})
				}

				if entry.Bot != "" {
					local = append(local, SessionEntry{
						FilePath:  path,
						Preview:   formatSessionSearchPreview(path, entry.Time, "bot", entry.Bot),
						Timestamp: entry.Time,
					})
				}
			}
			results[i] = sessionResult{entries: local}
		}(idx, sessionPath)
	}
	wg.Wait()

	var entries []SessionEntry
	for _, r := range results {
		entries = append(entries, r.entries...)
	}

	if len(entries) == 0 {
		return nil, fmt.Errorf("no session entries found matching criteria")
	}

	// Sort entries by timestamp (latest to oldest)
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Timestamp > entries[j].Timestamp
	})

	// Build fzf input
	var fzfInput strings.Builder
	for _, entry := range entries {
		fzfInput.WriteString(entry.Preview + "\n")
	}

	// Prepare fzf arguments
	fzfArgs := []string{
		"--reverse",
		"--height=40%",
		"--border",
		"--prompt=select session: ",
	}

	if exact {
		fzfArgs = append(fzfArgs, "--exact")
	}

	// Run fzf
	fzfCmd := exec.Command("fzf", fzfArgs...)
	fzfCmd.Stdin = strings.NewReader(fzfInput.String())
	fzfCmd.Stderr = os.Stderr

	fzfOutput, err := fzfCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("selection cancelled")
	}

	selectedLine := strings.TrimSpace(string(fzfOutput))
	if selectedLine == "" {
		return nil, fmt.Errorf("no selection made")
	}

	// Find the session file for the selected entry
	var selectedFilePath string
	for _, entry := range entries {
		if entry.Preview == selectedLine {
			selectedFilePath = entry.FilePath
			break
		}
	}

	if selectedFilePath == "" {
		return nil, fmt.Errorf("failed to find selected session")
	}

	// Load the selected session
	data, err := os.ReadFile(selectedFilePath) // #nosec G304 -- User-selected session file is loaded intentionally.
	if err != nil {
		return nil, fmt.Errorf("failed to read session file: %v", err)
	}

	var session types.SessionFile
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, fmt.Errorf("failed to parse session file: %v", err)
	}

	session.SourceFile = selectedFilePath
	return &session, nil
}

func formatSessionSearchPreview(filePath string, timestamp int64, role string, content string) string {
	preview := strings.ReplaceAll(content, "\n", " ")
	if len(preview) > 80 {
		preview = preview[:80] + "..."
	}
	timestampText := time.Unix(timestamp, 0).UTC().Format("2006-01-02 15:04:05 UTC")
	return fmt.Sprintf("%s %s: %s", timestampText, role, preview)
}

// BacktrackHistory allows the user to select a previous message to revert to.
// It returns the number of messages that were backtracked.
func (m *Manager) BacktrackHistory(terminal *ui.Terminal) (int, error) {
	if len(m.state.ChatHistory) <= 1 {
		return 0, fmt.Errorf("no history to backtrack")
	}

	var items []string
	for i, entry := range m.state.ChatHistory {
		if i == 0 {
			continue // Skip system prompt
		}
		preview := strings.Split(entry.User, "\n")[0]
		if len(preview) > 80 {
			preview = preview[:80] + "..."
		}
		items = append(items, fmt.Sprintf("%d: %s - %s", i, time.Unix(entry.Time, 0).Format("2006-01-02 15:04:05"), preview))
	}

	// Reverse items to show most recent first
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}

	selected, err := terminal.FzfSelect(items, "backtrack to: ")
	if err != nil {
		return 0, fmt.Errorf("fzf selection failed: %v", err)
	}

	if selected == "" {
		return 0, nil // User cancelled selection
	}

	parts := strings.Split(selected, ":")
	if len(parts) < 1 {
		return 0, fmt.Errorf("invalid selection format")
	}

	index := 0
	_, err = fmt.Sscanf(parts[0], "%d", &index)
	if err != nil {
		return 0, fmt.Errorf("could not parse index: %v", err)
	}

	if index <= 0 || index >= len(m.state.ChatHistory) {
		return 0, fmt.Errorf("invalid index selected")
	}

	originalHistoryCount := len(m.state.ChatHistory)
	m.state.ChatHistory = m.state.ChatHistory[:index+1]
	backtrackedCount := originalHistoryCount - len(m.state.ChatHistory)

	// Drop compression records whose through_index is now beyond the
	// truncated history. This prevents a compression from referencing
	// turns that no longer exist.
	m.pruneCompressions(len(m.state.ChatHistory))

	m.rebuildMessages()

	return backtrackedCount, nil
}

// pruneCompressions removes compression records whose through_index is
// >= historyLen, since those turns no longer exist after a backtrack.
func (m *Manager) pruneCompressions(historyLen int) {
	if len(m.state.Compressions) == 0 {
		return
	}
	var kept []types.CompressionRecord
	for _, c := range m.state.Compressions {
		if c.ThroughIndex >= 0 && c.ThroughIndex < historyLen {
			kept = append(kept, c)
		}
	}
	m.state.Compressions = kept
}

// HandleTerminalInput handles terminal input mode
func (m *Manager) HandleTerminalInput() (string, error) {
	tmpDir, err := config.GetTempDir()
	if err != nil {
		return "", fmt.Errorf("failed to get temp directory: %v", err)
	}

	tmpFile, err := os.CreateTemp(tmpDir, "ch-*.txt")
	if err != nil {
		return "", fmt.Errorf("error creating temp file: %v", err)
	}
	tmpFilePath := tmpFile.Name()
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("error closing temp file: %v", err)
	}

	defer os.Remove(tmpFilePath)

	// Try to run the editor with automatic fallback
	err = ui.RunEditorWithFallback(m.state.Config, tmpFilePath)
	if err != nil {
		return "", fmt.Errorf("error running editor: %v", err)
	}

	content, err := os.ReadFile(tmpFilePath) // #nosec G304 -- Temp editor file was created by this process.
	if err != nil {
		return "", fmt.Errorf("error reading temp file: %v", err)
	}

	input := strings.TrimSpace(string(content))
	if input == "" {
		return "", fmt.Errorf("no input provided")
	}

	return input, nil
}

// GetMessages returns the current messages
func (m *Manager) GetMessages() []types.ChatMessage {
	return m.resolveMessageImages()
}

// GetChatHistory returns the current chat history
func (m *Manager) GetChatHistory() []types.ChatHistory {
	return m.state.ChatHistory
}

// GetCurrentModel returns the current model
func (m *Manager) GetCurrentModel() string {
	return m.state.Config.CurrentModel
}

// SetCurrentModel sets the current model
func (m *Manager) SetCurrentModel(model string) {
	m.state.Config.CurrentModel = model
}

// GetCurrentPlatform returns the current platform
func (m *Manager) GetCurrentPlatform() string {
	return m.state.Config.CurrentPlatform
}

// SetCurrentPlatform sets the current platform
func (m *Manager) SetCurrentPlatform(platform string) {
	m.state.Config.CurrentPlatform = platform
}

// ExportCodeBlocks extracts and saves all code blocks from the last bot response
func (m *Manager) ExportCodeBlocks(terminal *ui.Terminal) ([]string, error) {
	if len(m.state.ChatHistory) <= 1 {
		return nil, fmt.Errorf("no chat history available")
	}

	lastEntry := m.state.ChatHistory[len(m.state.ChatHistory)-1]
	if lastEntry.Bot == "" {
		return nil, fmt.Errorf("no bot response to export from")
	}

	// Regex to find markdown code blocks with optional language specification
	codeBlockRegex := regexp.MustCompile("(?s)```([a-zA-Z0-9+#\\-\\.]*)\\s*?\\n(.*?)\\n?```")
	matches := codeBlockRegex.FindAllStringSubmatch(lastEntry.Bot, -1)

	if len(matches) == 0 {
		return nil, fmt.Errorf("no code blocks found in the last response")
	}

	var filePaths []string
	currentDir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("failed to get current directory: %v", err)
	}

	for i, match := range matches {
		code := match[2]
		language := match[1]
		if language == "" {
			language = "text"
		}
		priorityExt := m.getLanguageExtension(language)

		// Generate AI-suggested names and deterministic hash-based options.
		aiNames := m.generateAIFilenameOptions(code, terminal)
		suggestedFilenames := m.generateFilenameOptions(code)

		prompt := fmt.Sprintf("file %d/%d: ", i+1, len(matches))
		selected, serr := m.selectExportFilename(terminal, aiNames, suggestedFilenames, priorityExt, prompt)
		if serr != nil {
			// Empty selection skips this file; real errors abort.
			if strings.Contains(serr.Error(), "export cancelled") {
				continue
			}
			return filePaths, serr
		}

		filename := selected

		fullPath := filepath.Join(currentDir, filename)

		// Write code to file
		err = os.WriteFile(fullPath, []byte(code), 0600)
		if err != nil {
			return filePaths, fmt.Errorf("failed to write file %s: %v", filename, err)
		}

		// Track newly created file for smart prioritization
		m.AddRecentlyCreatedFile(fullPath)

		filePaths = append(filePaths, fullPath)
	}

	return filePaths, nil
}

// ExportChatInteractive offers text/code exports and a resumable raw session export.
func (m *Manager) ExportChatInteractive(terminal *ui.Terminal, targetFile string) (string, error) {
	if len(m.state.ChatHistory) <= 1 {
		return "", fmt.Errorf("no chat history to export")
	}

	// Ask for edit mode
	editMode, err := terminal.FzfSelect([]string{"turn export", "block export", "manual export", "raw export"}, "select export mode: ")
	if err != nil {
		return "", fmt.Errorf("selection cancelled or failed: %v", err)
	}

	if editMode == "turn export" {
		return m.ExportChatTurn(terminal, targetFile)
	}

	if editMode == "block export" {
		return m.ExportChatBlock(terminal, targetFile)
	}

	if editMode == "raw export" {
		filePath, err := m.ExportChatRaw(targetFile)
		if err != nil {
			return "", err
		}
		if m.state.Config.IsPipedOutput {
			return filePath, nil
		}
		terminal.PrintInfo(fmt.Sprintf("exported to %s", filePath))
		return "", nil
	}

	if editMode == "" {
		return "", nil // User cancelled
	}

	// Prepare chat entries for fzf selection (newest to oldest)
	var items []string
	var chatEntries []types.ChatHistory

	// Iterate in reverse order (newest to oldest)
	for i := len(m.state.ChatHistory) - 1; i >= 1; i-- {
		entry := m.state.ChatHistory[i]

		if entry.User != "" || entry.Bot != "" || entry.Context != "" {
			// Create preview for fzf
			userPreview := strings.Split(entry.User, "\n")[0]
			if len(userPreview) > 60 {
				userPreview = userPreview[:60] + "..."
			}

			timestamp := time.Unix(entry.Time, 0).Format("2006-01-02 15:04:05")
			items = append(items, fmt.Sprintf("%d: %s - %s", i, timestamp, userPreview))
			chatEntries = append(chatEntries, entry)
		}
	}

	if len(items) == 0 {
		return "", fmt.Errorf("no chat entries to export")
	}

	// Add >all option at the top of the list
	fzfOptions := append([]string{">all"}, items...)

	// Use fzf for selection
	selectedItems, err := terminal.FzfMultiSelect(fzfOptions, "export entries (tab=multi): ")
	if err != nil {
		return "", fmt.Errorf("selection cancelled or failed: %v", err)
	}

	if len(selectedItems) == 0 {
		return "", fmt.Errorf("no entries selected")
	}

	var selectedEntries []types.ChatHistory
	allSelected := ui.ContainsAllOption(selectedItems)

	if allSelected {
		// Select all entries in chronological order (oldest to newest)
		for i := len(chatEntries) - 1; i >= 0; i-- {
			selectedEntries = append(selectedEntries, chatEntries[i])
		}
	} else {
		// Extract selected chat entries
		for _, selectedItem := range selectedItems {
			// Parse the index from the selected item
			parts := strings.Split(selectedItem, ":")
			if len(parts) < 1 {
				continue
			}

			var index int
			_, err := fmt.Sscanf(parts[0], "%d", &index)
			if err != nil {
				continue
			}

			// Find the matching entry
			for i, entry := range m.state.ChatHistory {
				if i == index {
					selectedEntries = append(selectedEntries, entry)
					break
				}
			}
		}
	}

	if len(selectedEntries) == 0 {
		return "", fmt.Errorf("no valid entries found")
	}

	// Build content for editing
	var contentBuilder strings.Builder
	for i, entry := range selectedEntries {
		if i > 0 {
			contentBuilder.WriteString("\n\n" + strings.Repeat("=", 50) + "\n\n")
		}

		timestamp := time.Unix(entry.Time, 0).Format("2006-01-02 15:04:05")
		header := fmt.Sprintf("Entry %d - %s - %s/%s", i+1, timestamp, entry.Platform, entry.Model)
		if entry.ReasoningEffort != "" {
			header += fmt.Sprintf(" [effort: %s]", entry.ReasoningEffort)
		}
		contentBuilder.WriteString(header + "\n\n")

		if entry.User != "" || entry.Context != "" {
			contentBuilder.WriteString("USER:\n")
			contentBuilder.WriteString(EffectiveUserContent(entry))

			contentBuilder.WriteString("\n\n")
		}

		if entry.Bot != "" {
			contentBuilder.WriteString("ASSISTANT:\n")
			contentBuilder.WriteString(entry.Bot)
			contentBuilder.WriteString("\n")
		}
	}

	// Open in text editor for modification (add trailing newline for easier editing)
	editedContent, err := m.openInEditor(contentBuilder.String() + "\n")
	if err != nil {
		return "", fmt.Errorf("error opening editor: %v", err)
	}

	if strings.TrimSpace(editedContent) == "" {
		return "", fmt.Errorf("no content to save")
	}

	var filename string
	if targetFile != "" {
		// Use the provided target file directly
		filename = targetFile
	} else {
		// Generate AI-suggested names and deterministic hash-based options.
		aiNames := m.generateAIFilenameOptions(editedContent, terminal)
		newFileOptions := m.generateFilenameOptions(editedContent)

		selected, serr := m.selectExportFilename(terminal, aiNames, newFileOptions, ".txt", "save to file (>custom=new): ")
		if serr != nil {
			return "", serr
		}
		filename = selected
	}

	// Save to file
	currentDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get current directory: %v", err)
	}

	fullPath := filepath.Join(currentDir, filename)
	err = os.WriteFile(fullPath, []byte(editedContent), 0600)
	if err != nil {
		return "", fmt.Errorf("failed to write file: %v", err)
	}

	// Track newly created file for smart prioritization
	m.AddRecentlyCreatedFile(fullPath)

	terminal.PrintInfo(fmt.Sprintf("exported to %s", filename))

	return "", nil
}

// ExportChatRaw writes the current session JSON to cwd without changing automatic
// saving, the active session path, or a restored session's pending fork.
func (m *Manager) ExportChatRaw(targetFile string) (string, error) {
	if len(m.state.ChatHistory) <= 1 {
		return "", fmt.Errorf("no chat history to export")
	}

	filename := targetFile
	if filename == "" {
		filename = m.CurrentSessionFileName()
		if filename == "" {
			started := m.state.SessionStartTime
			if started == 0 {
				started = time.Now().Unix()
			}
			filename = fmt.Sprintf("ch_session_%d.json", started)
		}
	}
	filename, err := SanitizeCustomFilename(filename)
	if err != nil {
		return "", err
	}

	currentDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get current directory: %w", err)
	}
	fullPath := filepath.Join(currentDir, filename)
	if m.state.SessionFilePath != "" {
		sourcePath, err := filepath.Abs(m.state.SessionFilePath)
		if err != nil {
			return "", err
		}
		sourceInfo, sourceErr := os.Stat(sourcePath)
		targetInfo, targetErr := os.Stat(fullPath)
		if sourcePath == fullPath || (sourceErr == nil && targetErr == nil && os.SameFile(sourceInfo, targetInfo)) {
			return "", fmt.Errorf("raw export would overwrite the active session file; provide a different filename")
		}
	}

	jsonData, err := json.MarshalIndent(m.currentSession(), "", "  ")
	if err != nil {
		return "", fmt.Errorf("failed to marshal session: %w", err)
	}
	if err := os.WriteFile(fullPath, jsonData, 0600); err != nil {
		return "", fmt.Errorf("failed to write raw export: %w", err)
	}
	m.AddRecentlyCreatedFile(fullPath)
	return fullPath, nil
}

// ExportChatBlock allows user to extract and save code blocks from chat history
func (m *Manager) ExportChatBlock(terminal *ui.Terminal, targetFile string) (string, error) {
	// Step 1: Create list of chat entries for fzf selection (same format as manual mode)
	var items []string
	var chatEntries []types.ChatHistory

	// Iterate in reverse order (newest to oldest)
	for i := len(m.state.ChatHistory) - 1; i >= 1; i-- {
		entry := m.state.ChatHistory[i]
		if entry.User != "" || entry.Bot != "" || entry.Context != "" {
			// Create preview for fzf
			userPreview := strings.Split(entry.User, "\n")[0]
			if len(userPreview) > 60 {
				userPreview = userPreview[:60] + "..."
			}

			timestamp := time.Unix(entry.Time, 0).Format("2006-01-02 15:04:05")
			items = append(items, fmt.Sprintf("%d: %s - %s", i, timestamp, userPreview))
			chatEntries = append(chatEntries, entry)
		}
	}

	if len(items) == 0 {
		return "", fmt.Errorf("no chat entries to export")
	}

	// Add >all option at the top of the list
	fzfOptions := append([]string{">all"}, items...)

	// Step 2: Select chat entries with fzf
	selectedItems, err := terminal.FzfMultiSelect(fzfOptions, "export entries (tab=multi): ")
	if err != nil {
		return "", fmt.Errorf("selection cancelled or failed: %v", err)
	}
	if len(selectedItems) == 0 {
		return "", fmt.Errorf("no entries selected")
	}

	// Step 3: Parse selected indices and extract code blocks
	type ExtractedSnippet struct {
		Content  string
		Language string
	}
	var selectedSnippets []ExtractedSnippet
	codeBlockRegex := regexp.MustCompile("(?s)```([a-zA-Z0-9+#\\-\\.]*)\\s*?\\n(.*?)\\n?```")

	allSelected := ui.ContainsAllOption(selectedItems)

	if allSelected {
		// Extract blocks from all entries in chronological order (oldest to newest)
		for i := len(chatEntries) - 1; i >= 0; i-- {
			entry := chatEntries[i]
			if entry.Bot != "" {
				matches := codeBlockRegex.FindAllStringSubmatch(entry.Bot, -1)
				for _, match := range matches {
					language := match[1]
					if language == "" {
						language = "text"
					}
					content := match[2]
					selectedSnippets = append(selectedSnippets, ExtractedSnippet{Content: content, Language: language})
				}
			}
		}
	} else {
		for _, item := range selectedItems {
			var index int
			parts := strings.SplitN(item, ":", 2)
			if len(parts) < 2 {
				continue
			}
			_, err := fmt.Sscanf(parts[0], "%d", &index)
			if err != nil {
				continue
			}

			// Find the entry
			for _, entry := range chatEntries {
				if entry.Time == m.state.ChatHistory[index].Time && entry.Bot != "" {
					matches := codeBlockRegex.FindAllStringSubmatch(entry.Bot, -1)
					for _, match := range matches {
						language := match[1]
						if language == "" {
							language = "text"
						}
						content := match[2]
						selectedSnippets = append(selectedSnippets, ExtractedSnippet{Content: content, Language: language})
					}
					break
				}
			}
		}
	}

	if len(selectedSnippets) == 0 {
		return "", fmt.Errorf("no code blocks found in selected entries")
	}

	currentDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get current directory: %v", err)
	}

	// If targetFile is provided, concatenate all snippets and save to that file
	if targetFile != "" {
		var combined strings.Builder
		for i, snippet := range selectedSnippets {
			if i > 0 {
				combined.WriteString("\n\n")
			}
			combined.WriteString(snippet.Content)
		}
		fullPath := filepath.Join(currentDir, targetFile)
		if err := os.WriteFile(fullPath, []byte(combined.String()), 0600); err != nil {
			return "", fmt.Errorf("failed to write file %s: %v", targetFile, err)
		}
		m.AddRecentlyCreatedFile(fullPath)
		terminal.PrintInfo(fmt.Sprintf("exported %d code block(s) to %s", len(selectedSnippets), targetFile))
		return "", nil
	}

	// Step 4 & 5: Get filename and save files for each snippet
	var savedFiles []string

	for i := 0; i < len(selectedSnippets); i++ {
		snippet := selectedSnippets[i]
		ext := m.getLanguageExtension(snippet.Language)
		language := snippet.Language
		if language == "" || ext == ".txt" {
			language = "?"
		}
		prompt := fmt.Sprintf("[%s %d] save to file (>custom=new): ", language, i+1)

		// Generate AI-suggested names and deterministic hash-based options.
		aiNames := m.generateAIFilenameOptions(snippet.Content, terminal)
		newFileOptions := m.generatePrioritizedFilenameOptions(snippet.Content, ext)

		selected, serr := m.selectExportFilename(terminal, aiNames, newFileOptions, ext, prompt)
		if serr != nil {
			// Empty selection skips this snippet; real errors abort.
			if strings.Contains(serr.Error(), "export cancelled") {
				continue
			}
			return "", serr
		}

		filename := selected

		fullPath := filepath.Join(currentDir, filename)
		err = os.WriteFile(fullPath, []byte(snippet.Content), 0600)
		if err != nil {
			return "", fmt.Errorf("failed to write file %s: %v", filename, err)
		}
		m.AddRecentlyCreatedFile(fullPath)
		savedFiles = append(savedFiles, fullPath)
	}

	return "", nil
}

// ExportChatTurn allows user to select individual prompts and responses to export
func (m *Manager) ExportChatTurn(terminal *ui.Terminal, targetFile string) (string, error) {
	// Create list of all user prompts and bot responses
	var items []string
	type turnEntry struct {
		content string
		isUser  bool
		index   int
	}
	var entries []turnEntry

	// Iterate in reverse order (newest to oldest)
	for i := len(m.state.ChatHistory) - 1; i >= 1; i-- {
		entry := m.state.ChatHistory[i]

		// Add bot response first (so it appears after user in reverse order display)
		if entry.Bot != "" {
			preview := strings.Split(entry.Bot, "\n")[0]
			if len(preview) > 70 {
				preview = preview[:70] + "..."
			}
			items = append(items, fmt.Sprintf("BOT: %s", preview))
			entries = append(entries, turnEntry{content: entry.Bot, isUser: false, index: i})
		}

		// Add user prompt (use full context if available)
		if entry.User != "" || entry.Context != "" {
			displayText := entry.User
			if displayText == "" {
				displayText = entry.Context
			}
			preview := strings.Split(displayText, "\n")[0]
			if len(preview) > 70 {
				preview = preview[:70] + "..."
			}
			items = append(items, fmt.Sprintf("USER: %s", preview))
			entries = append(entries, turnEntry{content: EffectiveUserContent(entry), isUser: true, index: i})
		}
	}

	if len(items) == 0 {
		return "", fmt.Errorf("no turns available")
	}

	// Add >all option at the top of the list
	fzfOptions := append([]string{">all"}, items...)

	// Use fzf for multi-selection
	selectedItems, err := terminal.FzfMultiSelect(fzfOptions, "select turns to export (tab=multi): ")
	if err != nil {
		return "", fmt.Errorf("selection failed: %w", err)
	}

	if len(selectedItems) == 0 {
		return "", fmt.Errorf("no turns selected")
	}

	allSelected := ui.ContainsAllOption(selectedItems)

	// Build content from selected items with USER/BOT labels
	var combinedContent strings.Builder
	if allSelected {
		// Export all entries in chronological order (reverse of display order)
		for i := len(entries) - 1; i >= 0; i-- {
			if i < len(entries)-1 {
				combinedContent.WriteString("\n\n")
			}
			if entries[i].isUser {
				combinedContent.WriteString("USER:\n")
			} else {
				combinedContent.WriteString("BOT:\n")
			}
			combinedContent.WriteString(entries[i].content)
		}
	} else {
		// Collect matched entries first
		var selectedEntries []turnEntry
		for _, selected := range selectedItems {
			for j, item := range items {
				if item == selected {
					selectedEntries = append(selectedEntries, entries[j])
					break
				}
			}
		}
		// Sort by index ascending, then by isUser descending (USER before BOT within same index)
		sort.Slice(selectedEntries, func(i, j int) bool {
			if selectedEntries[i].index != selectedEntries[j].index {
				return selectedEntries[i].index < selectedEntries[j].index
			}
			return selectedEntries[i].isUser && !selectedEntries[j].isUser
		})
		// Build output in chronological order
		for i, entry := range selectedEntries {
			if i > 0 {
				combinedContent.WriteString("\n\n")
			}
			if entry.isUser {
				combinedContent.WriteString("USER:\n")
			} else {
				combinedContent.WriteString("BOT:\n")
			}
			combinedContent.WriteString(entry.content)
		}
	}

	finalContent := combinedContent.String()

	// Open editor for final editing
	editedContent, err := m.openInEditor(finalContent)
	if err != nil {
		return "", fmt.Errorf("editor failed: %w", err)
	}

	if strings.TrimSpace(editedContent) == "" {
		return "", fmt.Errorf("no content to save")
	}

	var filename string
	if targetFile != "" {
		// Use the provided target file directly
		filename = targetFile
	} else {
		// Generate AI-suggested names and deterministic hash-based options.
		aiNames := m.generateAIFilenameOptions(editedContent, terminal)
		suggestedFilenames := m.generateFilenameOptions(editedContent)

		selected, serr := m.selectExportFilename(terminal, aiNames, suggestedFilenames, ".txt", "save to file (>custom=new): ")
		if serr != nil {
			return "", serr
		}
		filename = selected
	}

	// Save to file
	currentDir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("failed to get current directory: %v", err)
	}

	fullPath := filepath.Join(currentDir, filename)
	if err := os.WriteFile(fullPath, []byte(editedContent), 0600); err != nil {
		return "", fmt.Errorf("failed to write file: %v", err)
	}

	m.AddRecentlyCreatedFile(fullPath)

	count := len(selectedItems)
	if allSelected {
		count = len(entries)
	}
	turnWord := "turn"
	if count > 1 {
		turnWord = "turns"
	}
	terminal.PrintInfo(fmt.Sprintf("exported %d %s to %s", count, turnWord, filename))

	return "", nil
}

// createUnifiedFileOptions creates a single list of filename options for fzf,
// interleaving suggested new files and existing files for better prioritization.
func (m *Manager) createUnifiedFileOptions(priorityExt string, suggestedFilenames, allFiles, loadedFiles, recentlyCreated []string) []string {
	var options []string
	seen := make(map[string]bool)

	// --- Step 1: Separate suggested files ---
	var suggestedMatching, suggestedOther []string
	for _, file := range suggestedFilenames {
		// The suggested filenames are already prioritized, just need to split them
		if strings.HasSuffix(file, priorityExt) {
			suggestedMatching = append(suggestedMatching, file)
		} else {
			suggestedOther = append(suggestedOther, file)
		}
	}

	// --- Step 2: Build prioritized lists of existing files ---
	var existingMatching, existingOther []string
	seenExisting := make(map[string]bool)

	add := func(file string, list *[]string) {
		if !seenExisting[file] && !strings.HasSuffix(file, "/") {
			*list = append(*list, file)
			seenExisting[file] = true
		}
	}

	// Get all non-directory files
	var allNonDirFiles []string
	for _, file := range allFiles {
		if !strings.HasSuffix(file, "/") {
			allNonDirFiles = append(allNonDirFiles, file)
		}
	}

	// Prioritize matching files
	for _, file := range recentlyCreated {
		if filepath.Ext(file) == priorityExt {
			add(file, &existingMatching)
		}
	}
	for _, file := range loadedFiles {
		if filepath.Ext(file) == priorityExt {
			add(file, &existingMatching)
		}
	}
	for _, file := range allNonDirFiles {
		if filepath.Ext(file) == priorityExt {
			add(file, &existingMatching)
		}
	}

	// Prioritize other files
	for _, file := range recentlyCreated {
		if filepath.Ext(file) != priorityExt {
			add(file, &existingOther)
		}
	}
	for _, file := range loadedFiles {
		if filepath.Ext(file) != priorityExt {
			add(file, &existingOther)
		}
	}
	for _, file := range allNonDirFiles {
		if filepath.Ext(file) != priorityExt {
			add(file, &existingOther)
		}
	}

	// --- Step 3: Assemble the final list ---
	addToOptions := func(file string, isWrite bool) {
		if seen[file] {
			return
		}
		if isWrite {
			options = append(options, "[w] "+file)
		} else {
			options = append(options, file)
		}
		seen[file] = true
	}

	// Add in order: suggested matching, existing matching, suggested other, existing other
	for _, file := range suggestedMatching {
		addToOptions(file, false)
	}
	for _, file := range existingMatching {
		addToOptions(file, true)
	}
	for _, file := range suggestedOther {
		addToOptions(file, false)
	}
	for _, file := range existingOther {
		addToOptions(file, true)
	}

	return options
}

// selectExportFilename presents a unified filename picker. The ">custom"
// sentinel sits at the top of the list; selecting it prompts for a name on
// stdin. Pressing Enter selects/overwrites the highlighted list item (an
// existing file marked with "[w]" or a suggested new file). A query that
// matches nothing cancels the export, so new filenames are entered only
// through the >custom sentinel.
//
// aiNames are AI-suggested names (already on top of the unified list). The
// ">custom" sentinel is prepended above them. priorityExt is the extension
// prioritized by createUnifiedFileOptions.
func (m *Manager) selectExportFilename(terminal *ui.Terminal, aiNames, suggestedFilenames []string, priorityExt, prompt string) (string, error) {
	allFiles, err := m.getAllFilesInCurrentDir()
	if err != nil {
		return "", fmt.Errorf("failed to get current directory files: %v", err)
	}
	loadedFiles := m.extractLoadedFilesFromHistory()
	recentlyCreatedFiles := m.state.RecentlyCreatedFiles

	unified := m.createUnifiedFileOptions(priorityExt, suggestedFilenames, allFiles, loadedFiles, recentlyCreatedFiles)
	// ">custom" goes first, then AI-suggested names, then the unified list.
	options := append([]string{">custom"}, append(aiNames, unified...)...)

	selection, err := terminal.FzfSelectWithCustom(options, prompt)
	if err != nil {
		return "", fmt.Errorf("file selection failed: %v", err)
	}
	if selection == "" {
		return "", fmt.Errorf("export cancelled")
	}

	// Selecting the >custom sentinel prompts for a name on stdin.
	if selection == ">custom" {
		return m.promptCustomFilename(terminal)
	}

	// An item from the list was selected (suggested new file or existing file
	// marked with [w] for overwrite).
	return strings.TrimPrefix(selection, "[w] "), nil
}

// promptCustomFilename reads a custom filename using a short-lived readline
// instance so Ctrl+C cancels only the export instead of reaching the process
// level SIGINT handler and exiting interactive mode. It re-prompts on an
// invalid name until one is accepted or the user cancels.
func (m *Manager) promptCustomFilename(terminal *ui.Terminal) (string, error) {
	rl, err := readline.NewEx(&readline.Config{
		Prompt:             "\033[94mfilename: \033[0m",
		InterruptPrompt:    "",
		EOFPrompt:          "cancel",
		HistoryFile:        "/dev/null",
		FuncOnWidthChanged: func(func()) {},
	})
	if err != nil {
		return "", fmt.Errorf("failed to create filename prompt: %v", err)
	}
	defer rl.Close()

	for {
		line, err := rl.Readline()
		if err != nil {
			if err == readline.ErrInterrupt || err == io.EOF {
				return "", fmt.Errorf("export cancelled")
			}
			return "", err
		}

		name, serr := SanitizeCustomFilename(line)
		if serr != nil {
			if strings.TrimSpace(line) == "" {
				// Blank line cancels.
				return "", fmt.Errorf("export cancelled")
			}
			terminal.PrintError(fmt.Sprintf("invalid filename: %v", serr))
			continue
		}
		return name, nil
	}
}

// SelectExportFilename is the public entry to the filename picker used by the
// export flows. It is also used by the -b/--build codedump flow so codedump
// can reuse the same ">custom" + existing-file overwrite picker. aiNames may
// be nil when no AI-suggested names apply (e.g. codedump).
func (m *Manager) SelectExportFilename(terminal *ui.Terminal, aiNames, suggestedFilenames []string, priorityExt, prompt string) (string, error) {
	return m.selectExportFilename(terminal, aiNames, suggestedFilenames, priorityExt, prompt)
}

// generatePrioritizedFilenameOptions creates filename options, prioritizing the correct extension.
func (m *Manager) generatePrioritizedFilenameOptions(content, priorityExt string) []string {
	allOptions := m.generateFilenameOptions(content)
	var prioritizedOptions, otherOptions []string

	for _, opt := range allOptions {
		if strings.HasSuffix(opt, priorityExt) {
			prioritizedOptions = append(prioritizedOptions, opt)
		} else {
			otherOptions = append(otherOptions, opt)
		}
	}

	return append(prioritizedOptions, otherOptions...)
}

// openInEditor opens content in the user's preferred text editor and returns the edited content
func (m *Manager) openInEditor(content string) (string, error) {
	tmpDir, err := config.GetTempDir()
	if err != nil {
		return "", fmt.Errorf("failed to get temp directory: %v", err)
	}

	tmpFile, err := os.CreateTemp(tmpDir, "ch-export-*.txt")
	if err != nil {
		return "", fmt.Errorf("error creating temp file: %v", err)
	}
	tmpFilePath := tmpFile.Name()

	// Write initial content
	_, err = tmpFile.WriteString(content)
	if err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFilePath)
		return "", fmt.Errorf("error writing to temp file: %v", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpFilePath)
		return "", fmt.Errorf("error closing temp file: %v", err)
	}

	defer os.Remove(tmpFilePath)

	// Open in editor with automatic fallback
	err = ui.RunEditorWithFallback(m.state.Config, tmpFilePath)
	if err != nil {
		return "", fmt.Errorf("error running editor: %v", err)
	}

	// Read edited content
	editedContent, err := os.ReadFile(tmpFilePath) // #nosec G304 -- Temp editor file was created by this process.
	if err != nil {
		return "", fmt.Errorf("error reading edited file: %v", err)
	}

	return string(editedContent), nil
}

// getLanguageExtension maps language identifiers to file extensions
func (m *Manager) getLanguageExtension(language string) string {
	langMap := map[string]string{
		"python": "py", "py": "py",
		"javascript": "js", "js": "js",
		"typescript": "ts", "ts": "ts",
		"go":   "go",
		"java": "java",
		"c":    "c",
		"cpp":  "cpp", "c++": "cpp",
		"csharp": "cs", "cs": "cs",
		"ruby": "rb", "rb": "rb",
		"php":    "php",
		"swift":  "swift",
		"kotlin": "kt",
		"rust":   "rs", "rs": "rs",
		"html": "html",
		"css":  "css",
		"json": "json",
		"yaml": "yaml", "yml": "yaml",
		"markdown": "md", "md": "md",
		"shell": "sh", "sh": "sh", "bash": "sh",
		"sql":        "sql",
		"dockerfile": "Dockerfile",
		"makefile":   "Makefile",
	}
	if ext, ok := langMap[strings.ToLower(language)]; ok {
		return "." + ext
	}
	return ".txt" // Default extension
}

// generateAIFilenameOptions asks the currently-selected model to propose short,
// snake_case filenames summarizing what's being saved. Returns nil on any failure
// or when conversation history is below the configured character threshold; callers
// should fall back to the deterministic hash-based options. All returned names use
// a .txt extension.
func (m *Manager) generateAIFilenameOptions(content string, terminal *ui.Terminal) []string {
	if m.platformManager == nil || m.state == nil || m.state.Config == nil {
		return nil
	}
	if !m.state.Config.AINameEnable {
		return nil
	}

	threshold := m.state.Config.AINameCharThreshold
	count := m.state.Config.AINameCount
	promptTmpl := m.state.Config.AINamePrompt
	if threshold <= 0 || count <= 0 || strings.TrimSpace(promptTmpl) == "" {
		return nil
	}

	// Count chars from non-system messages only.
	historyChars := 0
	for _, msg := range m.state.Messages {
		if msg.Role == "system" {
			continue
		}
		historyChars += len(msg.Content)
	}
	if historyChars < threshold {
		return nil
	}

	prompt := strings.ReplaceAll(promptTmpl, "{count}", strconv.Itoa(count))

	// Limit content to avoid massive payloads for simple name generation
	displayContent := content
	const maxContentLen = 2000
	if len(displayContent) > maxContentLen {
		displayContent = displayContent[:maxContentLen] + "\n...[content truncated for naming]"
	}

	// Gather all user prompts, ignoring system and bot responses
	var userPrompts strings.Builder
	for _, msg := range m.state.Messages {
		if msg.Role == "user" {
			userPrompts.WriteString(msg.Content)
			userPrompts.WriteString("\n---\n")
		}
	}

	userContext := userPrompts.String()
	if len(userContext) > maxContentLen {
		// Keep the most recent context (end of the string)
		userContext = "...[truncated]\n" + userContext[len(userContext)-maxContentLen:]
	}

	finalPrompt := prompt
	if userContext != "" {
		finalPrompt += "\n\nRecent context:\n" + userContext
	}
	finalPrompt += "\nContent to be saved:\n" + displayContent

	requestMessages := []types.ChatMessage{
		{
			Role:    "user",
			Content: finalPrompt,
		},
	}
	// Buffered + deferred cleanup so the spinner is always torn down even if
	// the request panics or returns unexpectedly.
	done := make(chan bool, 1)
	go terminal.ShowLoadingAnimation("Loading...", done)
	defer func() {
		select {
		case done <- true:
		default:
		}
		// Once the spinner is gone, clear the streaming flags. Keeping them set
		// through the entire helper (see below) prevents the global SIGINT
		// handler from racing past the brief gap between the API call returning
		// and the spinner clearing, where it would otherwise treat Ctrl-C as
		// "no in-flight request" and call os.Exit(0).
		m.state.IsStreaming = false
		m.state.StreamingCancel = nil
	}()

	// Watchdog: cancel the in-flight request if it exceeds the configured
	// timeout. We trigger the existing StreamingCancel rather than introducing
	// a parallel cancellation path so the SIGINT handler and timeout share the
	// same plumbing. timeoutStop signals normal completion to the goroutine.
	timeoutSecs := m.state.Config.AINameTimeoutSeconds
	timeoutStop := make(chan struct{})
	go func() {
		select {
		case <-time.After(time.Duration(timeoutSecs) * time.Second):
			if cancel := m.state.StreamingCancel; cancel != nil {
				cancel()
			}
		case <-timeoutStop:
		}
	}()

	response, err := m.platformManager.SendSilentChatRequest(
		requestMessages,
		m.state.Config.CurrentModel,
		&m.state.StreamingCancel,
		&m.state.IsStreaming,
	)
	close(timeoutStop)

	// sendNonStreamingRequest resets these on return, but the spinner is still
	// on screen until our defer fires. Re-arm with a no-op cancel so a Ctrl-C
	// during the cleanup window is absorbed by the streaming branch of the
	// signal handler instead of exiting the program.
	m.state.IsStreaming = true
	m.state.StreamingCancel = func() {}

	if err != nil || strings.TrimSpace(response) == "" {
		return nil
	}

	return parseAIFilenameOutput(response, count)
}

// parseAIFilenameOutput extracts filenames from the model response. It prefers a
// fenced code block (any language tag); if none is found, lines from the raw
// response are tried as a fallback. Each candidate is sanitized to [a-z0-9_],
// length-capped, deduped, and given a .txt extension. At most maxCount names
// are returned.
func parseAIFilenameOutput(response string, maxCount int) []string {
	body := strings.TrimSpace(response)

	// Prefer the contents of a fenced code block; fall back to the raw response.
	if start := strings.Index(body, "```"); start >= 0 {
		afterOpen := body[start+3:]
		if nl := strings.Index(afterOpen, "\n"); nl >= 0 {
			afterOpen = afterOpen[nl+1:]
		}
		if end := strings.Index(afterOpen, "```"); end >= 0 {
			body = afterOpen[:end]
		}
	}

	seen := make(map[string]bool)
	var out []string
	for _, line := range strings.Split(body, "\n") {
		name := sanitizeAIFilename(line)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name+".txt")
		if len(out) >= maxCount {
			break
		}
	}

	return out
}

// sanitizeAIFilename normalizes a single candidate to lowercase [a-z0-9_],
// collapses runs of underscores, trims leading/trailing underscores, and caps
// length at 40 chars. Returns "" when nothing usable remains.
func sanitizeAIFilename(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(s))
	prevUnderscore := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevUnderscore = false
		case r == '_' || r == '-' || r == ' ':
			if !prevUnderscore && b.Len() > 0 {
				b.WriteRune('_')
				prevUnderscore = true
			}
		}
	}

	cleaned := strings.Trim(b.String(), "_")
	if cleaned == "" {
		return ""
	}
	const maxLen = 40
	if len(cleaned) > maxLen {
		cleaned = strings.TrimRight(cleaned[:maxLen], "_")
	}
	return cleaned
}

// generateFilenameOptions creates filename options with ch_<hash>.ext format
func (m *Manager) generateFilenameOptions(content string) []string {
	var options []string
	currentDir, _ := os.Getwd()

	// All file extensions from dataset (txt first as requested, then alphabetically)
	extensions := []string{
		// Most requested first
		".txt",
		// All extensions from your dataset
		".vbproj.webinfo",
		".jai",
		".jshintignore",
		".fy",
		".sed",
		".cue",
		".rvt",
		".delete",
		".edge",
		".default",
		".qdl",
		".dk",
		".cgi",
		".H",
		".mv",
		".WTC",
		".r2",
		".10.html",
		".php_OLD",
		".ilb",
		".emf",
		".leo",
		".lgt",
		".ig",
		".psm1",
		".06.html",
		".sj",
		".tfstate.backup",
		".c-objdump",
		".vhf",
		".server",
		".sta",
		".imba",
		".meltem",
		".sublime-mousemap",
		".min_",
		".pkl",
		".old.1",
		".removed",
		".ogv",
		".eot",
		".yrl",
		".metakeys",
		".raw",
		".html.pdf",
		".pkb",
		".admx",
		".seestyle",
		".dcr",
		".lkml",
		".80.html",
		".pyt",
		".mdown",
		".dyalog",
		".27.html",
		".st",
		".aspl",
		".geo",
		".awstats",
		".fgs",
		".lfe",
		".3p",
		".phpl",
		".rake",
		".safe",
		".ts",
		".odm",
		".hht",
		".vark",
		".zsh-theme",
		".dsc",
		".bal",
		".prisma",
		".all",
		".ext",
		".asp.asp",
		".svelte",
		".zap",
		".sgm",
		".epl",
		".png,bmp",
		".new.html",
		".sit",
		".5_mod_for_host",
		".css",
		".XMLHTTP",
		".erb.deface",
		".bc",
		".flr",
		".dox",
		".talon",
		".lvproj",
		".gs",
		".NDM",
		".gpd",
		".numsc",
		".mkdir",
		".mp3.html",
		".ejs.t",
		".cocomore.txt",
		".error-log",
		".ron",
		".wpt",
		".mly",
		".zshenv",
		".mov",
		".01.jpg",
		".rec",
		".vimrc",
		".wsgi",
		".pdf.",
		".bcp",
		".patch",
		".app",
		".html,,",
		".html.inc",
		".PL",
		".com.html",
		".all.hawaii",
		".flake8",
		".jspf",
		".axaml",
		".watchr",
		".pop_formata_viewer",
		".soy",
		".sh-session",
		".mat",
		".dwd",
		".cfswf",
		".prt",
		".bycategory",
		".ph",
		".Controls",
		".mqh",
		".fsti",
		".ho",
		".1-all-languages",
		".wgetrc",
		".tg",
		".phtml",
		".dzn",
		".eio",
		".zimpl",
		".eml",
		".2.pdf",
		".sublime-settings",
		".asax",
		".lsl",
		".pic",
		".gmx",
		".kit",
		".mrc",
		".iac.",
		".car",
		".aww",
		".vcproj",
		".rtx",
		".dfm",
		".idc",
		".ini",
		".xht",
		".store",
		".30.html",
		".lyx",
		".22.html",
		".xdl",
		".05",
		".mht",
		".overpassql",
		".parrot",
		".bin",
		".oliver",
		".env.example",
		".ds",
		".xslt",
		".htm8",
		".ru.html",
		".02.html",
		".pl6",
		".dircolors",
		".l",
		".stats",
		".4DProject",
		".dwt",
		".html_old",
		".hbk",
		".env.testing",
		".jpg.jpg",
		".cocci",
		".boot",
		".2-english",
		".sqf",
		".clang-format",
		".ksy",
		".wpd",
		".3.php",
		".jsm",
		".xmi",
		".msp",
		".html.hl",
		".ida",
		".fcgi",
		".S",
		".htm3",
		".pages-tef",
		".idr",
		".mld",
		".hats",
		".tst",
		".jp1",
		".dwl",
		".php~",
		".owen",
		".lex",
		".css.LCK",
		".snip",
		".X-MAGNIFIER_var_DE",
		".html",
		".Sponsors",
		".pod",
		".hta",
		".pbxproj",
		".biminifinder",
		".old.old",
		".plain",
		".adp",
		".mreply.rc",
		".grunit",
		".docx",
		".25.html",
		".htaccess",
		".GIF",
		".control",
		".opendir",
		".get-meta-tags",
		".tb",
		".mellel",
		".bmp.php",
		".sha384",
		".editorconfig",
		".lektorproject",
		".aj",
		".rno",
		".bdp",
		".tk",
		".sod",
		".pep",
		".mysqli",
		".textile",
		".newsletter",
		".wat",
		".urs",
		".ua",
		".rtfd",
		".chs",
		".wci",
		".printable",
		".controller",
		".wihtm",
		".tnl",
		".mobile",
		".env.prod",
		".eliomi",
		".sru",
		".raku",
		".hh",
		".jpe",
		".svh",
		".touch",
		".zlogout",
		".hoon",
		".exclude",
		".mp4",
		".7-english",
		".info",
		".asp.html",
		".mll",
		".sbk",
		".ned",
		".pod6",
		".arr",
		".raml",
		".pfx",
		".ipynb",
		".arj",
		".mbt",
		".cr",
		".lin",
		".pm",
		".coveragerc",
		".php.mno",
		".hxml",
		".muse",
		".proto",
		".de.html",
		".targets",
		".bs",
		".bak",
		".ps1",
		".uguide",
		".ll",
		".xwp",
		".webapp",
		".asx",
		".23",
		".ICO",
		".var",
		".php1",
		".topojson",
		".ado",
		".druby",
		".xsp-config",
		".cmp",
		".conf",
		".slim",
		".hts",
		".print.",
		".SWF",
		".ASC.",
		"._coffee",
		".qpf",
		".1-rc1",
		".erb",
		".50.html",
		".rei",
		".cabal",
		".tmvx",
		".hocon",
		".fir",
		".lid",
		".dtx",
		".swift",
		".pwd",
		".X-PCONF_var_DE",
		".org.zip",
		".image",
		".36",
		".aim",
		".Run.AdCode",
		".pwr",
		".h++",
		".sdv",
		".livecodescript",
		".files",
		".list.includes",
		".XML",
		".as",
		".test",
		".04",
		".idq",
		".3",
		".markdown",
		".EXE",
		".mso",
		".xml.asp",
		".sagews",
		".clang-tidy",
		".PAGE",
		".wbk",
		".xojo_toolbar",
		".geojson",
		".egov",
		".class",
		".61.html",
		".qll",
		".nim.cfg",
		".webm",
		".pdb",
		".gb",
		".pri",
		".Appraisal",
		".tfrproj",
		".php}",
		".env",
		".las",
		".com-redirect",
		".e",
		".json5",
		".contact",
		".4.html",
		".pas",
		".jps",
		".gemspec",
		".latest",
		".ctp",
		".c3",
		".abw",
		".qs",
		".2ms2",
		".ccs",
		".24stable",
		".fan",
		".array-key-exists",
		".rest",
		".tpt",
		".tar.bz2",
		".sarif",
		".seg",
		".html.printable",
		".pwn",
		".ignore",
		".cob",
		".vshader",
		".gmd",
		".rdf",
		".srv",
		".old.php",
		".au",
		".fichiers",
		".pyw",
		".barnes",
		".nanorc",
		".listevents",
		".en.php",
		".roma",
		".unternehmen",
		".72",
		".send",
		".wpa",
		".m3u",
		".dm",
		".tmv",
		".es.jsp",
		".eslintrc.json",
		".51",
		".tvpi",
		".lvclass",
		".lasso8",
		".gmap",
		".loop",
		".eex",
		".sha224",
		".rmiss",
		".fountain",
		".0.xml",
		".01.html",
		".clue",
		".rbtbar",
		".muf",
		".icl",
		".sce",
		".rst",
		".online",
		".lagda",
		".hm",
		".HXX",
		".apib",
		".stat",
		".PcbDoc",
		".kak",
		".anim",
		".CSS",
		".posting.prep",
		".mdoc",
		".natvis",
		".cirru",
		".sts.php",
		".ai",
		".daisy",
		".metadesc",
		".make",
		".scm",
		".X-GIFTREG_var_DE",
		".ct",
		".asax.cs",
		".photo",
		".csr",
		".jp",
		".sec.cfm",
		".cook",
		".mojo",
		".javascript",
		".jq",
		".1.php",
		".sla",
		".mask",
		".rbuistate",
		".obyx",
		".djvu",
		".content",
		".gql",
		".incl",
		".gsh",
		".X-RMA",
		".cfm",
		".65.html",
		".jte",
		".mdwn",
		".bbclass",
		".graph",
		".numpy",
		".xql",
		".notes",
		".JPG",
		".rm",
		".vb",
		".ins",
		".de.jsp",
		".xsx",
		".js.php",
		".wp6",
		".4dm",
		".toc",
		".pub",
		".kicad_pcb",
		".agc",
		".cqs",
		".a\u200bsp",
		".wlk",
		".opeico",
		".ser",
		".lvlib",
		".sbt",
		".fsx",
		".query",
		".sort",
		".tf",
		".oxh",
		".h\u200btml",
		".PSD",
		".jinja",
		".rtf",
		".googlebook",
		".1-en",
		".bwd",
		".ox",
		".prg",
		".bison",
		".sdg",
		".tmdx",
		".rs.in",
		".action2",
		".darcspatch",
		".xs",
		".rmvb",
		".unity",
		".003.jpg",
		".WMV",
		".pages",
		".wlua",
		".vbs",
		".cl",
		".0.jpg",
		".mi",
		".cz",
		".html.sav",
		".xhtm",
		".vn",
		".coq",
		".off",
		".ML",
		".stylus",
		".razor",
		".rbw",
		".grp",
		".jss",
		".FRK",
		".ibuysss.info",
		".cy",
		".orig.html",
		".axi.erb",
		".Engineer",
		".psw",
		".pl.html",
		".circom",
		".ne",
		".37",
		".AVI",
		".pat",
		".templates",
		".ndoc",
		".coffeekup",
		".comments",
		".nvimrc",
		".part",
		".SEG",
		".clj",
		".8.html",
		".faces",
		".typ",
		".wxi",
		".enu",
		".com.ar",
		".stml",
		"._order",
		".start",
		".hlr",
		".sid",
		".sha1",
		".sfv",
		".cast",
		".wisp",
		".jpg.xml",
		".11",
		".filters",
		".PHP",
		".x10",
		".vssscc",
		".exec",
		".deleted",
		".tm_properties",
		".mvn",
		".yml",
		".cobol",
		".tmux.conf",
		".njk",
		".arc",
		".docm",
		".iuml",
		".rss",
		".latex",
		".lxfml",
		".kicad_sch",
		".nearley",
		".odo",
		".tem",
		".html.html",
		".c++",
		".pvj",
		".dyl",
		".mdpolicy",
		".md5.txt",
		".lang",
		".fsockopen",
		".fnl",
		".pvk",
		".exe",
		".lean",
		".s7",
		".glslf",
		".p4",
		".mail",
		".22",
		".imprimer",
		".br",
		".de.txt",
		".psql",
		".zip,",
		".ik",
		".ackrc",
		".hzp",
		".zpl",
		".prw\n\n",
		".2004.html",
		".indt",
		".X-AFFILIATE_var_DE",
		".out",
		".xsql",
		".6pm",
		".workbook",
		".gco",
		".osg",
		".so",
		".mailsignature",
		".code",
		".eur",
		".download",
		".md2",
		".jpg",
		".engine",
		".tla",
		".asciidoc",
		".search.htm",
		".gts",
		".nginxconf",
		".qmd",
		".pass",
		".sss",
		".xbplate",
		".LN3",
		".gscript",
		".jbuilder",
		".ftl",
		".fdt",
		".qhelp",
		".9",
		".PNG",
		".loc",
		".npmignore",
		".pyp",
		".vala",
		".soh",
		".sublime-project",
		".php4",
		".top",
		".old.html",
		".maxproj",
		".mtl",
		".04.html",
		".bak2",
		".4",
		".sdc",
		".yara",
		".for",
		".show",
		".asxp",
		".conll",
		".pbi",
		".bzl",
		".tea",
		".27",
		".markdownlintignore",
		".gtp",
		".tmp",
		".ahk",
		".mcmeta",
		".filemtime",
		".SQL",
		".envrc",
		".ninja",
		".asddls",
		".old.asp",
		".hokkaido",
		".ily",
		".x68",
		".gsp",
		".json.example",
		".libsonnet",
		".gsx",
		".html.images",
		".a.html",
		".j",
		".insert",
		".sub",
		".tar",
		".sage",
		".save",
		".flex",
		".props",
		".Dsr",
		".iced",
		".mirah",
		".32",
		".gd",
		".ol",
		".fwdn",
		".zeek",
		".fth",
		".enn",
		".yp",
		".ok",
		".fbl",
		".nwctxt",
		".bones",
		".nim",
		".meta",
		".form_jhtml",
		".html\u200e",
		".09",
		".astro",
		".iconv",
		".mts",
		".dpc",
		".admin",
		".wplus",
		".qasm",
		".ecl",
		".wsdl",
		".portal",
		".dogpl",
		".g.",
		".cwl",
		".pp",
		".csslintrc",
		".luau",
		".less",
		".code-snippets",
		".8xp",
		".dof",
		".factor-boot-rc",
		".rbuild",
		".NSF",
		".js.aspx",
		".txt.",
		".access",
		".listing",
		".sublime-syntax",
		".cur",
		".py",
		".nwm",
		".dotsettings",
		".ml",
		".ft",
		".eleventyignore",
		".mmd",
		".soc",
		".bas",
		".back",
		".submit",
		".hs-boot",
		".justfile",
		".chem",
		".cpp",
		".xcam.at",
		".pvx",
		".srdf",
		".fish",
		".Html",
		".jcl",
		".embed",
		".dnn",
		".boo",
		".d-objdump",
		".xi",
		".hqx",
		".templ",
		".sys",
		".htmlc",
		".rdb",
		".scaml",
		".ttml",
		".fla",
		".avi",
		".wws",
		".ztml",
		".CFM",
		".lol",
		".reek",
		".mjml",
		".yang",
		".sog",
		".ec",
		".unsubscribe",
		".hwp",
		".ord",
		".hhi",
		".main",
		".dx",
		".rails",
		".js.gz",
		".shellcheckrc",
		".rs",
		".idl",
		".x-php",
		".1",
		".safariextz",
		".media",
		".clw",
		".rar",
		".ag.php",
		".befunge",
		".env.sample",
		".hack",
		".urdf",
		".ink",
		".shtm",
		".php_cs",
		".JS",
		".tmpl",
		".mysql-connect",
		".file-get-contents",
		".rviz",
		".cson",
		".CGI",
		".bdy",
		".cpy",
		".brx",
		".pgt",
		".Org.master",
		".x3d",
		".gitconfig",
		".lst",
		".fst",
		".corp.footer",
		".mo",
		".xst",
		".dropbox",
		".intr",
		".tif",
		".tscn",
		".luacheckrc",
		".pix",
		".handlebars",
		".gbl",
		".rpy",
		".rbi",
		".htm,",
		".flush",
		".php.sample",
		".xm",
		".X-OFFERS",
		".rvf",
		".apex",
		".pogo",
		".regex",
		".xacro",
		".rst.txt",
		".jlqm",
		".dir_colors",
		".swf.html",
		".PPT",
		".bash_functions",
		".PLD",
		".1.htm",
		".scrbl",
		".ans",
		".odd",
		".opml.config",
		".tex",
		".css.aspx",
		".c++-objdump",
		".xib",
		".xqm",
		".inl",
		".sthlp",
		".fon",
		".frg",
		".tid",
		".net.html",
		".yaml-tmlanguage",
		".itermcolors",
		".adoc",
		".dxp",
		".atomignore",
		".work",
		".hz",
		".lock",
		".env.production",
		".qbs",
		".ytdl",
		".dpatch",
		".mkfile",
		".stan",
		".mkiv",
		".ltr",
		".91",
		".postcss",
		".tvj",
		".gslides",
		".xy",
		".service",
		".tpp",
		".udo",
		".07",
		".arcconfig",
		".Old",
		".jsps",
		".du",
		".ndproj",
		".conf.html",
		".SchDoc",
		".app.src",
		".gsc",
		".dta",
		".bqn",
		".sql.gz",
		".i",
		".txt",
		".browse",
		".pch",
		".gdb",
		".hgignore",
		".pnp",
		".product_details",
		".key",
		".vmdk",
		".slnx",
		".ugmart.ug",
		".pbj",
		".min",
		".link",
		".latte",
		".yasnippet",
		".dic",
		".development",
		".btm",
		".joe",
		".htm.",
		".omfl",
		".aw",
		".thrift",
		".flf",
		".2.zip",
		".jison",
		".prawn",
		".cairo",
		".makefile",
		".factor-rc",
		".orc",
		".logtalk",
		".webdoc",
		".bash_profile",
		".X-GIFTREG",
		".08",
		".to",
		".CorelProject",
		".SIM",
		".hxx",
		".classpath",
		".rchit",
		".X-PCONF",
		".rc",
		".ufo",
		".htmlfeed",
		".sdi",
		".es",
		".feature",
		".19",
		".lck",
		".3-rc1",
		".95.html",
		".HRC",
		".2009.pdf",
		".eclxml",
		".mxt",
		".pov",
		".seo",
		".frm",
		".woa",
		".sch",
		".ly",
		".asp.LCK",
		".ps1xml",
		".pxd",
		".array-rand",
		".matah",
		".wbp",
		".jav",
		".DOCX",
		".highland",
		".pryrc",
		".htm_",
		".com.ua",
		".rkt",
		".tar.gz",
		".ltxd",
		".scp",
		".browserslistrc",
		".roff",
		".png.php",
		".fread",
		".htmlu",
		".srvl",
		".h",
		".ori",
		".bat",
		".types",
		".MAXIMIZE",
		".psd",
		".him",
		".file",
		".fsi",
		".13",
		".se",
		".keyword",
		".livemd",
		".mq4",
		".swig",
		".ejs",
		".pdf.html",
		".plugins",
		".au3",
		".vhdl",
		".sea",
		".mg",
		".gdbinit",
		".hc",
		".maxhelp",
		".mp2",
		".eslintrc",
		".gif",
		".html.old",
		".hp",
		".BMP",
		".tesc",
		".ampl",
		".63.html",
		".slint",
		".sample",
		".bk",
		".fds",
		".rspec",
		".comments.",
		".cps",
		".eclass",
		".board.asd",
		".zshrc",
		".bb",
		".P.",
		".0.html",
		".pu",
		".webarchive",
		".rss_jobs",
		".trade",
		".fut",
		".sublime-workspace",
		".29",
		".scriv",
		".http",
		".fsh",
		".gutschein",
		".sha3",
		".tt2",
		".tftpl",
		".gif.php",
		".man",
		".zh.html",
		".rhtm",
		".NET:",
		".ston",
		".wast",
		".hawaii",
		".htm7",
		".lha",
		".phppar",
		".php.static",
		".cbx",
		".bibtex",
		".xpml",
		".DnnWebService",
		".jpeg",
		".aspxx",
		".ijs",
		".gnuplot",
		".6-all-languages",
		".pre",
		".xojo_code",
		".lic",
		".asl",
		".bf",
		".pad",
		".q",
		".03",
		".fancybox",
		".array-merge",
		".search.",
		".als",
		".ibf",
		".30",
		".html.LCK",
		".cljs.hl",
		".odif",
		".forum",
		".jake",
		".Config",
		".por",
		".cgis",
		".tga",
		".xml.old",
		".nfo",
		".simplecov",
		".nasm",
		".wgsl",
		".biz",
		".11.html",
		".php5",
		".euc",
		".7",
		".lua",
		".gvy",
		".3pm",
		".manager",
		".scrivx",
		".pddl",
		".wsf",
		".seam",
		".Skins",
		".ck",
		".tcsh",
		".zep",
		".webidl",
		".pde",
		".RAW",
		".print-frame",
		".henry",
		".asps",
		".viw",
		".DOC",
		".cxx",
		".swi",
		".serv",
		".TEST",
		".wp4",
		".tern-config",
		".lyt",
		".ccproj",
		".opa",
		".kdelnk",
		".14.html",
		".nse",
		".gbs",
		".asp.bak",
		".Templates",
		".cmake",
		".mwp",
		".6.html",
		".haml.deface",
		".swf",
		".X-AOM",
		".etf",
		".ixi",
		".xy3",
		".brs",
		".kk",
		".search",
		".array-map",
		".Zif",
		".bsv",
		".msd",
		".gitattributes",
		".20.html",
		".pyc",
		".pot",
		".diff",
		".elm",
		".ajax",
		".mustache",
		".lignee",
		".rss_cars",
		".11-pr1",
		".shtml",
		".pro",
		".jinja2",
		".inc.asp",
		".1.pdf",
		".zlogin",
		".getimagesize",
		".kes",
		".exs",
		".include",
		".tmp.php",
		".php_files",
		".css.gz",
		".pdfx",
		".ipl",
		".squery",
		".12.html",
		".template",
		".cljs",
		".scala",
		".84",
		".Main",
		".qxd",
		".ppt",
		".X-FCOMP",
		".load",
		".E",
		".tcc",
		".mvc",
		".upgrade",
		".cds",
		".clp",
		".mc",
		".rd",
		".98.html",
		".030-i486",
		".12.pdf",
		".skin",
		".Publish",
		".MOV",
		".bdr",
		".zone",
		".cfg",
		".heex",
		".pascal",
		".js.LCK",
		".sqlproj",
		".cl2",
		".sdd",
		".gbp",
		".p8",
		".iil",
		".mspec",
		".wml",
		".aidl",
		".sl",
		".confirm.email",
		".fil",
		".pwdp",
		".rktd",
		".mw",
		".com.crt",
		".nimrod",
		".pdf.php",
		".webalizer",
		".gpx",
		".kojo",
		".cjsx",
		".zsh",
		".bicep",
		".epj",
		".tlp",
		".8a",
		".b",
		".pasm",
		".gov",
		".env.template",
		".tech",
		".ops",
		".zzs",
		".fadein.template",
		".jshintrc",
		".hrc",
		".dws",
		".jsh",
		".gjam",
		".process",
		".cls.php",
		".dgs",
		".glf",
		".us",
		".stm",
		".itml",
		".sda",
		".vho",
		".24.html",
		".copf",
		".htm.html",
		".ihlp",
		".6.edu",
		".phpp",
		".0-pl1",
		".dbm",
		".golo",
		".mediawiki",
		".filereader",
		".plantuml",
		".Org.vssscc",
		".liquid",
		".gradle.kts",
		".scripts",
		".en.jsp",
		".gawk",
		".cats",
		".popup.pop_3D_viewer",
		".WAV",
		".VMS",
		".150.html",
		".yul",
		".html}",
		".94",
		".wp7",
		".asn",
		".antlers.xml",
		".mathematica",
		".description",
		".jsonld",
		".pug",
		".Jpeg",
		".eb",
		".xul",
		".dfy",
		".gjs",
		".session",
		".E.",
		".vssettings",
		".cnc",
		".printer",
		".fdr",
		".jsa",
		".Css",
		".ISO",
		".parse-url",
		".cfml",
		".gv",
		".env.staging",
		".cxx-objdump",
		".hmtl",
		".html.start",
		".sol",
		".200.html",
		".gray",
		".iso",
		".ascx.vb",
		".gdshader",
		".sass",
		".webc",
		".phdo",
		".chm",
		"._ls",
		".D.",
		".xrb",
		".c++objdump",
		".chat",
		".pps",
		".apacheconf",
		".veo",
		".imagejpeg",
		".nproj",
		".edn",
		".5",
		".ehtml",
		".guy",
		".smali",
		".now",
		".ssjs",
		".hs",
		".baut",
		".wgx",
		".extract",
		".chord",
		".html1",
		".xlsx",
		".issues",
		".isl",
		".jslib",
		".wiki",
		".chpl",
		".sec",
		".psc1",
		".mdb",
		".7z",
		".original",
		".sdb",
		".dell",
		".wg",
		".htmls",
		".btxt",
		".htmlpar",
		".sym",
		".in-array",
		".1m",
		".podsl",
		".vbproj",
		".en",
		".0-rc1",
		".litcoffee",
		".htm.d",
		".sso",
		".print.jsp",
		".sats",
		".vercelignore",
		".matlab",
		".00",
		".prettierignore",
		".config",
		".axi",
		".cfg.php",
		".xsjs",
		".hid",
		".text",
		".coffeelintignore",
		".1-pt_BR",
		".run",
		".gemrc",
		".gitignore",
		".1-english",
		".opensearch",
		".pyde",
		".remove",
		".vdf",
		".ditamap",
		".crt",
		".gif.count",
		".quid",
		".asp",
		".inputrc",
		".SideMenu",
		".GetMapImage",
		".ocr",
		".kt",
		".phpt",
		".dockerignore",
		".bbcolors",
		".int",
		".tab-",
		".jslintrc",
		".3qt",
		".mysql-select-db",
		".test.cgi",
		".smt",
		".ps",
		".1st",
		".lark",
		".bbx",
		".owl",
		".mu",
		".reb",
		".lbi",
		".peggy",
		".xrl",
		".flv",
		".fluid",
		".static",
		".snap",
		".sw3",
		".storefront",
		".hic",
		".moo",
		".mmk",
		".prefab",
		".ics",
		".py3",
		".svn",
		".sls",
		".pyx",
		".sra",
		".sf",
		".X-SURVEY",
		".rakumod",
		".ms",
		".common",
		".epc",
		".svc",
		".nxg",
		".rdoc_options",
		".eps",
		".ani",
		".casino",
		".old1",
		".fnc",
		".iol",
		".dfti",
		".be",
		".old2",
		".pdd",
		".Eus",
		".rnw",
		".html.none",
		".cws",
		".frag",
		".cp",
		".gradle",
		".qtgp",
		".qpqd",
		".mhtml",
		".propfinder",
		".t",
		".dtex",
		".view",
		".trck",
		".require",
		".secure",
		".cscfg",
		".MP3",
		".subscribe",
		".uplc",
		".adm",
		".rsp",
		".sav",
		".ascx.resx",
		".ipp",
		".gif_var_DE",
		".mpeg",
		".clangd",
		".enfinity",
		".ghtml",
		".rft",
		".fdx",
		".ASPX",
		".java",
		".c",
		".csd",
		".txi",
		".cljscm",
		".ep",
		".vpdoc",
		".outcontrol",
		".found",
		".nded-pga-emial",
		".resume",
		".os",
		".vs",
		".tl",
		".sh",
		".6",
		".urd",
		".Set",
		".X-FCOMP_var_DE",
		".ha",
		".plf",
		".hqf",
		".php.LCK",
		".m2",
		".prc",
		".lib.php",
		".html[",
		".gltf",
		".xpy",
		".log.0",
		".dwf",
		".thompson",
		".flaskenv",
		".ficheros",
		".letter",
		".jsproj",
		".xproj",
		".blog",
		".tlv",
		".cat",
		".ug",
		".40.html",
		".zil",
		".lnk42",
		".emlx",
		".numpyw",
		".INFO",
		".bst",
		".io",
		".jpg[",
		".gshader",
		".zip",
		".war",
		".nfm",
		".tab",
		".curlrc",
		".bash_logout",
		".idf",
		".qml",
		".wlt",
		".mod",
		".2.php",
		".dylan",
		".sxg",
		"._js",
		".vsh",
		".res",
		".older",
		".osm",
		".bz2",
		".sitemap",
		".lynkx",
		".latexmkrc",
		".rbmnu",
		".sendtoafriendform",
		".svg",
		".email",
		".thanks",
		".bro",
		".php,",
		".nas",
		".doh",
		".neon",
		".old",
		".factor",
		".verify",
		".axs",
		".txl",
		".mud",
		".p",
		".dal",
		".-",
		".pxi",
		".dir",
		".profile",
		".sublime-menu",
		".tpl",
		".syntax",
		".jso",
		".asp2",
		".hlsli",
		".cnf",
		".unlink",
		".1.html",
		".dproj",
		".50",
		".ini.default",
		".3-pl1",
		".sha2",
		".mt",
		".3.asp",
		".array-values",
		".vto",
		".htm~",
		".nycrc",
		".rmd",
		". T.",
		".mysql",
		".scd",
		".daniel",
		".xconf",
		".tsx",
		".20",
		".sgl",
		".y",
		".xsl",
		".tpc",
		".Includes",
		".L.jpg",
		".html.",
		".gpt",
		".detail",
		".joseph",
		".ficken.cx",
		".graphql",
		".midi",
		".nbp",
		".f4v",
		".print.shtml",
		".sitemap.xml",
		".aspx,",
		".pwi",
		".btr",
		".34",
		".hpp",
		".dvi",
		".rlib",
		".xgi",
		".pwdpl",
		".p\u200bhp",
		".vert",
		".plsql",
		".jscsrc",
		".strpos",
		".ccp",
		".v2.php",
		".nawk",
		".hip",
		".mp3",
		".ar",
		".wbmp",
		".ott",
		".frk",
		".vscodeignore",
		".myt",
		".rq",
		".trace",
		".Direct",
		".tiff",
		".JUSTFILE",
		".cfm.cfm",
		".23.html",
		".vh",
		".apsx",
		".-safety-fear",
		".sph",
		".colorbox-min.js",
		".pae",
		".bbs",
		".axs.erb",
		".easignore",
		".rg",
		".redirect",
		".jspa",
		".asp_files",
		".0",
		".43",
		".LOG",
		".TextGrid",
		".fopen",
		".oui",
		".m",
		".apl",
		".05.html",
		".readme",
		".mk.rabattlp",
		".awt",
		".plist",
		".haml",
		".launch",
		".Aspx",
		".xsh",
		".boc",
		".offline",
		".wmv",
		".njs",
		".xojo_window",
		".html7",
		".bash_aliases",
		".wsc",
		".yacc",
		".faucetdepot",
		".nth",
		".rexx",
		".xyw",
		".require-once",
		".licx",
		".fft",
		".regexp",
		".X-MAGNIFIER",
		".csc",
		".sfx",
		".hlean",
		".sps",
		".php2",
		".cppm",
		".TXT",
		".snakefile",
		".bkp",
		".AdCode",
		".ob2",
		".artnet.",
		".readfile",
		".apf",
		".html.orig",
		".tres",
		".s",
		".mkv",
		".vx",
		".swp",
		".lmi",
		".coffee",
		".rtd",
		".wpl",
		".plx",
		".06",
		".nb",
		".xbdoc",
		".yardopts",
		".command",
		".0.zip",
		".capnp",
		".ipf",
		".mss",
		".inc.php",
		".pg",
		".rzk",
		".file-put-contents",
		".dhall",
		".htmlq",
		".es.html",
		".xlt",
		".gyp",
		".pytb",
		".vm",
		".go",
		".A",
		".form",
		".vor",
		".calendar",
		".jhtm",
		".html,",
		".16",
		".mlir",
		".snippets",
		".nimble",
		".Gif",
		".caddyfile",
		".xy.php",
		".re",
		".jisonlex",
		".zcml",
		".php.bak",
		".htm",
		".7.html",
		".gms",
		".array-keys",
		".5.html",
		".p7s",
		".project",
		".webmanifest",
		".cnt",
		".wireless.action",
		".cfm.bak",
		".login",
		".stl",
		".DESC.",
		".hdl",
		".zmpl",
		".inv",
		".eh",
		".frx",
		".swd",
		".lsp",
		".com.old",
		".nomad",
		".qbl",
		".ipspot",
		".sp1",
		".vxlpub",
		".cjs",
		".wixproj",
		".master",
		".sdw",
		".gap",
		".scxml",
		".scr",
		".o",
		".ged",
		".just",
		".red",
		".join",
		".gthr",
		".phpx",
		".pac",
		".sma",
		".125.html",
		".etx",
		".rbbas",
		".inc.php3",
		".ini.bak",
		".hxsl",
		".smi",
		".license",
		".php_",
		".proj",
		".eslintignore",
		".xls",
		".cron",
		".mml",
		".images",
		".forms",
		".imp",
		".mcw",
		".resi",
		".pcss",
		".gpg",
		".suarez",
		".alhtm",
		".LassoApp",
		".ogg",
		".php3",
		".vhd",
		".BAK",
		".1x",
		".history",
		".strings",
		".links",
		".29.html",
		".buyadspace",
		".html.htm",
		".api",
		".jade",
		".toit",
		".i3",
		".vhost",
		".sublime_metrics",
		".jsonnet",
		".pornoizlee.tk",
		".corp",
		".tps",
		".wav",
		".epsi",
		".pyi",
		".sty",
		".csproj.user",
		".65",
		".fn",
		".ttf",
		".mwd",
		".dev",
		".chdir",
		".kicad_sym",
		".groovy",
		".dsl",
		".htm.bak",
		".net-print.htm",
		".zs",
		".zdat",
		".new.php",
		".pbt",
		".bhtml",
		".eco",
		".pho",
		".mel",
		".vy",
		".bsl",
		".ctl",
		".mzn",
		".html_",
		".uc",
		".09.html",
		".escript",
		".read",
		".hml",
		".members",
		".pgp",
		".nc",
		".xml.php",
		".mao",
		".wvx",
		".xtend",
		".viper",
		".bbappend",
		".mpd",
		".yy",
		".cs",
		".nlogo",
		".price",
		".ys",
		".emacs",
		".lnk",
		".sphp3",
		".pls",
		".g4",
		".watchmanconfig",
		".sha512",
		".htm.rc",
		".grace",
		".10",
		".ssf",
		".it.html",
		".31",
		".smil",
		".auk",
		".perl",
		".working",
		".tdf",
		".bck",
		".ht",
		".suo",
		".clar",
		".1.x",
		".dist",
		".62.html",
		".swg",
		".email.shtml",
		".napravlenie_DESC",
		".src",
		".ronn",
		".aspy",
		".jsb",
		".duby",
		".php.old",
		".webproj",
		".mspx",
		".ed",
		".ods",
		".0b",
		".xspec",
		".taf",
		".scandir",
		".zmodel",
		".lib",
		".wps.rtf",
		".bu",
		".xpdf",
		".vrx",
		".jsf",
		".35",
		".ebnf",
		".jnlp",
		".acgi",
		".php.txt",
		".Z",
		".bib",
		".external",
		".iss",
		".pike",
		".exp",
		".sparql",
		".das",
		".dart",
		".mjs",
		".cppobjdump",
		".ice",
		".fpp",
		".asf",
		".info.html",
		".pml",
		".apt",
		".tcl",
		".te",
		".dontcopy",
		".aj_",
		".ini.php",
		".framework",
		".sitx",
		".mms",
		".asm",
		".tsc",
		".vspscc",
		".glyphs",
		".bok",
		".sitemap.",
		".kml",
		".24",
		".weechatlog",
		".p6m",
		".14",
		".jscad",
		".gpn",
		".abap",
		".srch",
		".smf",
		".scw",
		"._docx",
		".Commerce",
		".vcf",
		".n",
		".ihtml",
		".aspx",
		".setup",
		".mumps",
		".scad",
		".tt",
		".vapi",
		".js.asp",
		".Rprofile",
		".tact",
		".dockerfile",
		".xpi",
		".elv",
		".sent-",
		".rabl",
		".MPG",
		".XLS",
		".archiv",
		".no",
		".par",
		".oxo",
		".dita",
		".skcard",
		".font",
		".bml",
		".fsproj",
		".rpgle",
		".md",
		".gto",
		".inactive",
		".shen",
		".sdoc",
		".errors",
		".cginc",
		".lnt",
		".Zip",
		".gdoc",
		".jsfl",
		".guiaweb.tk",
		".JPEG",
		".gi",
		".ebuild",
		".forth",
		".ks",
		".zhtml",
		".dpk",
		".servlet",
		".jsx",
		".purs",
		".mk",
		".sgf",
		".gpp",
		".twig",
		".textclipping",
		".www",
		".polar",
		".console",
		".all-contributorsrc",
		".containerfile",
		".nsf",
		".,",
		".wireless",
		".dlm",
		".dump",
		".od",
		".ra",
		".sublime-build",
		".exc",
		".pl",
		".sv",
		".jpg.html",
		".gnu",
		".csi",
		".emberscript",
		".dig",
		".X-OFFERS_var_DE",
		".randomhouse",
		".COM",
		".cdr",
		".vsprintf",
		".xsjslib",
		".categorias",
		".c8rc",
		".prw",
		".forget.pass",
		".tfstate",
		".rvmrc",
		".smk",
		".ccxml",
		".utf8",
		".har",
		".mv4",
		".sail",
		".htm5",
		".categories",
		".Doc",
		".banan.se",
		".lookml",
		".pd",
		".unauth",
		".xyp",
		".yyp",
		".monkey2",
		".tls",
		".nvmrc",
		".ect",
		".rsc",
		".15",
		".5.i",
		".note",
		".psd1",
		".me",
		".cn",
		".omgrofl",
		".gz",
		".hsc",
		".ascx.cs",
		".ur",
		".db",
		".wren",
		".imprimer-cadre",
		".1_stable",
		".18",
		".ftlh",
		".pvm",
		".i7x",
		".jhtml",
		".4th",
		".edit",
		".local.cfm",
		".30-i486",
		".metadata",
		".gif         ",
		".Master",
		".63",
		".mkdown",
		".cshrc",
		".ivy",
		".mbizgroup",
		".buckconfig",
		".ls",
		".mac",
		".yaml.sed",
		".sln",
		".htn",
		".js",
		".pan",
		".asp_",
		".wxs",
		".gsd",
		".hl",
		".bdsproj",
		".inc",
		"._doc",
		".X-FANCYCAT_var_DE",
		".sha256sum",
		".crx",
		".jsonl",
		".rockspec",
		".bash_history",
		".temp",
		".swf.swf",
		".reg",
		".a5w",
		".txt.gz",
		".layer",
		".flypage",
		".location.href",
		".-bouncing",
		".srw",
		".htmll",
		".es6",
		".apj",
		".scss",
		".outbound",
		".xsp.metadata",
		".toml.example",
		".66",
		".obj",
		".pir",
		".MacOS",
		".sld",
		".php.htm",
		".2.js",
		".gform",
		".emulecollection",
		".rjs",
		".X-RMA_var_DE",
		".luf",
		".frt",
		".gaml",
		".thumb.jpg",
		".plot",
		".tmac",
		".tcl.in",
		".pegjs",
		".wl",
		".01",
		".2a",
		".90",
		".texty",
		".Xml",
		".13.html",
		".w",
		".flac",
		".children",
		".Admin",
		".jbf",
		".riot",
		".dwg",
		".004.jpg",
		".ligo",
		".xhtml",
		".req",
		".lnx",
		".catalog",
		".csdef",
		".jsp.old",
		".mm",
		".action",
		".prhtm",
		".sha256",
		".vnt",
		".cs2",
		".lasso",
		".cc",
		".sidebar",
		".fancypack",
		".jis",
		".md4",
		".film",
		".axd",
		".moon",
		".puml",
		".cyp",
		".monkey",
		".master.cs",
		".ent",
		".r",
		".Jpg",
		".prefs",
		".thtml",
		".dotm",
		".adml",
		".mli",
		".prl",
		".33",
		".epub",
		".csv",
		".nasl",
		".cmd",
		".yap",
		".tese",
		".plb",
		".z",
		".gtable",
		".vmb",
		".odt",
		".phtm",
		".fxml",
		".actions",
		".registration",
		".set",
		".prep",
		".met",
		".ce",
		".fodt",
		".95",
		".3gp",
		".di",
		".htm.old",
		".faq",
		".xproc",
		".IDL",
		".2b",
		".gf",
		".HTM",
		".asd",
		".X-AOM_var_DE",
		".pht",
		".fpl",
		".fr.jsp",
		".ofl",
		".DLL",
		".old.2",
		".ASP",
		".get",
		".sp",
		".metal",
		".nut",
		".lp",
		".htmla",
		".lbx",
		".tracker.ashx",
		".hrl",
		".eliom",
		".vbproj.vspscc",
		".ini.sample",
		".wri",
		".1in",
		".xlf",
		".homepage",
		".bmp",
		".ptnx",
		".kicad_wks",
		".pfa",
		".jelly",
		".xpl",
		".rss.php",
		".bylocation",
		".pdf.pdf",
		".cshtml",
		".kv",
		".ebay",
		".skins",
		".reds",
		".asp1",
		".pdpcmd",
		".sob",
		".url",
		".qc",
		".92",
		".cw",
		".texi",
		".mint",
		".applescript",
		".bzrignore",
		".env.ci",
		".75.html",
		".conllu",
		".docz",
		".htm.htm",
		".krl",
		".ma",
		".xsd",
		".nuspec",
		".readme_var_DE",
		".don",
		".parse.errors",
		".custom",
		".count",
		".implode",
		".add.php",
		".thor",
		".psb",
		".mligo",
		".co",
		".step",
		".cts",
		".html5",
		".wma",
		".mkvi",
		".ruby",
		".cljx",
		".ch",
		". php",
		".docxml",
		".sublime-keymap",
		".bxt",
		".plc",
		".mysql-query",
		".85",
		".26.html",
		".NT2",
		".yar",
		".charset",
		".avsc",
		".png",
		".vtt",
		".dcl",
		".odp",
		".assets",
		".crc32",
		".theme",
		".cil",
		".en.htm",
		".stylelintignore",
		".napravlenie_ASC",
		".html4",
		".kwd",
		".j2",
		".last",
		".cylc",
		".scalafmt.conf",
		".aux",
		".bpl",
		".mp",
		".PS",
		".fp",
		".properties",
		".hbs",
		".shim",
		".8",
		".mkd",
		".psp",
		".resultados",
		".env.dev",
		".php.backup",
		".dotx",
		".min.js",
		".mak",
		".bicepparam",
		".php.html",
		".scenic",
		".ijm",
		".alt",
		".coverfinder",
		".htm.LCK",
		".lwp",
		".idx",
		".prev",
		".sql",
		".wax",
		".DES",
		".spc",
		".ld",
		".iframe_filtros",
		".kmz",
		".sml",
		".angelscript",
		".disabled",
		".cu",
		".txx",
		".rb",
		".gdns",
		".pmc",
		".imprimir",
		".friend",
		".gclient",
		".dct",
		".mxml",
		".em",
		".wtt",
		".mysql.txt",
		".ticket.submit",
		".calca",
		".ksh",
		".data",
		".xliff",
		".err",
		".html.txt",
		".csv.php",
		".podspec",
		".cs.pp",
		".stw",
		".advsearch",
		".lis",
		".po",
		".itcl",
		".cql",
		".sublime-theme",
		".diz",
		".map",
		".wp5",
		".ssi",
		".ashx",
		".web",
		".ml4",
		".zml",
		".vbhtml",
		".sdm",
		".ocx",
		".trigger",
		".pluginspec",
		".msg",
		".pfb",
		".xmp",
		".uot",
		".mkdn",
		".wtx",
		".flt",
		".pdf",
		".m4v",
		".page",
		".xojo_script",
		".gitkeep",
		".m4",
		".u3i",
		".emacs.desktop",
		".metadata.js",
		".php.original",
		".spacemacs",
		".texinfo",
		".vorteil",
		".copy",
		".master.vb",
		".dot",
		".ttl",
		".shop",
		".upc",
		".minid",
		".srt",
		".xqy",
		".flux",
		".hy",
		".abbrev_defs",
		".r3",
		".styl",
		".abnf",
		".imgbotconfig",
		".pt",
		".rdoc",
		".oxygene",
		".mps",
		".xbm",
		".site",
		".wikitext",
		".prev_next",
		".act",
		".03.html",
		".[file",
		".com_Backup_",
		".cart",
		".pazderski.us",
		".nsi",
		".nginx",
		".ram",
		".ql",
		".kdl",
		".exe,",
		".roc",
		".ws",
		".nit",
		".wm",
		".preg-match",
		".vxml",
		".hdb",
		".ui",
		".aspp",
		".rxml",
		".groupproj",
		".w3x",
		".session-start",
		".21",
		".in",
		".wxl",
		".m4a",
		".m3",
		".ditaval",
		".ring",
		".builder",
		".s.html",
		".lue",
		".zprofile",
		".bashrc",
		".orig",
		".fmt",
		".pony",
		".28.html",
		".oz",
		".opml",
		".Web",
		".kicad_mod",
		".sxw",
		".rbx",
		".cbl",
		".KB",
		".4-all-languages",
		".pb",
		".creole",
		".jl",
		".3m",
		".asy",
		".vue",
		".build",
		".thy",
		".ptr",
		".smt2",
		".zig",
		".sema",
		".zrtf",
		".htmlprint",
		".ad.php",
		".git",
		".davis",
		".browser",
		".sexp",
		".nodemonignore",
		".nr",
		".00.html",
		".ss",
		".2",
		".tmux",
		".sig",
		".ort",
		".Php",
		".55.html",
		".textsearch",
		".rsx",
		".bfhtm",
		".vcl",
		".ro",
		".fr.html",
		".45.html",
		".wit",
		".OutJob",
		".nsh",
		".job",
		".18.html",
		".maninfo",
		".boom",
		".21.html",
		".rzn",
		".kshrc",
		".self",
		".axml",
		".cms",
		".ihmtl",
		".ltx",
		".yxx",
		".htmlhintrc",
		".esp",
		".htlm",
		".ecr",
		".sublime-commands",
		".7.js",
		".com,",
		".OLD",
		".pbtxt",
		".1c",
		".2.tmp",
		".gnus",
		".csproj.webinfo",
		".jspre",
		".csp",
		".num",
		".ant",
		".sh.in",
		".at.html",
		".sfproj",
		".move",
		".phps",
		".nikon",
		".sci",
		".doc",
		".gtl",
		".xzap",
		".htpasswd",
		".env.local",
		".hb",
		".ris",
		".jtd",
		".cuh",
		".fp7",
		".07.html",
		".dxf",
		".mno",
		".pig",
		".Org.sln",
		".vsixmanifest",
		".mdx",
		".kql",
		".dll",
		".jrtf",
		".artdeco",
		".yml.mysql",
		".backup",
		".sis",
		".js2",
		".rl",
		".terminal",
		".wp",
		".pmod",
		".z3",
		".religo",
		".resx",
		".sms",
		".jarvis",
		".php.php",
		".old.htm",
		".jpg]",
		".12",
		".glslv",
		".25",
		".UNX",
		".uof",
		".xojo_menu",
		".rabattlp",
		".section",
		".scalafix.conf",
		".geom",
		".vba",
		".il",
		".resource",
		".tgz",
		".fdxt",
		".pem",
		".99",
		".bz",
		".tag",
		".2.swf",
		".grxml",
		".gitmodules",
		".brd",
		".ebp",
		".xspf",
		".afm",
		".linq",
		".ceylon",
		".trelby",
		".spec",
		".p7b",
		".html_var_DE",
		".csx",
		".01-10",
		".cssd",
		".jflex",
		".nwp",
		".HTML",
		".15.html",
		".footer",
		".smithy",
		".A.",
		".cookie.js",
		".plt",
		".gtpl",
		".code-workspace",
		".ispc",
		".MK",
		".JSON-tmLanguage",
		".xml.gz",
		".kutxa.net-en",
		".gn",
		".nims",
		".tm",
		".per",
		".csh",
		".com.htm",
		".viewpage__10",
		".ahkl",
		".bmx",
		".lpr",
		".yaml",
		".new",
		".psgi",
		".art",
		".coffee.md",
		".nf",
		".sht",
		".workflow",
		".index",
		".core",
		".robot",
		".mako",
		".open",
		".doc.doc",
		".graphqls",
		".gbo",
		".md5",
		".ste",
		".opencl",
		".gsite",
		".tmd",
		".fx",
		".access.login",
		".srs",
		".auto-changelog",
		".kts",
		".gni",
		".noon",
		".htc",
		".bash",
		".205.html",
		".dyn",
		".support",
		".swf.LCK",
		".gleam",
		".ktm",
		".jtp",
		".jar",
		".dhtml",
		".env.development",
		".hold",
		".vwr",
		".dll.config",
		".award",
		".aug",
		".3.html",
		".Asp",
		".settings",
		".gbr",
		".nix",
		".pd_lua",
		".MPEG",
		".tml",
		".webinfo",
		".tsp",
		".ascx",
		".pptx",
		".env.test",
		".rbfrm",
		".mc_id",
		".gml",
		".vstemplate",
		".lng",
		".mid",
		".news",
		".avdl",
		".sublime_session",
		".asc",
		".href",
		".g",
		".restrictor.log",
		".ap",
		".rpt",
		".pm6",
		".08-2009",
		".google",
		".lisp",
		".jsonc",
		".html]",
		".sla.gz",
		".xojo_report",
		".pks",
		".ash",
		".lds",
		".nqp",
		".ico",
		".log",
		".c.html",
		".prolog",
		".ZIP",
		".cake",
		".mobi",
		".jpf",
		".log2",
		".edgeql",
		".tpl.php",
		".31.html",
		".xq",
		".4DForm",
		".new.htm",
		".v",
		".volt",
		".itk",
		".vcxproj",
		".geo.xml",
		".7-pl1",
		".h.in",
		".mysql-result",
		".gcode",
		".lslp",
		".phphp",
		".inc.html",
		".bowerrc",
		".26",
		".sfw",
		".nss",
		".exrc",
		".Static",
		".utxt",
		".carbon",
		".unx",
		".ALT",
		".PrjPCB",
		".cnm",
		".knt",
		".ux",
		".INI",
		".recherche",
		".popup",
		".TTF",
		".0.pdf",
		".xsp",
		".scc",
		".2.html",
		".sc",
		".fs",
		".wpw",
		".vw",
		".cmake.in",
		".17",
		".objdump",
		".clixml",
		".9.html",
		".sam",
		".bsp",
		".rec.html",
		".cypher",
		".msi",
		".sublime-macro",
		".X-AFFILIATE",
		".css.php",
		".asn1",
		".xml",
		".tfvars",
		".zw",
		".3x",
		".sisx",
		".ascii",
		".edu",
		".zig.zon",
		".NET",
		".local",
		".2-rc1",
		".shproj",
		".f",
		".64",
		".php.inc",
		".kid",
		".sublime-snippet",
		".home",
		".gypi",
		".gst",
		".mtml",
		".glade",
		".jad",
		".ex",
		".js.erb",
		".error",
		".buscar",
		".dmg",
		".90.html",
		".dbml",
		".rest.txt",
		".mk.gutschein",
		".wn",
		".xhtml5",
		".xc",
		".CPP",
		".mkii",
		".json",
		".tpb",
		".at",
		".5.php",
		".pmo",
		".nodos",
		".ak",
		".asp.old",
		".do",
		".torrent",
		".list",
		".esdl",
		".rbxs",
		".odin",
		".srf",
		".awp",
		".nu",
		".malesextoys.us",
		".babelrc",
		".wps",
		".rbres",
		".rktl",
		".0--DUP.htm",
		".dmb",
		".god",
		".pact",
		"._._order",
		".vcs",
		".demo",
		".ooc",
		".none",
		".ixx",
		".R",
		".rnh",
		".sas",
		".eit",
		".jsp",
		".cpt",
		".as\u200bp",
		".cx",
		".aquery",
		".wmf",
		".beta",
		".BTM",
		".rsh",
		".blade",
		".story",
		".tool",
		".gvimrc",
		".com.php",
		".asset",
		".opal",
		".jnp",
		".application",
		".dpj",
		".pld",
		".desktop",
		".toml",
		".prettierrc",
		".T.A",
		".appodeal",
		".pck",
		".captcha",
		".vhs",
		".sw",
		".LOG.new",
		".csl",
		".xdc",
		".dpr",
		".htm2",
		".split",
		".janet",
		".maxpat",
		".d",
		".7_0_A",
		".fshader",
		".cer",
		".vim",
		".ni",
		".marko",
		".pgsql",
		".wsd",
		".soe",
		".decls",
		".fun",
		".45",
		".aspg",
		".sgt",
		".sco",
		".lzh",
		".tu",
		".awk",
		".asax.vb",
		".tim",
		".gko",
		".cfx",
		".cls",
		".shader",
		".p3p",
		".kokuken",
		".4gl",
		".cproject",
		".dms",
		".filesize",
		".tac",
		".iml",
		".01-L.jpg",
		".pimx",
		".dsp",
		".ads",
		".sieve",
		".thm",
		".Services",
		".m3u8",
		".hu",
		".system",
		".html,404",
		".L.",
		".lasso9",
		".aspx_files",
		".eye",
		".user",
		".html_files",
		".pylintrc",
		".gmi",
		".psc",
		".staging",
		".cvsignore",
		".cljc",
		".erl",
		".se.php",
		".nl.html",
		".jspx",
		".cache",
		".desktop.in",
		".mgi",
		".ical",
		".csshandler.ashx",
		".trg",
		".rebol",
		".snippet",
		".preview",
		".js,",
		".udf",
		".upd",
		".hcl",
		".Justfile",
		".tern-project",
		".LCK",
		".C.",
		".tsv",
		".bdsgroup",
		".html.bak",
		".garcia",
		".old3",
		".crwl",
		".asmx",
		".sqlite",
		".results",
		".rss_homes",
		".ase",
		".d2",
		".mcfunction",
		".rego",
		".8xp.txt",
		".viminfo",
		".19.html",
		".x",
		".video",
		".w3m",
		".mcr",
		".depproj",
		".html.eex",
		".gdnlib",
		".data_",
		".babelignore",
		".contrib",
		".txt.php",
		".htx",
		".08.html",
		".ftn",
		".paul",
		".devcontainer.json",
		".Acquisition",
		".leex",
		".mbox",
		".d2w",
		".dats",
		".rbs",
		".php",
		".update",
		".mata",
		".jnl",
		".lhs",
		".php.",
		".vtl",
		".02",
		".csproj",
		".ldml",
		".simplexml-load-file",
		".grt",
		".ddl",
		".xquery",
		".lp2",
		".gdshaderinc",
		".3in",
		".uno",
		".storyboard",
		".del",
		".sublime-completions",
		".php_old",
		".en.html",
		".sds",
		".a",
		".vhi",
		".djs",
		".hx",
		".textproto",
		".asa",
		".rpm",
		".INC",
		".dlg",
		".ny",
		".inf",
		".MLD",
		".pop_3D_viewer",
		".zzq",
		".njx",
		".al",
		".atom",
		".hlsl",
		".ncl",
		".txt.txt",
		".eng",
		".asax.resx",
		".Hxx",
		".pkgproj",
		".wdl",
		".rex",
		".mawk",
		".sjs",
		".gtmpl",
		".zip.php",
		".php\u200e",
		".pmk",
		".agda",
		".awm",
		".bna",
		".fdml",
		".X-FANCYCAT",
		".Cfm",
		".btd",
		".click",
		".aty",
		".16.html",
		".mmap",
		".cod",
		".hql",
		".inc.js",
		".net-en",
		".praat",
		".whiley",
		".sbl",
		".print",
		".include-once",
		".includes",
		".dxb",
		".bean",
		".Email",
		".mag",
		".spin",
		".gp",
		".nz",
		".sqlrpgle",
		".mermaid",
		".rhtml",
		".100.html",
		".curry",
		".jst",
		".p6",
		".xaml",
		".swcrc",
		".sfd",
		".TFM",
		".ih",
		".el",
		".eq",
		".mq5",
		".5-pl1",
		".bi",
		".PDF",
		".star",
		".cat.php",
		".bats",
		".touch.action",
		".cpp-objdump",
		".Pdf",
		".fxh",
		".9C",
		".ngloss",
		".ino",
		".bak.php",
		".com_files",
		".jsd",
		".eam.fs",
		".glsl",
		".irclog",
		".dat",
		".svx",
		".vhw",
		".builds",
		".dtd",
		".1a",
		".mpl",
		".npmrc",
		".lidr",
		".slang",
		".tpl.html",
		".6pl",
		".vht",
		".home.test",
		".pprx",
		".pgsql.txt",
		".act.php",
		".r.",
		".mir",
		".ihya",
		".CXX",
		".irbrc",
		".PRJ",
		".imprimir-marco",
		".scpt",
		".xslx",
		".gpb",
		".apk",
		".mpg",
		".openbsd",
		".txt.html",
		".W32",
		".bloonset",
		".xpm",
		".img",
		".xml.dist",
		".mysql-pconnect",
		".partfinder",
		".mell",
		".p6l",
		".divx",
	}

	// Generate base hash once
	baseHash := GenerateHashFromContent(content, 5)

	// Generate options for each extension
	for _, ext := range extensions {
		filename := m.generateUniqueFilename(currentDir, baseHash, ext, content)
		options = append(options, filename)
	}

	return options
}

// generateUniqueFilename creates a unique filename by handling collisions
func (m *Manager) generateUniqueFilename(currentDir, baseHash, ext, content string) string {
	filename := fmt.Sprintf("ch_%s%s", baseHash, ext)
	fullPath := filepath.Join(currentDir, filename)

	// If file doesn't exist, return the original
	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		return filename
	}

	// Check if any files exist with the same base pattern (ch_<baseHash>)
	pattern := fmt.Sprintf("ch_%s", baseHash)
	if m.hasFilesWithPattern(currentDir, pattern) {
		// Try different substrings of content-based hash
		for offset := 1; offset <= 10; offset++ {
			newHash := GenerateHashFromContentWithOffset(content, 5, offset)
			filename = fmt.Sprintf("ch_%s%s", newHash, ext)
			fullPath = filepath.Join(currentDir, filename)

			if _, err := os.Stat(fullPath); os.IsNotExist(err) {
				return filename
			}
		}

		// If still colliding, add a numeric suffix
		for counter := 1; counter <= 999; counter++ {
			filename = fmt.Sprintf("ch_%s_%d%s", baseHash, counter, ext)
			fullPath = filepath.Join(currentDir, filename)

			if _, err := os.Stat(fullPath); os.IsNotExist(err) {
				return filename
			}
		}
	}

	return filename
}

// hasFilesWithPattern checks if any files exist with the given pattern
func (m *Manager) hasFilesWithPattern(currentDir, pattern string) bool {
	files, err := os.ReadDir(currentDir)
	if err != nil {
		return false
	}

	for _, file := range files {
		if !file.IsDir() && strings.HasPrefix(file.Name(), pattern) {
			return true
		}
	}
	return false
}

// getAllFilesInCurrentDir returns all files in the current directory and subdirectories
func (m *Manager) getAllFilesInCurrentDir() ([]string, error) {
	currentDir, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("failed to get current directory: %v", err)
	}

	// Get absolute path for shallow check
	absCurrentDir, err := filepath.Abs(currentDir)
	if err != nil {
		return nil, fmt.Errorf("failed to get absolute path: %v", err)
	}

	// Check if this directory should be loaded shallowly
	isShallow := config.IsShallowLoadDir(m.state.Config, absCurrentDir)

	var files []string

	err = filepath.WalkDir(currentDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil // Skip files we can't access
		}

		// Skip the root directory itself
		if path == currentDir {
			return nil
		}

		// Get relative path from current directory
		relPath, err := filepath.Rel(currentDir, path)
		if err != nil {
			return nil // Skip if we can't get relative path
		}

		// For shallow directories, only include direct children (depth 1)
		if isShallow {
			depth := strings.Count(relPath, string(filepath.Separator))
			if d.IsDir() && depth > 0 {
				// Skip subdirectories beyond depth 1
				return filepath.SkipDir
			}
			if !d.IsDir() && depth > 0 {
				// Skip files beyond depth 1
				return nil
			}
		}

		// Skip version control directories but allow other hidden files/directories for export
		if d.IsDir() && (filepath.Base(relPath) == ".git" || filepath.Base(relPath) == ".svn" || filepath.Base(relPath) == ".hg") {
			return filepath.SkipDir
		}

		// Only include files, not directories
		if !d.IsDir() {
			files = append(files, relPath)
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to walk directory: %v", err)
	}

	return files, nil
}

// AddRecentlyCreatedFile adds a file to the recently created files list
// Keeps the list limited to the last 10 files for performance
func (m *Manager) AddRecentlyCreatedFile(filePath string) {
	// Convert to relative path if in current directory
	if currentDir, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(currentDir, filePath); err == nil && !strings.HasPrefix(rel, "..") {
			filePath = rel
		}
	}

	// Remove duplicates and add to front
	var updatedFiles []string
	updatedFiles = append(updatedFiles, filePath)

	for _, existing := range m.state.RecentlyCreatedFiles {
		if existing != filePath && len(updatedFiles) < 10 {
			updatedFiles = append(updatedFiles, existing)
		}
	}

	m.state.RecentlyCreatedFiles = updatedFiles
}

// extractLoadedFilesFromHistory extracts all files that have been loaded from the chat history
// Returns them in reverse chronological order (most recently loaded first)
func (m *Manager) extractLoadedFilesFromHistory() []string {
	var loadedFiles []string
	seen := make(map[string]bool)

	// Go through chat history in reverse order to prioritize more recent files
	for i := len(m.state.ChatHistory) - 1; i >= 0; i-- {
		entry := m.state.ChatHistory[i]

		if entry.User != "" {
			// Check for loaded content patterns
			if strings.Contains(entry.User, "File: ") || strings.Contains(entry.User, "loaded: ") {
				lines := strings.Split(entry.User, "\n")
				for _, line := range lines {
					if strings.HasPrefix(line, "File: ") {
						filePath := strings.TrimPrefix(line, "File: ")
						filePath = strings.TrimSpace(filePath)
						if filePath != "" && !seen[filePath] {
							// Check if file still exists in current directory
							if m.fileExistsInCurrentDir(filePath) {
								loadedFiles = append(loadedFiles, filePath)
								seen[filePath] = true
							}
						}
					} else if strings.HasPrefix(line, "loaded: ") {
						loadedContent := strings.TrimPrefix(line, "loaded: ")
						// Split by comma and process each file
						files := strings.Split(loadedContent, ", ")
						for _, file := range files {
							file = strings.TrimSpace(file)
							if file != "" && !seen[file] {
								// Check if file still exists in current directory
								if m.fileExistsInCurrentDir(file) {
									loadedFiles = append(loadedFiles, file)
									seen[file] = true
								}
							}
						}
					}
				}
			}
		}
	}

	return loadedFiles
}

// fileExistsInCurrentDir checks if a file exists in the current directory structure
func (m *Manager) fileExistsInCurrentDir(filePath string) bool {
	currentDir, err := os.Getwd()
	if err != nil {
		return false
	}

	// Try both as relative path and full path from current directory
	fullPath := filepath.Join(currentDir, filePath)
	if _, err := os.Stat(fullPath); err == nil {
		return true
	}

	// Also try as absolute path if it starts with current directory
	if filepath.IsAbs(filePath) && strings.HasPrefix(filePath, currentDir) {
		if _, err := os.Stat(filePath); err == nil {
			return true
		}
	}

	return false
}

// getLoadedContentForHistoryEntry attempts to retrieve the actual loaded file content
// for a history entry that contains "loaded: ..." by matching it with the corresponding message
func (m *Manager) getLoadedContentForHistoryEntry(historyEntry types.ChatHistory) string {
	// Find the corresponding message in the chat messages that contains the actual content
	// The loaded content should be in a message that was added around the same time

	// Look for user messages that contain "File: " patterns (actual loaded content)
	for _, message := range m.state.Messages {
		if message.Role == "user" && (strings.Contains(message.Content, "File: ") || strings.Contains(message.Content, "\nFile: ")) {
			// Check if this message content contains files mentioned in the history entry
			if m.messageContainsLoadedFiles(message.Content, historyEntry.User) {
				return message.Content
			}
		}
	}

	return "" // Return empty if we can't find the actual content
}

// messageContainsLoadedFiles checks if a message content contains files mentioned in a "loaded: ..." history entry
func (m *Manager) messageContainsLoadedFiles(messageContent, historyEntry string) bool {
	if !strings.HasPrefix(historyEntry, "loaded: ") {
		return false
	}

	// Extract file list from "loaded: file1, file2, ..."
	loadedFilesList := strings.TrimPrefix(historyEntry, "loaded: ")
	files := strings.Split(loadedFilesList, ", ")

	// Check if the message content contains references to these files
	matchCount := 0
	for _, file := range files {
		file = strings.TrimSpace(file)
		if file != "" {
			// Look for "File: <filename>" pattern in the message content
			filePattern := "File: " + file
			if strings.Contains(messageContent, filePattern) {
				matchCount++
			}
		}
	}

	// Consider it a match if we find references to at least half of the loaded files
	// (to handle cases where some files might have been deleted or renamed)
	return len(files) > 0 && matchCount >= (len(files)+1)/2
}

// cleanupLoadedContent removes excessive newlines from loaded file content for cleaner exports
func (m *Manager) cleanupLoadedContent(content string) string {
	// Remove excessive trailing newlines that loadTextFile adds
	content = strings.TrimRight(content, "\n")

	// Replace multiple consecutive newlines (more than 2) with just 2 newlines
	// This preserves intentional spacing while removing excessive gaps
	lines := strings.Split(content, "\n")
	var cleanedLines []string
	emptyLineCount := 0

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			emptyLineCount++
			// Allow max 2 consecutive empty lines
			if emptyLineCount <= 2 {
				cleanedLines = append(cleanedLines, line)
			}
		} else {
			emptyLineCount = 0
			cleanedLines = append(cleanedLines, line)
		}
	}

	return strings.Join(cleanedLines, "\n")
}
