package types

import "encoding/json"

// BaseURLValue can be either a string or a list of strings
type BaseURLValue struct {
	Single string
	Multi  []string
}

// UnmarshalJSON handles both string and []string for BaseURL
func (b *BaseURLValue) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		b.Single = str
		b.Multi = nil
		return nil
	}

	var arr []string
	if err := json.Unmarshal(data, &arr); err == nil {
		b.Single = ""
		b.Multi = arr
		return nil
	}

	return json.Unmarshal(data, &str)
}

// IsMulti returns true if BaseURL has multiple values
func (b *BaseURLValue) IsMulti() bool {
	return len(b.Multi) > 0
}

// GetURLs returns the URLs as a slice
func (b *BaseURLValue) GetURLs() []string {
	if b.IsMulti() {
		return b.Multi
	}
	if b.Single != "" {
		return []string{b.Single}
	}
	return []string{}
}

// ChatMessage represents a single chat message
type ChatMessage struct {
	Role     string            `json:"role"`
	Content  string            `json:"content"`
	ImageIDs []string          `json:"image_ids,omitempty"`
	Images   []ImageAttachment `json:"-"` // Resolved only for provider requests.
}

// CompressionRecord represents a single compression point in a session.
// The full ChatHistory is never mutated by compression; instead the
// active Messages slice is rebuilt to contain the summary plus any turns
// after ThroughIndex. This keeps exports, search, and session files
// backward compatible while reducing token usage for provider requests.
type CompressionRecord struct {
	Time         int64  `json:"time"`
	ThroughIndex int    `json:"through_index"`
	Summary      string `json:"summary"`
	Platform     string `json:"platform"`
	Model        string `json:"model"`
}

// ChatHistory represents a chat exchange entry
type ChatHistory struct {
	Time            int64    `json:"time"`
	User            string   `json:"user"`
	Bot             string   `json:"bot"`
	Platform        string   `json:"platform"`
	Model           string   `json:"model"`
	Context         string   `json:"context,omitempty"`
	ReasoningEffort string   `json:"reasoning_effort,omitempty"`
	ImageIDs        []string `json:"image_ids,omitempty"`
}

// Platform represents an AI platform configuration
type Platform struct {
	Name                     string            `json:"name"`
	BaseURL                  BaseURLValue      `json:"base_url"`
	EnvName                  string            `json:"env_name"`
	Models                   PlatformModels    `json:"models"`
	Headers                  map[string]string `json:"headers"`
	ModelsDevProvider        string            `json:"models_dev_provider,omitempty"`
	ReasoningEffortTransport string            `json:"reasoning_effort_transport,omitempty"`
	ImageInput               *bool             `json:"image_input,omitempty"` // Endpoint override; nil uses built-in transport support.
}

// PlatformModels contains model endpoint configuration
type PlatformModels struct {
	URL      string            `json:"url"`
	JSONPath string            `json:"json_name_path"`
	Headers  map[string]string `json:"headers"`
}

// ReasoningEffortOverride selects an automatic reasoning effort for models
// matching Pattern. Rules are evaluated in order; "default" means omit the
// reasoning_effort request parameter.
type ReasoningEffortOverride struct {
	Pattern string `json:"pattern"`
	Effort  string `json:"effort"`
}

// Config holds application configuration
type Config struct {
	OpenAIAPIKey        string              `json:"openai_api_key,omitempty"`
	DefaultModel        string              `json:"default_model,omitempty"`
	CurrentModel        string              `json:"current_model,omitempty"`
	CurrentBaseURL      string              `json:"current_base_url,omitempty"`
	SystemPrompt        string              `json:"system_prompt,omitempty"`
	ExitKey             string              `json:"exit_key,omitempty"`
	ModelSwitch         string              `json:"model_switch,omitempty"`
	EditorInput         string              `json:"editor_input,omitempty"`
	ClearHistory        string              `json:"clear_history,omitempty"`
	HelpKey             string              `json:"help_key,omitempty"`
	ExportChat          string              `json:"export_chat,omitempty"`
	Backtrack           string              `json:"backtrack,omitempty"`
	WebSearch           string              `json:"web_search,omitempty"`
	ShowSearchResults   bool                `json:"show_search_results,omitempty"`
	NumSearchResults    int                 `json:"num_search_results,omitempty"`
	SearchCountry       string              `json:"search_country,omitempty"`
	SearchLang          string              `json:"search_lang,omitempty"`
	ScrapeURL           string              `json:"scrape_url,omitempty"`
	CopyToClipboard     string              `json:"copy_to_clipboard,omitempty"`
	QuickCopyLatest     string              `json:"quick_copy_latest,omitempty"`
	LoadFiles           string              `json:"load_files,omitempty"`
	ImageControl        string              `json:"image_control,omitempty"`
	ImageMaxSizeMB      int                 `json:"image_max_size_mb,omitempty"`
	ImageMaxTotalSizeMB int                 `json:"image_max_total_size_mb,omitempty"`
	AnswerSearch        string              `json:"answer_search,omitempty"`
	PlatformSwitch      string              `json:"platform_switch,omitempty"`
	CodeDump            string              `json:"code_dump,omitempty"`
	ShellRecord         string              `json:"shell_record,omitempty"`
	ShellOption         string              `json:"shell_option,omitempty"`
	ShellRecordSilent   string              `json:"shell_record_silent,omitempty"`
	MultiLine           string              `json:"multi_line,omitempty"`
	PreferredEditor     string              `json:"preferred_editor,omitempty"`
	CurrentPlatform     string              `json:"current_platform,omitempty"`
	AllModels           string              `json:"all_models,omitempty"`
	MuteNotifications   bool                `json:"mute_notifications,omitempty"`
	EnableSessionSave   bool                `json:"enable_session_save"`
	SaveAllSessions     bool                `json:"save_all_sessions,omitempty"`
	ShallowLoadDirs     []string            `json:"shallow_load_dirs,omitempty"`
	ShowThinking        bool                `json:"show_thinking"`
	SlowModelPatterns   []string            `json:"slow_model_patterns,omitempty"`
	IsPipedOutput       bool                `json:"-"` // Runtime detection, not from config file
	Platforms           map[string]Platform `json:"platforms,omitempty"`
	ExplicitBoolFields  map[string]bool     `json:"-"`

	// AI-generated filename suggestion settings (used by !e export flow)
	AINameEnable         bool   `json:"ai_name_enable,omitempty"`
	AINameCharThreshold  int    `json:"ai_name_char_threshold,omitempty"`
	AINameCount          int    `json:"ai_name_count,omitempty"`
	AINameTimeoutSeconds int    `json:"ai_name_timeout_seconds,omitempty"`
	AINamePrompt         string `json:"ai_name_prompt,omitempty"`

	// Reasoning effort controls (sent as root-level chat-completions
	// reasoning_effort when the active model supports it). Empty means
	// omit the parameter and preserve the provider default.
	ReasoningEffort          string                    `json:"reasoning_effort,omitempty"`
	ReasoningEffortSwitch    string                    `json:"reasoning_effort_switch,omitempty"`
	ReasoningEffortOverrides []ReasoningEffortOverride `json:"reasoning_effort_overrides,omitempty"`

	// Compression controls. The interactive command compresses the active
	// conversation into a summary that replaces the runtime Messages slice
	// (the full ChatHistory is preserved). CompressMinTokens is the
	// minimum token count in the active Messages before !z will fire.
	CompressHistory   string `json:"compress_history,omitempty"`
	CompressMinTokens int    `json:"compress_min_tokens,omitempty"`

	// Models.dev metadata cache controls. The catalog is fetched
	// on-demand for reasoning, image, and compression capability actions and cached
	// under ~/.ch/cache/. Disabled users fall back to unverified values.
	ModelsDevEnabled      bool `json:"models_dev_enabled"`
	ModelsDevRefreshHours int  `json:"models_dev_refresh_hours,omitempty"`
}

// ExportEntry represents a single entry in the JSON export
type ExportEntry struct {
	Platform        string `json:"platform"`
	ModelName       string `json:"model_name"`
	UserPrompt      string `json:"user_prompt"`
	BotResponse     string `json:"bot_response"`
	Timestamp       int64  `json:"timestamp"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// ChatExport represents the complete JSON export structure
type ChatExport struct {
	ExportedAt int64         `json:"exported_at"`
	Entries    []ExportEntry `json:"entries"`
}

// SessionCharge keeps the original cost when known, or usage for later pricing.
type SessionCharge struct {
	USD        *float64 `json:"usd,omitempty"`
	Estimated  bool     `json:"estimated,omitempty"`
	Platform   string   `json:"platform,omitempty"`
	Model      string   `json:"model,omitempty"`
	Input      int64    `json:"input,omitempty"`
	Output     int64    `json:"output,omitempty"`
	Cached     *int64   `json:"cached,omitempty"`
	CacheWrite *int64   `json:"cache_write,omitempty"`
	Reasoning  *int64   `json:"reasoning,omitempty"`
}

// SessionFile represents a persistent session state saved to disk
type SessionFile struct {
	Timestamp               int64               `json:"timestamp"`
	Platform                string              `json:"platform"`
	Model                   string              `json:"model"`
	BaseURL                 string              `json:"base_url"`
	ChatHistory             []ChatHistory       `json:"messages"`
	Charges                 []SessionCharge     `json:"charges,omitempty"`
	ReasoningEffort         string              `json:"reasoning_effort,omitempty"`
	ReasoningEffortExplicit bool                `json:"reasoning_effort_explicit,omitempty"`
	Compressions            []CompressionRecord `json:"compressions,omitempty"`
	Images                  []ImageAttachment   `json:"images,omitempty"`
	ImagesOff               bool                `json:"images_off,omitempty"`
	SourceFile              string              `json:"-"`
}

// AppState holds the application's runtime state
type AppState struct {
	Config                  *Config
	Messages                []ChatMessage
	ChatHistory             []ChatHistory
	RecentlyCreatedFiles    []string
	IsStreaming             bool
	StreamingCancel         func()
	IsExecutingCommand      bool
	CommandCancel           func()
	SessionStartTime        int64 // Tracks when the current session started for consistent filename
	SessionFilePath         string
	ReasoningEffort         string // Configured/session preference before per-model overrides; "" = omit
	ReasoningEffortExplicit bool   // A CLI or !r choice takes precedence over model-pattern defaults
	Compressions            []CompressionRecord
	Images                  []ImageAttachment
	ImagesOff               bool
}
