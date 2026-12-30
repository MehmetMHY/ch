# AGENTS.md

Guidance for AI agents working in this repository.

## Project Overview

`ch` is a Go CLI for interacting with AI providers from the terminal. It supports direct prompts, interactive chat, provider/model switching, file loading, URL scraping, web search, shell session capture, chat export, session continuation, piped stdin input, codedump generation, token counting, and OCR-based image text extraction.

Primary entry points:

- `cmd/ch/main.go` - CLI flag parsing, direct mode, interactive command dispatch.
- `internal/config/config.go` - default config, config file loading, environment overrides.
- `internal/config/util.go` - config utility helpers (temp dir, cache dir, shallow load dir checks).
- `internal/platform/platform.go` - provider client initialization, model listing, streaming/non-streaming requests, reasoning-effort resolution.
- `internal/platform/stats.go` - request accounting, opt-in verbose output, heuristic text-token fallback, Models.dev USD pricing, and aligned stderr rendering. `StatsLabelWidth` also aligns `/state`; `RunCostSummary` reports process totals. `stats_test.go` covers changing availability, pricing, cancellation, auxiliary concurrency, quiet cache-only accounting, and output formatting.
- `internal/platform/modelsdev.go` - Models.dev metadata client: fetches and caches `api.json` under `~/.ch/cache/`, resolves provider/model capabilities for reasoning, native images, compression context limits, and optional verbose pricing. On-demand only.
- `internal/chat/chat.go` - chat history, sessions, export logic (including `selectExportFilename` and `SelectExportFilename` for the `>custom` filename picker), backtracking.
- `internal/chat/util.go` - chat utility helpers (hashing, content manipulation, `SanitizeCustomFilename`).
- `internal/ui/ui.go` - terminal helpers, file loading, scraping, web search, clipboard, fzf flows (including `FzfSelectWithCustom` for the `>custom` filename picker), and inline prompt helpers.
- `internal/ui/scrape_save.go` - generated text-file naming and collision-safe saving for the optional CLI `-s --save` flow.
- `internal/ui/commands.go` - shared command-alias catalog and resolution for dispatch and help, including slash-only full names.
- `internal/ui/util.go` - editor launch helper with fallback.
- `internal/ui/youtube.go` - SRT subtitle compaction for YouTube scrapes (strips cue numbers, milliseconds, blank lines; preserves `>>` speaker markers).

YouTube scraping captures yt-dlp stderr for metadata errors and subtitle failures. Both yt-dlp invocations explicitly select Node.js (`--js-runtimes node`) and enable the GitHub EJS remote component (`--remote-components ejs:github`). Node.js 22+ is required. Subtitle requests include manual and auto-generated English tracks (`en.*,en`) in SRT format. If multiple tracks are returned, `selectEnglishSubtitle` prefers `en`, then `en-orig`, then other English variants, with stable ordering. Subtitle failures preserve metadata and print `Subtitles unavailable` with the diagnostic (including HTTP 429), rather than silently leaving an empty section. Missing/empty English SRT subtitles are reported explicitly. Subtitle downloads use an isolated temporary subdirectory that is removed on success or failure, including partial files. `internal/ui/youtube_test.go` uses a fake yt-dlp executable and temporary homes to cover argument construction, track selection, failure paths, and cleanup without network access.

YouTube troubleshooting: metadata and subtitles are requested separately, so metadata can succeed while subtitle retrieval is rate-limited with HTTP 429. Node.js and the EJS solver can address JavaScript challenges, but do not bypass rate limits or guarantee captions exist. The EJS remote component is downloaded from GitHub when needed. The README documents Node.js 22+, GitHub access, and the distinction between EJS failures and HTTP 429.

- `internal/ui/ocr_cgo.go` - Tesseract OCR image-to-text extraction (CGO builds only).
- `internal/ui/ocr_nocgo.go` - OCR stub for non-CGO builds (e.g., Android).
- `internal/ui/images.go` - structured chat loading: native local image capture, bounded reads, OCR from captured bytes when image sending is off, and existing text extraction for other formats. Print-only utilities still use `LoadFileContent` and OCR.
- `internal/chat/images.go` - image context loads, request-time resolution of enabled images, and pruning images after backtracking.
- `internal/platform/images.go` - endpoint image transport checks and multipart chat-completions request construction.
- `pkg/types/images.go` - captured image records, MIME/size validation, and structured load results.
- `pkg/types/types.go` - shared config/state/platform types.
- `install.sh` - install/build/test/version maintenance script.
- `.install_test.sh` - self-contained script that tests the real `curl | bash` installer on a clean Ubuntu image via Docker (embedded Dockerfile, no build context).
- The install test's `print_result` helper sizes both borders to the full PASS/FAIL message width and centers the heading, including Docker build failures and install/verification failures.
- `docs/` - static website files (HTML, CSS, JS, assets).
- `docs/run.py` - local static website server with browser launch and Ctrl+C/Ctrl+D cleanup handling.
- `docs/js/terminal-demo.js` - animated multi-scene terminal preview on the landing page.
- `docs/js/projects.js` - GitHub star counts for the landing page Projects cards (cached in `localStorage`).
- `README.md` - user-facing feature and usage documentation.

## Safety Rules

- Do not touch the user's real `~/.ch` during tests or manual CLI checks.
- For any test or command that can load config, save sessions, clear temp files, or create history, set `HOME` and `USERPROFILE` to a temp directory.
- Never run `ch --clear`, uninstall commands, or installer uninstall paths against the real home directory.
- Do not run commands that require real API keys unless explicitly asked. Prefer tests that unset provider keys and use temp homes.
- The CLI can call paid third-party APIs. Avoid live provider calls in tests.
- The installer may install system packages. Do not run install flows casually against the host; inspect or test targeted helper behavior instead. To exercise the full `curl | bash` installer end-to-end safely, run `./.install_test.sh`, which runs it inside a throwaway Docker container rather than touching the host or the real `~/.ch`. It requires Docker and network access and always fetches the installer from `main`.

Safe CLI test pattern:

```bash
tmp_home=$(mktemp -d)
HOME="$tmp_home" USERPROFILE="$tmp_home" env -u OPENAI_API_KEY ./bin/ch -l README.md
```

## Build And Test

Use a current security-patched Go release for local builds and vulnerability checks. The module declares `go 1.26.0` and the installer accepts Go 1.26.5+, but current `govulncheck` flags standard-library vulnerabilities through Go 1.26.10 (including GO-2026-6859). Use Go 1.26.11 or newer for vulnerability checks. `gosec` v2.29.0 cannot read Go 1.27 export data; use `GOTOOLCHAIN=go1.26.11 bash install.sh -k` as an explicit per-command compatibility fallback until the scanner supports it.

### Verification Budget

- Keep changes and verification scoped to the task. Do not add unrelated cleanup or checks.
- After code changes are complete, run one unit-test pass with `go test -count=1 ./...`.
- Do not run separate builds, race suites, security scans, `make verify`, or equivalent extra checks by default. Run them only when the user explicitly requests them or a concrete risk in the change makes them necessary. Explain that need before expanding verification, and ask before starting costly or long-running checks.
- If tests fail, fix the cause and rerun the affected tests as needed. Do not repeatedly rerun the full suite without a specific reason.
- Documentation-only changes do not require unit tests or builds. Use lightweight checks relevant to the edit.

Available checks for reference, not a checklist to run for every task:

```bash
go test ./...
go test -count=1 ./...
make security-static
make security-secrets
make security-vuln
make security
make verify
make build
make test
```

`make build` runs `security-static` before compiling and writes `./bin/ch`, which is ignored by git.

`make verify` runs the full portable gate (`fmt-check`, `vet`, `go test -count=1 ./...`, then `make security`). It is provider-agnostic by design: any CI, self-hosted runner, or manual pre-merge check can run this one command, so the quality gate is never tied to a specific CI vendor.

Security checks:

- `make security-static` runs the locally installed `gosec ./...` scanner.
- `make security-secrets` runs the locally installed `gitleaks git --no-banner --redact .` scanner.
- `make security-secrets-staged` runs `gitleaks git --no-banner --redact --staged .` for scanning staged changes before a commit (manual or via the pre-commit hook).
- `make security-secrets-working` runs `gitleaks dir --no-banner --redact .` to catch secrets already present in the current checkout, including rename-only staged changes.
- `make security-vuln` runs `go mod verify` and govulncheck. It prefers a locally installed `govulncheck` binary (faster, no network resolution) and falls back to `go run golang.org/x/vuln/cmd/govulncheck@latest ./...` when the binary is not present.
- `make security` runs gosec, committed-history Gitleaks, working-tree Gitleaks, and vulnerability checks.
- `make install-hooks` configures this checkout to use `.githooks/pre-commit` (the only remaining hook), ensures it is executable, and prints a verification command. Git hooks are local config and must be installed once per clone.
- `.githooks/pre-commit` runs only fast checks: `fmt-check` and staged-change Gitleaks scanning (~1s total). The previous heavy pre-commit checks (unit tests, gosec, working-tree Gitleaks) and the pre-push hook (govulncheck) have been removed to keep commits fast. Heavy checks are on-demand via `./install.sh --security` (or `-k`), which runs gosec, Gitleaks committed-history + working-tree scans, and govulncheck with a pass/fail summary.
- `./install.sh --security` (or `-k`) is the on-demand deep security gate. It runs all four checks (`security-static`, `security-secrets`, `security-secrets-working`, `security-vuln`) in sequence and prints a combined PASS/FAIL summary. Local-repo only, guarded against remote/piped installs.
- `./install.sh --dev-setup` (or `-d`) is the one-shot maintainer setup: it installs the dev security tools (`gosec`, `gitleaks`, `govulncheck`) and activates the fast pre-commit hook via `make install-hooks`. Local-repo only.
- `gitleaks git .` scans committed history, not untracked working-tree files. To test a new secret before commit, stage it and run `make security-secrets-staged`. To scan the current checkout, run `make security-secrets-working`.

For ordinary code changes, format the changed Go files and run the single unit-test pass before committing or handing off:

```bash
gofmt -w <changed-go-files>
go test -count=1 ./...
```

## Config Behavior

Config file path: `~/.ch/config.json`.

Default model: `gpt-5.4-mini`. Default platform: `openai`.

Environment overrides:

- `CH_DEFAULT_PLATFORM` overrides the default/current platform.
- `CH_DEFAULT_MODEL` overrides default/current model.

Provider API key environment variables:

- `OPENAI_API_KEY` for OpenAI (the built-in/default platform).
- `GROQ_API_KEY` for Groq.
- `OPENROUTER_API_KEY` for OpenRouter.
- `DEEP_SEEK_API_KEY` for DeepSeek.
- `ANTHROPIC_API_KEY` for Anthropic.
- `XAI_API_KEY` for xAI (Grok).
- `GEMINI_API_KEY` for Google (Gemini).
- `MISTRAL_API_KEY` for Mistral.
- `TOGETHER_API_KEY` for Together AI.
- `AWS_BEDROCK_API_KEY` for Amazon Bedrock.
- `BRAVE_API_KEY` for web search (Brave Search API).
- Ollama requires no API key (local, uses `http://127.0.0.1:11434/v1`).

Supported platforms (defined in `internal/config/config.go`):

`openai`, `groq`, `openrouter`, `deepseek`, `anthropic`, `xai`, `ollama`, `together`, `google`, `mistral`, `amazon`

Boolean config fields require presence tracking because false is a meaningful value. `types.Config.ExplicitBoolFields` is intentionally non-JSON and is populated by `loadConfigFromFile`. Preserve this behavior when adding new boolean config fields.

Tracked boolean keys (must appear in the explicit list in `config.go`):

`show_search_results`, `mute_notifications`, `enable_session_save`, `save_all_sessions`, `show_thinking`, `ai_name_enable`, `models_dev_enabled`

If adding a boolean config option:

- Add the field in `pkg/types/types.go`.
- Add its JSON key to the explicit boolean tracking list in `internal/config/config.go` if false must be user-configurable.
- Add/adjust tests in `internal/config/config_test.go`.
- Update README config options.

Notable config fields beyond the basics:

- `shallow_load_dirs` - directories where file loading only includes direct children (depth 1). Has a built-in default list of large/high-level directories.
- `slow_model_patterns` - model name regexes that select non-streaming responses. Across providers, `sendChatRequest` starts `loading...` after 300 ms on terminal stdout only. The streaming output hook stops and joins the animation before visible reasoning or answer text; hidden reasoning does not stop it. The caller also stops it on return for non-streaming, errors, and cancellation. `TestVerboseInteractiveTerminal` gates fake reasoning and answers to verify spinner removal.
- `ai_name_enable`, `ai_name_char_threshold`, `ai_name_count`, `ai_name_timeout_seconds`, `ai_name_prompt` - control AI-generated filename suggestions in the `!e` export flow.
- `reasoning_effort` - default reasoning effort sent as root-level `reasoning_effort` in chat-completions requests (default: empty, which omits the parameter and preserves the provider default). Supported values are model-specific and discovered from Models.dev metadata.
- `reasoning_effort_overrides` - ordered model regex/effort pairs. The first matching rule replaces the configured/session default for that model; `default` omits the request parameter. Explicit CLI `-r` and `!r` choices take precedence and are persisted with the session.
- `reasoning_effort_switch` - interactive command key for reasoning effort selection (default: `!r`).
- `image_control` - interactive command key for image management (default: `!i`).
- `image_max_size_mb`, `image_max_total_size_mb` - configurable native image limits in MiB (defaults: 10 per image, 40 total per session/request). Positive whole numbers override defaults; omitted/zero values preserve defaults. Invalid negative or overflowing values produce errors when images are loaded or sent.
- `models_dev_enabled` - enable/disable Models.dev network lookups (default: true). When false, existing disk or in-memory metadata can still be used. Without available metadata, `!r` shows generic unverified values and `/state` labels an unverified effort as `high (unverified)`.
- `models_dev_refresh_hours` - cache refresh interval in hours (default: 24). Set to 168 for weekly.
- `compress_history` - interactive command key for compressing conversation history (default: `!z`). When fired, Ch summarizes the active Messages into a dense continuation summary that replaces the runtime context. The full ChatHistory is never mutated.
- `compress_min_tokens` - minimum token count in the active Messages before `!z` will fire (default: 4000). Below this threshold compression is skipped. There is no turn-count gate; a single large loaded file can trigger compression.

### Conversation Compression (`!z`)

`!z` compresses the active conversation context to reduce token usage for future provider requests. The full `ChatHistory` (used for exports, search, session files, and display) is never mutated by compression. Instead, a new `CompressionRecord` is appended to `state.Compressions`, and `state.Messages` is rebuilt to contain only the summary plus any turns after the compression point.

Key design boundaries:

- `Messages` is always derived from `ChatHistory` plus the newest valid `CompressionRecord` via `rebuildMessages()`. This is the single hook point; every session load, backtrack, and clear calls it.
- The compression summary is stored as a `user` role message in `Messages` (not `system`), preceded by the system prompt. This keeps the provider request structure compatible across all providers.
- Multiple compressions compose: each new compression summarizes the current active context (which already includes the previous summary plus newer turns), producing a progressively deeper summary.
- `CompressionRecord.ThroughIndex` marks the last `ChatHistory` entry included in the summary. On backtrack, compression records past the new history length are pruned via `pruneCompressions()`.
- `ClearHistory` clears both `ChatHistory` and `Compressions`.
- Native images referenced by compressed history remain attached to the summary message. Compression summarizes text only and explicitly notes that image pixels are excluded from its transcript. It must never silently discard original images.
- `SaveSessionState` persists `Compressions` as a top-level `compressions` array in the session JSON. Old sessions without `compressions` load and behave exactly like before (no migration, no pre-population).
- index_ch reads `raw["messages"]` and ignores `compressions`, so the field is backward compatible.

Map-reduce chunking for oversized conversations:

- If the transcript exceeds the model's chunk limit, it is split into chunks and summarized in parallel (up to 4 concurrent requests via a worker pool with a shared parent context).
- Chunk size is determined by `resolveMaxChunkChars()`: 40% of the model's context window from Models.dev metadata (converted to chars at ~4 chars/token), or a conservative 80K char fallback (~20K tokens, safe for 32K+ context models).
- If a request fails with a context-length-type error, the chunk size is halved and retried up to 3 times (floor: 1000 chars). This safeguards against unknown models with smaller context windows.
- `SendSilentChatRequestWithContext` (in `internal/platform/platform.go`) is the context-aware variant used by parallel chunk workers so a single parent cancel controls every in-flight request.
- `looksLikeContextLengthError` detects context-length errors across providers (OpenAI, Anthropic, Google, Groq, etc.) to trigger adaptive retry.
- Progress is printed as `compressing: N/total` instead of a spinner, so the user can see how far along a large compression is.
- Ctrl+C cancels the parent context, which cancels all in-flight chunk requests and prevents queued chunks from starting. No state is mutated on cancellation.

Ch uses `https://models.dev/api.json` as an optional, on-demand metadata source for reasoning-effort/image-input capability filtering, compression limits, and verbose pricing. Requests containing enabled native images may fetch metadata. Image loading and the `!i` picker do not fetch metadata or print capability status; unsupported inputs are reported at request time. Ordinary text-only prompts with no explicit reasoning effort do not fetch it unless `--verbose` needs fallback pricing.

Key design boundaries:

- The cache lives at `~/.ch/cache/models_dev.json` with a metadata sidecar at `~/.ch/cache/models_dev.meta.json` (fetch time + ETag). Directory is `0700`, files are `0600`, writes are atomic.
- Default refresh interval is 24 hours, configurable via `models_dev_refresh_hours`.
- On fetch failure, the last valid cache is retained and used (even if stale).
- When no cache exists and fetch fails, Ch continues normally with metadata unavailable.
- `models_dev_enabled: false` disables Models.dev network fetches; only existing disk or in-memory catalog data is used. Provider API requests are unaffected.
- Ch never uses remote API URLs, headers, or request-body definitions from the catalog. `reasoning`, `reasoning_options`, input `modalities`, and context `limit` fields are used for capability/context decisions. `cost` fields provide estimates for verbose stats and `/state` session cost when provider-reported cost is absent. Quiet accounting uses existing cache only; verbose accounting may refresh it. Price pointers distinguish missing rates from explicitly free tokens.
- `reasoning: true` in Models.dev does not mean slow, non-streaming, or large. It must not change Ch's loading-animation or streaming behavior.

Provider name aliases (Ch platform key to Models.dev provider ID):

- `together` -> `togetherai`
- `amazon` -> `amazon-bedrock`
- All other built-in platform keys match directly (`openai`, `groq`, `google`, etc.)

Google's native model-list endpoint returns IDs prefixed with `models/` (e.g. `models/gemini-3.7-flash`). Ch normalizes this prefix for metadata lookup only; the outbound request model value is never modified.

## CLI Flag Flow

Be careful with the order in `cmd/ch/main.go`.

Complete flag reference:

| Flag                 | Alias                | Description                                                                                                              |
| -------------------- | -------------------- | ------------------------------------------------------------------------------------------------------------------------ |
| `-h`                 | `--help`             | Show help and exit                                                                                                       |
| `--version`          |                      | Show version and exit                                                                                                    |
| `-v`                 | `--verbose`          | Print per-response usage, timing, and USD cost stats to stderr, with totals for this CLI run                             |
| `-c`                 | `--continue`         | Continue from the latest session (or a specific session file if a valid path is given as the first remaining arg)        |
| `--clear`            |                      | Clear all temp files (requires `enable_session_save=true`)                                                               |
| `-a`                 | `-hs`, `--history`   | Search and load previous sessions (requires `save_all_sessions=true`)                                                    |
| `-f [file]`          | `--fetch`            | Fetch a session into interactive mode by bare name, path, or fzf pick (no arg)                                           |
| `-n`                 | `--no-history`       | Disable session saving for this run                                                                                      |
| `-d dir`             | `--dump`             | Generate a codedump file for the given directory (required non-empty argument)                                           |
| `-b dir`             | `--build`            | Generate a codedump with fzf filename picker or a named file; an optional positional arg after the dir is the filename   |
| `-y`                 | `--yes`              | Skip all interactive fzf in codedump (exclude-picker and `-b` filename picker, auto-names). Must precede positional args |
| `-p [platform]`      |                      | Switch platform (leave empty for interactive fzf selection)                                                              |
| `-m model`           |                      | Specify model to use                                                                                                     |
| `-o platform\|model` |                      | Specify platform and model together (pipe-delimited format)                                                              |
| `-r effort`          | `--reasoning-effort` | Set reasoning effort (e.g., low, medium, high, or `default` to omit). Must precede positional args                       |
| `-l file/url`        |                      | Load and display file content (supports comma/pipe-delimited multiple values)                                            |
| `-w query`           |                      | Web search and print results (supports comma/pipe-delimited multiple queries)                                            |
| `-s url`             |                      | Scrape a URL and print content (supports comma/pipe-delimited multiple URLs)                                             |
|                      | `--save`             | With `-s`, save each successful scrape to a generated text file and print its path instead of scrape text                |
| `-e`                 | `--export`           | Export code blocks from the last response                                                                                |
| `-t [file]`          | `--token [file]`     | Estimate token count for a file, or for piped stdin if no file is given                                                  |

Important current behavior:

- `-v` and `--verbose` are linked runtime-only opt-ins on the platform manager, not config fields, session settings, or interactive commands. `-v` no longer prints the version; use `--version` for that. The shared `sendChatRequest` helper stops and joins any spinner, prints non-streaming answers, then calls `PrintVerboseStats` for direct, interactive, editor, multiline, and loaded-context requests. Verbose blocks never enter stdout, history, or session JSON. Session charges are saved separately. stderr TTY detection controls colors independently of stdout; `NO_COLOR` and `TERM=dumb` disable them. Labels are cyan, ordinary values green, and estimates/unavailable values yellow. Request values are bare `provider/model`, green on success and red on failure/interruption, with a separate request warning for failures even in plain text. Estimates use only `~`, rates use `tokens/seconds`, and no success or end-to-end suffixes are printed. `TestVerboseCompactRendering` covers exact values, colors, and retained failure warnings.
- Platform managers always track session costs quietly for `/state`, including auxiliary requests, even without `--verbose`. Quiet pricing uses only existing disk/memory metadata and never adds streaming usage options or pricing network requests. `EnableVerbose` enables output/optional pricing refreshes without resetting totals. Cache-only metadata loads preserve the sidecar's original fetch time so accounting cannot make stale capability/pricing data appear fresh. `RunCostSummary` is mutex-protected, does not fetch metadata, and does not consume a pending verbose block. Fresh managers with no requests report zero; missing managers/data report `unknown`. Verbose totals remain process-only.
- `internal/platform/session_cost.go` tracks `/state` session costs. Saves and raw exports include `charges` with USD values or usage for cache-only pricing. Restore replaces the session charges without changing verbose totals. Legacy files use cumulative text estimates per answered turn, including loaded context and compression boundaries. Clear and backtrack retain incurred costs. `TestContinueSessionCost` covers legacy estimates, missing prices and repeated CLI continuations with a fake provider.
- Verbose totals survive clear/backtrack/session restore/provider changes within a process but reset at launch. Silent filename requests and parallel compression workers contribute under a mutex without their own output blocks. Failed/cancelled requests retain recoverable usage and mark totals partial. Request counts include attempted calls, not just successful responses. Unknown prices are tracked internally; cost summaries show only the known subtotal without an unpriced-request count, so they can understate spend. Text estimates exclude image pixels/unexposed reasoning. The generation-rate row is intentionally omitted for every provider, including Ollama. `output speed` divides output tokens by full request duration and includes first-token latency, never client chunk gaps (buffered responses make those misleading); estimated token counts prefix speed with `~` too. Non-streaming TTFT (`to first token`) is `N/A`. Compact labels include `cached tokens`, `cache writes` (cache-write token count), and `prompt eval time`. Cumulative rows are `total input`, `total output`, and `total duration`, not duplicate request labels. Optional native Ollama timings appear only when returned. `TestVerboseBufferedResponseRate` covers buffered bursts, single chunks, token estimates, non-streaming, native/zero evaluation timings, and absence of the removed generation-rate row.
- Verbose cost priority is provider-reported USD cost, otherwise zero API cost for localhost/loopback Ollama, otherwise exact provider/model Models.dev estimates, otherwise `unknown`. Remote Ollama is not assumed free. Pricing refreshes reuse Ch's own cache (no index_ch dependency), have a 3-second timeout, and retry network eligibility at most once per minute per run. Other metadata operations retain their existing timeout. Provider costs/local Ollama avoid pricing lookups; disabled metadata uses existing cache only.
- Print-only `-l`, `-s`, and `-w` must not initialize an AI provider or require `OPENAI_API_KEY`.
- `ch -s URL --save` optionally saves each successful scrape to the current directory. Without a prompt, stdout contains only each generated file's absolute path, not the scrape text. All URLs use `ch_scrape_<id>.txt`, where the eight-character random ID comes from `chat.GenerateHashFromContent`, the same generator used for codedumps. Existing names are not overwritten; atomic exclusive creation adds `_1`, `_2`, etc. on collisions. The source URL remains in the saved content. With a prompt, the raw scrape is saved, the model response remains on stdout, and absolute saved paths go to stderr. `--save` requires `-s` and does not apply to `-l` or interactive `/s`.
- `-l`, `-s`, and `-w` with an additional prompt should initialize the selected provider and send loaded context plus prompt to the model.
- `-l` with a prompt loads local images natively via `LoadChatContent`; without a prompt it retains metadata/OCR output. Native image loads are separate history entries so the prompt and image references survive session reconstruction.
- `-e` and `--export` with a prompt send the prompt first, then export code blocks from the response.
- `-e` and `--export` without a prompt export code blocks from existing chat history.
- Every export filename picker (turn, block, manual, and `-e`/`--export` code blocks) supports custom naming via a `>custom` sentinel at the top of the fzf list; selecting it prompts for a name with a short-lived readline prompt. Pressing Enter selects/overwrites the highlighted list item (existing directory files are shown with `[w]` overwrite markers). A query that matches nothing cancels the export, so new filenames are entered only through `>custom` (the old type-to-create path was removed because fzf's fuzzy match almost always matched something, making it impossible to reliably create a new name). Blank filename input, Ctrl+C, and Ctrl+D cancel the export without exiting interactive mode. Custom names are sanitized by stripping `/` only; no extension is auto-appended. `ExportCodeBlocks` also shows existing directory files (with `[w]` overwrite markers) for consistency with the other export modes.
- `!e [file]` in interactive mode strips surrounding `"` and `'` quotes from the filename and runs it through `SanitizeCustomFilename` so `!e "hi.txt"` saves as `hi.txt` (not `"hi.txt"` with literal quotes).
- `!e` offers turn, block, manual, and raw export. `ExportChatRaw` writes a fresh resumable `SessionFile` JSON snapshot to cwd, keeping `CurrentSessionFileName()` by default or using `ch_session_<start-or-current-timestamp>.json` when no session filename exists. `!e snapshot.json` supplies a custom name. Raw export uses no editor, filename picker, or AI naming request. It shares `currentSession()` with automatic saving and fingerprinting, preserving full history, context, compression, reasoning, captured images, and image settings. It works with saving disabled and `-n`, without touching automatic session storage, active session identity, latest pointers, or pending fork state. Existing destinations are overwritten except the active session file itself (including aliases), which requires a different name.
- Successful interactive raw exports print `exported to <full path>` using the standard yellow `PrintInfo` styling. Piped output retains the bare absolute path. `TestRawExportCommand` verifies exact wording, ANSI color, single-line output, and the piped form.
- `-d`/`--dump` is a string flag and requires a non-empty directory path argument to trigger; do not document it as optional unless the parser is changed.
- `-b`/`--build` is a string flag taking a directory; an optional positional arg after the dir is the output filename. With no name it opens the fzf filename picker (`>custom` for a new name, same as `!e`); with a name it saves directly. The name is sanitized (path separators stripped, empty rejected).
- `-y`/`--yes` skips all interactive fzf in codedump: the exclude-picker (include all files) and, for `-b` without a name, the filename picker (auto-names like `-d`). Must precede positional args because Go's flag package stops parsing flags at the first non-flag argument.
- `-c` requires `enable_session_save=true`. If the first remaining arg is a valid file path, it loads that file as the session instead of the latest.
- With `save_all_sessions=true`, Ch writes timestamped session files and maintains `~/.ch/tmp/ch_session_latest.ptr`, a small newline-delimited MRU pointer list capped at 10 timestamped session filenames. `-c` tries those entries in order for O(1) recent-session loading, promotes a later valid entry if earlier entries are missing/corrupt, and falls back to scanning `~/.ch/tmp/` only when the pointer is missing or no pointer entry can be loaded. The scan fallback rewrites the pointer for compatibility with older temp dirs.
- Automatic session and pointer writes use private, unique same-directory staging files before rename, and attempt to clean up their own staging files on failure. The pointer is updated only after the session write succeeds. This does not coordinate concurrent destination selection or pointer-list updates and does not guarantee crash durability.
- `-a`, `-hs`, and `--history` require `save_all_sessions=true`.
- `-f`/`--fetch` loads a session and falls through to interactive mode (or direct query if a prompt follows). With a bare name (no slashes) it first checks the current directory, then falls back to `~/.ch/tmp/`; with a path containing slashes it treats it as a literal path. The file-load branch requires `enable_session_save=true`; the no-arg fzf branch requires `save_all_sessions=true`. If the file does not exist, it errors with `session file not found: <arg>`. Every `-f` load calls `ForkSessionOnNextSave` so the original session file is preserved when `save_all_sessions=true` and the session changes.
- Session replay (`-f`, `-c`, `-a`, and `!a`) shares `printSessionHistory` in `cmd/ch/main.go`. Context-only entries (non-empty `Context`, empty `Bot`) display their short summaries as standalone status lines without `user:`. Legacy file-load summaries starting with `Loaded: ` or `Loaded from ` and an empty `Bot` receive the same treatment even without `Context`. User prompts and answered turns retain `user:`.
- `-n` and `--no-history` are linked after parsing via `flag.Lookup`.
- `-l`, `-s`, and `-w` all accept comma-separated or pipe-delimited lists to load/scrape/search multiple targets at once.
- Piped stdin (`cat file | ch "query"`) is supported. Piped content is combined with positional arguments before being sent to the model.
- `-t`/`--token` is a string flag, but `cmd/ch/main.go` pre-processes `os.Args` before `flag.Parse()` so a bare trailing `-t`/`--token` (no value) does not trigger Go's "flag needs an argument" error; it is rewritten to an explicit empty value (`-t=`) instead. Whether the flag was passed at all (even empty) is tracked separately via `flag.Visit`, since an empty string is also the flag's zero value.
- `-t`/`--token` with an explicit file path always reads that file, even if stdin is also piped. With no file path, it falls back to piped stdin content (reported as `stdin` in the output); if neither is available, it errors with `no file specified and no piped input available` instead of hanging.
- `-r`/`--reasoning-effort` sets an explicit reasoning effort for the session and takes precedence over `!r` history, model-pattern defaults, config, and provider defaults. Without an explicit CLI or `!r` choice, the first matching `reasoning_effort_overrides` rule takes precedence over restored/configured effort for that model; switching to a non-matching model restores the underlying session/config preference. `default` means omit the parameter. `!r` changes the runtime setting without rewriting config.json. The selected or automatic per-model effort is recorded per turn; explicit choices persist in session files. Models.dev metadata filters `!r` to supported values for the current model; when metadata is unavailable, `/state` labels an unverified effort as `(unverified)` and unverified values are allowed as explicit user overrides. Silent auxiliary requests (e.g. AI filename generation) intentionally omit reasoning effort.
- `--version` prints `ch <version>` and exits before any provider/config init, even alongside `-v`/`--verbose`. It has no short version alias. `TestVersionFlag` verifies this with invalid config, absent API keys, and piped input; verbose alias tests cover direct, piped, loaded, non-streaming, disabled, utility, and interactive PTY flows. `version`, `buildTime`, `gitCommit` are package-level vars in `cmd/ch/main.go` with `dev`/`unknown` defaults; they are overridden by ldflags at build time. The Makefile `LDFLAGS` (used by `make build`) and `install.sh` `compute_ldflags` (used by the direct `go build` path) must stay in sync so curl|bash and make-built binaries report the same version. The Makefile `VERSION` line is the single source of truth; the installer's separate `install.sh -v` maintenance option still bumps it there. Static and animated website version examples use `ch --version`.

When changing flags, update all of these together:

- `cmd/ch/main.go` flag registration and control flow.
- `internal/ui/ui.go` `ShowHelp` output.
- `README.md` usage examples.
- Regression tests under `cmd/ch/` or relevant package.

## Interactive Mode Commands

These are the default key bindings (configurable in `~/.ch/config.json`, except the fixed slash-only `/state` command):

| Command         | Description                                                                                                         |
| --------------- | ------------------------------------------------------------------------------------------------------------------- |
| `!q`            | Exit                                                                                                                |
| `!h`            | Show interactive help (fzf picker)                                                                                  |
| `/state`        | Print current state directly, using the same output as the help picker's `>state`; no arguments or bang alias       |
| `>state`        | Help picker option that prints state, including session filename when session saving is active                      |
| `!c`            | Clear chat history                                                                                                  |
| `!m [model]`    | Switch model (or fzf pick if no argument)                                                                           |
| `!p [platform]` | Switch platform (or fzf pick if no argument)                                                                        |
| `!o`            | Pick from all models across all platforms                                                                           |
| `!r [effort]`   | Set reasoning effort (or fzf pick if no argument). Use `default` to omit the parameter                              |
| `!l [file/dir]` | Load a file directly or pick files from current/specified directory; local images are native attachments            |
| `!i [on/off]`   | Toggle selected images with fzf, or pause/resume all native image sending                                           |
| `!d`            | Generate codedump and load into context                                                                             |
| `!z`            | Compress conversation history into a dense summary (reduces token usage; full transcript preserved)                 |
| `!x [cmd]`      | Run a shell command and add output to context                                                                       |
| `!!x [cmd]`     | Run a shell command silently (output not saved to history)                                                          |
| `!` (prefix)    | Run a shell command and add output to context                                                                       |
| `!!`            | Record an interactive shell session                                                                                 |
| `!t [buff]`     | Open preferred editor for multi-line input                                                                          |
| `!e [file]`     | Export chat via turn, block, manual, or resumable raw session JSON export                                           |
| `!b`            | Backtrack (remove last exchange)                                                                                    |
| `!w [query]`    | Web search (or fzf pick from history if no argument)                                                                |
| `!s [url]`      | Scrape URL (or fzf pick from history if no argument)                                                                |
| `!y`            | Copy a response to clipboard (fzf picker)                                                                           |
| `cc`            | Quick-copy the latest response to clipboard                                                                         |
| `!a [filter]`   | Search and restore a previous session; with `save_all_sessions=true`, new messages fork into a new timestamped file |
| `\`             | Enter multi-line mode (trailing `\` on a line continues to next line)                                               |

Named commands accept both `!` and `/` prefixes through `ui.ResolveCommandAlias` in `internal/ui/commands.go`, including direct-query and piped-stdin dispatch. Existing prefix aliases follow configured names (`!choose` also accepts `/choose`, not `/m`). Stable slash-only full aliases are `/quit`, `/help`, `/clear`, `/model`, `/platform`, `/models`, `/reasoning`, `/images`, `/load`, `/codedump`, `/editor`, `/export`, `/backtrack`, `/history`, `/scrape`, `/search`, `/copy`, `/compress`, and `/shell`. They resolve to the current non-empty configured binding, including renamed bindings. Explicitly configured keys and existing prefix aliases take precedence over full-name aliases, including their invalid argument forms. No new full-name bang aliases are generated; existing bang aliases and shell behavior remain unchanged. Only supported argument forms are rewritten, preserving argument bytes. Unknown slash input, paths, and arguments on no-argument aliases remain ordinary prompt text instead of entering the shell fallback. `/x` and `/shell` alias `!x`, but bare `/`, `//`, and `//x` do not alias the generic or silent shell shortcuts. Default `cc`, `\`, and `>state` behavior is unchanged. The help picker also dispatches slash-prefixed configured commands.

New commands must be slash-only. Preserve existing bang commands and shell shortcuts for compatibility, but do not add new bang aliases. `/state` is a fixed no-argument command, not a configurable binding or a member of the reversible alias catalog. It calls `handleShowState`, just like the retained help picker `>state` option, preserving colors, session filename visibility, reasoning, tokens, and image counts. State labels are `current date`, `filename`, `platform name`, `model name`, `reasoning mode`, `total chats`, `total tokens`, and `total cost`, plus optional `images`. All rows pad labels to the shared `platform.StatsLabelWidth` (17 characters) before ANSI styling, then add one space, so plain/colored values align with verbose output without tabs. Cost is the active session subtotal: green for reported/local zero, yellow for estimated/unknown; an unpriced request alone does not change the subtotal color. It also works through shared direct-query and piped-stdin dispatch. Existing configured commands and their prefix aliases retain priority on collisions. Both `/state` and `>state` remain in help; CLI `--help` advertises `/state` and session cost. `!state` is not a Ch state command and retains the existing bang shell fallback.

Help presents slash-primary Ch commands with available full names, for example `/m, /model` and `/r, /reasoning [effort]`, without parenthesized aliases. `commandHelpKeys` uses the shared alias catalog and resolver to omit conflicting full names and avoid duplicate names. Help selection strips the first command token's trailing comma before dispatch. Existing bang aliases remain supported by the dispatcher. `primaryCommandKey` in `internal/ui/ui.go` follows configured names and retains the original key when its slash spelling is reserved by another configured binding. Shell command keys (`!x`, `!!x` by default), `cc`, and multiline syntax retain their configured spellings; `!x` also advertises `/shell`. The interactive picker has no `>aliases` or `>shell` explanatory entries. CLI `--help` retains its compatibility/shell notes, mentions slash-only full names, and uses the same preferred spelling for help, image, and export hints. Configuration defaults are unchanged. The README lists both forms and warns that unrecognized bang input uses the shell shortcut; the static and animated website previews show `/state` and a mix of short and full slash commands.

Terminal input uses `github.com/ergochat/readline`, a maintained fork with newline-aware cursor/erase calculations. The old `chzyer/readline` printed embedded newlines but did not count them when redrawing, corrupting recalled multiline editor prompts. Do not regress to checking returned strings alone; terminal rendering needs PTY coverage.

Terminal resize handling: the main interactive instance uses a custom `FuncOnWidthChanged` (`makeResizeHandler` in `cmd/ch/main.go`). The library's default only updates stored dimensions, leaving the old rendering on screen. The custom handler sends a zero-length wrapped write through `resizeWriter`: readline erases at the old width, the writer invokes the size callback, and readline redraws at the new width. The wrapped write is serialized with rendering; between prompts it only updates dimensions. Ordinary writes must not consume the pending resize callback. The handler is registered after the readline instance is initialized. Short-lived multiline and filename instances use a no-op `FuncOnWidthChanged` so they do not hijack the main instance's signal handler.

Editor input recall: saved text returned by `HandleTerminalInput` is explicitly added to the main readline history for both `!t` and `!t buff`, preserving multiline content as one entry. Record it before sending a request so provider errors and cancellation do not lose the prompt. Empty input and editor errors add no content; direct-mode calls with a nil readline remain supported. This is in-memory input history, independent of conversation history and session saving, including `-n`. The main readline has `DisableAutoSaveHistory: true`, and the interactive loop explicitly saves each successfully read line before command handling so editor text follows its command in history. `SaveToHistory` is the fork's API for explicit history additions.

## Tests

Native image boundaries:

- `ImageAttachment` stores captured bytes once in the session's top-level `images` array; `ChatHistory.ImageIDs` and runtime message IDs reference them. `GetMessages` resolves only enabled images, without mutating raw state, and marks disabled/unavailable images as not sent.
- Sessions persist `images_off` and each image's `disabled` state. Image-control changes participate in the session fork fingerprint. Clear removes images/references but preserves the global `ImagesOff` setting, just as it preserves model and reasoning settings. Newly loaded images respect this setting after a clear; saved cleared sessions restore it. Message reconstruction prunes images no longer referenced by history. `TestClearHistoryPreservesImageSendingPreference` covers on/off, reload, and persistence.
- New chats currently start with image sending on. There is no configurable startup default yet; `image_sending_enabled` has been discussed as a future option but is not implemented. Continued sessions restore their saved image settings.
- `LoadChatContent` takes the current `ImagesOff` setting. When true, validated captured bytes also pass through Tesseract OCR and extracted text becomes ordinary context, alongside the retained native attachment. Empty OCR output leaves just the image marker. OCR errors produce non-fatal `LoadedContent.Warnings`, displayed by CLI and interactive loaders but excluded from model context and session data. CGO-disabled builds warn without losing the attachment. Turning sending off after loading does not run OCR retroactively; reloading while off does. Resuming sends original pixels and keeps extracted text. No capability-based OCR fallback is performed.
- Image loads print filename/byte information without capability-status chatter. When global image sending is off, loading or managing images prints the red notice `image sending is off (set !i to resume)` (using the configured command key). `/state` prints `images: N/total active (X MB)` with the standard cyan label and green value in interactive output, plain text when piped. Displayed size uses decimal MB (1,000,000 bytes), at most two decimal places with trailing zeros removed, and a minimum of `0.01 MB` for positive active bytes (`0 MB` when none are active); configured limits still use MiB. It does not append sending-mode or token-estimate notes; image tokens are still excluded from text estimates.
- Default limits are 10 MiB per image and 40 MiB per session/request, configurable via `image_max_size_mb` and `image_max_total_size_mb`. `types.ResolveImageLimits` centralizes defaults, MiB conversion, and validation; loading, session accumulation, and outbound requests all enforce current config limits. Bounded image reads respect both per-image and remaining total capacity. Stored disabled images count toward the session limit; only sent images count toward the request limit. Supported native MIME types are PNG, JPEG, GIF, and WebP. All image bytes remain outside text content, text exports, token estimates, and auxiliary requests; raw session JSON exports retain captured bytes. Native input requires no OCR or CGO.
- `Platform.ImageInput` is an optional endpoint override (`image_input`); nil uses built-in transport support. DeepSeek, Amazon, and custom platforms default to disabled. Known model input modalities without `image` block native requests; missing modalities remain unknown and permit explicit image attempts on enabled transports. No implicit fallback, retry, or model switch occurs.
- `internal/ui/images_test.go` covers native/mixed/directory loads, byte capture, preserved print-only OCR, and rejected image inputs. Paused OCR tests inject an extractor into the private `loadChatContent` helper to verify success, empty output, failures, and no OCR while sending is on, without Tesseract dependency. `internal/chat/images_test.go` covers controls, session round-trips (including OCR text), legacy restores, compression retention, rollback, backtrack pruning, limits, and fork fingerprints. `internal/platform/images_test.go` verifies multipart streaming/non-streaming payloads, text-only auxiliary calls, and capability/transport rejection using fake endpoints. `cmd/ch/main_test.go` covers real CLI image loading/continuation after source deletion and persisted `!i off`, plus direct interactive file loading, state output, and non-fatal OCR warnings for paused loads in non-CGO/missing-Tesseract paths.
- Image-limit tests cover raised/lowered caps in UI loading, atomic cumulative session rejection, and outbound requests. `pkg/types/images_test.go` checks defaults, overrides, negative values, and overflow; `internal/config/config_test.go` loads image-limit overrides from a temporary home's config JSON.

Prefer unit tests that avoid network and real user state.

Patterns already used:

- `internal/platform/stats_test.go` uses isolated catalogs, fake endpoints/transports, deterministic render timestamps, and concurrent auxiliary requests to cover optional/malformed/changing stats, costs and cache fallbacks, partial billing, interruption, bounded response observation, and opt-in behavior. `TestVerboseCLI`/`TestVerboseUtilityFlags` cover direct, non-streaming, piped, loaded-context, and print-only flows. `cmd/ch/terminal_test.go` `TestVerboseInteractiveTerminal` verifies aligned after-answer output, model changes, clear-preserved run totals, missing usage, and clean exit in a real PTY.
- State-cost tests cover quiet/verbose accounting, reported/cached/unknown/partial/local/fresh-run summaries, nil managers, shared alignment, preserved colors, clear-preserved costs, no provider calls while reading state, and non-consuming cost reads. `TestQuietRunCostAccounting` verifies cache-only pricing never fetches or changes the catalog's refresh age; `TestQuietRequestsCaptureReportedCosts` checks actual streaming/non-streaming transport accounting without verbose options/output. `TestStateCostAndAlignment` covers state formatting with and without verbose/piping, and the verbose PTY test also exercises aligned `/state` with session cost.
- `internal/config/config_test.go` uses `t.TempDir()` plus `t.Setenv("HOME", tempHome)` and `t.Setenv("USERPROFILE", tempHome)`.
- `internal/ui/youtube_test.go` `TestScrapeYouTube` uses a fake yt-dlp executable to cover Node/EJS arguments on both invocations, subtitle options, HTTP 429 diagnostics, metadata failures, missing/empty/unreadable subtitles, successful compaction, and cleanup of partial downloads. `TestSelectEnglishSubtitle` covers deterministic preference across returned English tracks.
- `cmd/ch/main_test.go` builds the `ch` binary once in `TestMain` (with `CGO_ENABLED=0`, since the exec-based flag tests never touch the OCR path) and shares it via the package-level `testBinPath`. Tests run it with temp `HOME`/`USERPROFILE`, unsetting `OPENAI_API_KEY` where needed. Do not reintroduce per-test `go build` calls; reuse `testBinPath`.
- `cmd/ch/main_test.go` `runWithTempHomeStdin` runs the test binary with a given string piped in as stdin, for flags like `-t` that read from piped input (see `TestTokenCountFlag`).
- Command-alias tests in `cmd/ch/main_test.go` cover named-command argument forms, custom bindings/collisions, unchanged shell shortcuts, slash-input safety, help selection, and real CLI direct/piped dispatch using fake endpoints. Editor and raw-export tests also exercise slash aliases. `internal/ui/ui_test.go` covers help-selection parsing, and the PTY editor-history suite includes slash commands and their original input-history spellings.
- `internal/ui/commands_test.go` covers all 19 full-name slash aliases, exact argument preservation, unchanged full-name bang input, command boundaries, custom-binding priority, and actionable help. CLI dispatch, editor recall, raw export, help, and direct/piped tests also cover full-name aliases without live providers or interactive tools.
- `cmd/ch/main_test.go` `TestStateCommand` compares direct `/state` and both help selections against `handleShowState` for colored/plain output and enabled/disabled/no-history session saving, without changing conversation context. `TestStateCommandHasNoBangAlias` uses a fake shell to ensure `!state` keeps its old shell behavior. Shared dispatch tests cover direct/piped `/state`, invalid argument forms, and custom-binding priority.
- `cmd/ch/main_test.go` `TestEditorInputHistory` uses a fake editor, local provider endpoints, and real readline Up-arrow sequences to cover saved multiline recall, streaming/non-streaming success/errors/cancellation, `!t buff`, configured command keys, empty/failed editors, nil readline, and temporary-file cleanup. Forced-interactive input supplies terminal cursor-position responses; the listener captures recalled text before Ctrl+C, since the fork returns no text on interruption.
- `cmd/ch/terminal_test.go` `TestEditorHistoryTerminalRendering` runs the real CLI entry point in a PTY with a VT emulator, using temporary homes and a fake editor/provider. It covers 40/80/100-column screens, content taller than the viewport, multiline/blank lines/tabs/Unicode, insert/backspace/cursor editing, Up/Down navigation, cancellation, narrow/wide resizing, exact retry payloads, and clean Ctrl+D exit. `TestMain` recognizes the subprocess-only `CH_TEST_TERMINAL_HELPER=1` marker to run `main()` inside the test executable, so `go test -race` also instruments the interactive child. Other exec-based tests continue to reuse `testBinPath`. The PTY dependencies are test-only, and the terminal test file is limited to macOS/Linux.
- `cmd/ch/main_test.go` `TestPrintSessionHistory` and `TestSessionFlagsLoadSummary` cover standalone context-load summaries, legacy file-load entries, and preserved user labels during session replay. The CLI regression runs both short and long fetch/continue flags (`-f`, `--fetch`, `-c`, `--continue`).
- `internal/chat/util_test.go` `TestSanitizeCustomFilename` covers the filename sanitizer (quote/slash stripping, empty rejection, preserving spaces/case).
- `internal/chat/chat_test.go` `TestSelectExportFilenameListOrder` verifies the `>custom` sentinel sits at index 0, AI names follow, and there is exactly one `>custom` entry.
- Export tests that write to cwd must use `t.Chdir(t.TempDir())` as well as temporary `HOME`/`USERPROFILE`. `TestExportFullHistoryIncludesReasoningEffort` uses this isolation so its generated `ch_<uuid>.json` is automatically removed on success or failure. Go creates these directories in the OS temporary location and owns their cleanup; no project-managed temporary folder is needed. Never clean these artifacts with a broad repository glob that could delete user exports.
- `internal/chat/chat_test.go` raw export tests cover saved/latest/unsaved sessions, fresh state with images and compression, load/restore compatibility, missing session files, fork/pointer/source preservation, filenames, permissions, and write errors. `cmd/ch/main_test.go` `TestRawExportCommand` uses a fake fzf to cover menu dispatch, quoted filenames, configured export keys, `-n` behavior, and cancellation without interactive tools or provider calls.
- `internal/chat/chat_test.go` covers the `save_all_sessions=true` latest-session pointer list (`ch_session_latest.ptr`) so `-c` can load a recent timestamped session without scanning the temp directory in normal operation, including missing/corrupt first entries and fallback scan self-healing.
- `internal/chat/chat_test.go` also covers occupied legacy staging names, repeated saves, private file permissions, and session/pointer rename failures without leaving owned staging files behind.
- `cmd/ch/main_test.go` `TestCodeDumpYesFlag` verifies `-y` skips the exclude-picker and the `-b` filename picker so codedump runs without a tty (auto-names when no name is given).
- Scrape-save tests cover YouTube and generic URL filenames, deterministic collision handling, saved content and permissions, and CLI path-only stdout behavior using a fake yt-dlp and a local HTTP server without network access.
- `internal/platform/modelsdev_test.go` covers capability resolution, provider aliases, Google ID normalization, cache loading/corruption, effort validation, and option building. `internal/platform/platform_test.go` covers ordered reasoning-effort regex overrides, explicit `!r` precedence, and omission from request bodies. Tests use a `resetModelsDevClient` helper for singleton isolation and `writeCacheFile` to seed the on-disk cache without network.
- `internal/platform/platform_test.go` `captureRequestPayload` starts an httptest server to verify `reasoning_effort` appears in both streaming and non-streaming request bodies, is omitted when empty or unsupported, and is omitted in silent auxiliary requests.
- `internal/platform/platform_test.go` also uses a fake Ollama-compatible SSE server to verify streaming `delta.reasoning` and Granite-style prefixless `<think>` fallback handling without live Ollama, network, or API keys.
- `cmd/ch/main_test.go` `TestReasoningEffortFlagRegistered` and `TestStateOutputIncludesReasoning` verify the `-r` flag and the `>state` reasoning line.
- `internal/chat/chat_test.go` reasoning-effort tests verify per-turn history capture, session save/restore with effort, legacy session compat, and export metadata.
- `internal/chat/chat_test.go` compression tests verify `rebuildMessages` with/without compression, multiple compressions, `activeCompression` selection, `RestoreSessionState` with compressions, legacy session compat (no `compressions` field), save/load round-trip, backtrack pruning via `pruneCompressions`, `ClearHistory` clearing compressions, transcript building, `splitTranscript` chunking, `looksLikeContextLengthError` detection, and retry halving math.
- `internal/platform/modelsdev_test.go` covers `ResolveContextWindow` from Models.dev metadata including provider aliases, Google ID normalization, nil-limit fallback, and no-metadata return.
- Compression chunk-limit tests isolate `HOME` and `USERPROFILE` and disable Models.dev network fetches so the user's cache cannot change their results.
- `cmd/ch/main_test.go` `TestCompressHistoryConfigDefault`, `TestCompressHistoryLowTokens`, and `TestCompressHistoryNoPlatformManager` verify the `!z` config defaults, token threshold gate, and nil platform manager guard.

If a test needs a config file, write it under the test temp home:

```go
tempHome := t.TempDir()
t.Setenv("HOME", tempHome)
t.Setenv("USERPROFILE", tempHome)
chDir := filepath.Join(tempHome, ".ch")
```

Avoid tests that depend on:

- Real API keys.
- Network availability.
- `fzf` being interactive.
- The user's actual shell config or clipboard.
- The user's real `~/.ch`.

## Installer Notes

`install.sh` handles install/build/test/version tasks.

Important expectations:

- Local repository installs should use the current checkout as-is and should not run `git pull` automatically.
- The standard installer does not upgrade Go modules or already-installed CLI tools, but may install missing dependencies. `-r` / `--refresh-deps` refreshes Go modules only and prints a warning that CLI tools are not updated. `-R` / `--refresh-all` refreshes Go modules and updates system CLI tools before install or build. The two options are mutually exclusive and local-repository only.
- The standard installer treats Node.js as an optional dependency for YouTube scraping. It attempts to install the platform package (`node` on macOS, `nodejs` on Linux/Termux), validates Node.js 22+, and warns with the official download link if the package is missing or too old. It also warns if installed yt-dlp does not advertise `--js-runtimes` and `--remote-components`. `-R` updates installed Node.js and yt-dlp packages.
- macOS installer and Makefile builds default `MACOSX_DEPLOYMENT_TARGET` to `sw_vers -productVersion`, preserving explicit overrides, so local Homebrew libraries do not conflict with the compiler's older default target. Older deployment targets require compatible native libraries. Installer regression tests stub macOS detection and build commands to cover Intel/Apple Silicon and direct/Makefile paths without installing anything.
- Local `./install.sh -b` builds should ensure dev security tools are available because `make build` runs `gosec`; the script installs missing `gosec` via `go install` and handles Gitleaks as a local security dependency (used by the fast pre-commit hook and `--security`).
- `./install.sh --dev-setup` (`-d`) installs the full dev security toolchain (`gosec`, `gitleaks`, `govulncheck`) and activates the fast pre-commit hook (fmt-check + staged gitleaks only). It is local-repo only and guarded against remote/piped installs like `-b`, `-c`, `-r`, `-R`, and `-v`. `install_dev_security_tools` now also installs `govulncheck` via `ensure_govulncheck`.
- `./install.sh --security` (or `-k`) is the on-demand deep security gate. It runs gosec, Gitleaks committed-history + working-tree scans, and govulncheck with a combined pass/fail summary. Local-repo only, guarded against remote/piped installs.
- Local maintenance flags work with redirected/non-interactive stdin. Remote detection uses the absence of a Bash source filename, not stdin's TTY status. `cmd/ch/installer_test.go` covers security execution, failure propagation, refresh flag routing, Node.js optional installation/version warnings and platform package mappings, Node.js refresh, old yt-dlp option warnings, and rejection of piped maintenance flags using stubs and temporary homes; its Go version comes from the running toolchain rather than a hardcoded release.
- After a Go upgrade, rebuild installed gosec/govulncheck binaries with the current Go version if source-processing or export-data mismatches occur. If the latest scanners lack support, scan with a supported toolchain. Compatibility failures are incomplete scans, not application vulnerability findings.
- `./.install_test.sh` builds a minimal Ubuntu + Go image (Dockerfile embedded in the script) and runs the real `curl | bash` install from README `main` inside a throwaway container, streaming installer progress while retaining it for the final PASS/FAIL checks. Use it to verify installer changes end-to-end without touching the host. `ensure_govulncheck` is non-fatal on failure since govulncheck is not needed to build and `make security-vuln` falls back to `go run`.
- `--safe-uninstall` prompts first, but it still removes `~/.ch` including config/history/sessions/temp files.
- `--uninstall` removes immediately without confirmation.
- Optional API key status checks should stay aligned with providers documented in README and configured in `internal/config/config.go`.
- Be cautious changing dependency installation logic because it invokes package managers and may require sudo.
- The direct `go build` path (used by curl|bash and local-repo installs) must pass the same ldflags as the Makefile so installed binaries report real version metadata instead of the `dev` defaults. `compute_ldflags` reads `VERSION` from the Makefile (single source of truth), computes `BUILD_TIME` and `GIT_COMMIT`, and injects them into every direct `go build`. Keep `compute_ldflags` in sync with the Makefile `LDFLAGS`.

## Website Assets

`docs/assets/logo.png` is the source of truth for square icon assets. `thumbnail.png` is normally regenerated from it too, except when an icon-only padding adjustment intentionally leaves the approved social card unchanged. Do not hand-edit the derived files; change `logo.png` and regenerate.

Derived files:

| File                         | Size        | Derivation                                      |
| ---------------------------- | ----------- | ----------------------------------------------- |
| `favicon-light.png`          | 32x32       | full-bleed resize, light theme                  |
| `favicon-light-16x16.png`    | 16x16       | full-bleed resize, light theme                  |
| `favicon-light.ico`          | 16/32/48/64 | full-bleed, multi-size ICO, light               |
| `favicon-dark.png`           | 32x32       | pre-inverted full-bleed resize, dark theme      |
| `favicon-dark-16x16.png`     | 16x16       | pre-inverted full-bleed resize, dark theme      |
| `favicon-dark.ico`           | 16/32/48/64 | pre-inverted, multi-size ICO, dark              |
| `favicon-16x16.png`          | 16x16       | full-bleed resize (legacy, unsuffixed)          |
| `favicon-32x32.png`          | 32x32       | full-bleed resize (legacy, unsuffixed)          |
| `favicon.ico`                | 16/32/48/64 | full-bleed, multi-size ICO (legacy, unsuffixed) |
| `apple-touch-icon.png`       | 180x180     | full-bleed resize                               |
| `android-chrome-192x192.png` | 192x192     | full-bleed resize                               |
| `android-chrome-512x512.png` | 512x512     | full-bleed resize                               |
| `thumbnail.png`              | 1220x650    | OG/social card, see below                       |

Properties of the mark that the pipeline depends on:

- Strokes are pure black (`#000000`), the interior is opaque near-white (`#FEFEFE`), and only the outer rounded corners are transparent.
- The interior being opaque (not transparent) is why the mark stays legible on dark grounds without a backing plate.

Favicon dark-mode behavior:

- The site's dark mode is a JS-driven toggle (`docs/js/main.js` `applyTheme`), not the OS `prefers-color-scheme`. The favicon therefore follows the site theme via JS, not a CSS media query.
- Favicons are PNG/ICO, not SVG. Chrome reliably updates PNG/ICO favicons on a simple `href` swap but is flaky with SVG favicon updates, so PNG/ICO is used for the theme swap. Do not switch back to SVG for the theme swap; Chrome does not reliably re-render SVG favicons on `href` change.
- `docs/assets/favicon-light.png` / `favicon-light-16x16.png` / `favicon-light.ico` are the light tab favicons (black strokes on near-white interior, transparent corners).
- `docs/assets/favicon-dark.png` / `favicon-dark-16x16.png` / `favicon-dark.ico` are the dark tab favicons: same marks but pre-inverted (white strokes on near-black interior, transparent corners). Pixels are inverted at generation time; there is no CSS `filter` dependency.
- `docs/index.html` defines `window.setFaviconTheme(theme)` in the head, which swaps the `href` of the `id="favicon"`, `id="favicon-small"`, and `id="shortcut-icon"` links to `assets/favicon-${theme}.png?v=6` etc. A tiny head IIFE calls it with the saved/initial theme before `DOMContentLoaded` so dark-mode page loads do not show the light favicon for a noticeable delay. Keep this early path in sync with `initializeTheme`.
- `docs/js/main.js` `applyTheme` calls `window.setFaviconTheme(theme)` on every toggle. The toggle button's text is the static label `theme` in both states (not `dark`/`light`), so the centered nav row width does not shift when the label would otherwise change length.
- The hrefs include a static `?v=6` query because Chrome caches favicons in a separate favicon database and may ignore ordinary cache clears. Bump it when you need to force clients past a stale favicon.
- `docs/site.webmanifest` lists only the maskable `android-chrome` PNG icons (the manifest is for installable/PWA context and does not swap with the theme; the light mark is fine there).

When updating the logo or any favicon source asset:

- Every favicon-derived asset comes in a light/dark pair. If you change `docs/assets/logo.png`, regenerate the full set including both the `favicon-light.*` and `favicon-dark.*` (pre-inverted) variants. The regeneration recipe below handles this; do not regenerate only one theme or the tab favicon will desync between light and dark mode.
- The `favicon-dark.*` variants are derived by inverting RGB and preserving alpha at generation time, not at runtime. If the logo's stroke or interior colors change, verify the inverted output still reads correctly on a dark tab bar (dark interior should be near-black, strokes near-white, corners still transparent).
- If the square icons need more breathing room but `thumbnail.png` is already approved, scale/pad `logo.png`, regenerate only the square icon family, and leave `thumbnail.png` unchanged.

Icon rules:

- Icons are straight full-bleed resizes. Do not pad, inset, or add a background plate. The transparent corners are intentional and match the previous icon set.
- The `android-chrome` icons are declared `"purpose": "maskable"` in `docs/site.webmanifest` while being full-bleed, so a launcher may crop the outer edge. This matches the prior icons and is deliberate.

`thumbnail.png` (the `og:image` / `twitter:image` card):

- Ground `#FAF8F4` (warm off-white), ink `#121212`, mark 330px centered on 1220x650.
- The mark's white interior is remapped to the ground color so only the ink shows. Do this by lerping the mark's own black-to-white luminance ramp onto ink-to-ground, which keeps the antialiased edges clean. A flat color replacement leaves a halo.
- The ground sits just off pure white on purpose. A pure `#FFFFFF` card has no edge against white chat backgrounds (X, Slack light mode, iMessage) and reads as a floating logo rather than a card.

Regeneration recipe (requires Pillow):

```python
from PIL import Image

src = Image.open("docs/assets/logo.png").convert("RGBA")
A = "docs/assets/"

# icons: full-bleed resizes
for size, name in [
    (16, "favicon-16x16.png"),
    (32, "favicon-32x32.png"),
    (180, "apple-touch-icon.png"),
    (192, "android-chrome-192x192.png"),
    (512, "android-chrome-512x512.png"),
]:
    img = src.resize((size, size), Image.LANCZOS)
    img.quantize(colors=128, method=Image.FASTOCTREE).save(A + name, optimize=True)

src.resize((256, 256), Image.LANCZOS).save(
    A + "favicon.ico", format="ICO", sizes=[(s, s) for s in (16, 32, 48, 64)]
)

# favicon-light.* + favicon-dark.*: PNG/ICO favicons swapped by JS.
# The light variants are full-bleed resizes as-is; the dark variants are
# pre-inverted (RGB inverted, alpha preserved) so dark mode renders correctly
# without relying on a CSS filter. PNG/ICO is used instead of SVG because
# Chrome reliably updates PNG/ICO favicons on href swap but is flaky with SVG.
def _invert(img):
    r, g, b, a = img.split()
    return Image.merge("RGBA", [p.point(lambda v: 255 - v) for p in (r, g, b)] + [a])

for size, suffix in [(32, ""), (16, "-16x16")]:
    light = src.resize((size, size), Image.LANCZOS)
    light.quantize(colors=128, method=Image.FASTOCTREE).save(
        A + f"favicon-light{suffix}.png", optimize=True
    )
    _invert(light).quantize(colors=128, method=Image.FASTOCTREE).save(
        A + f"favicon-dark{suffix}.png", optimize=True
    )

for theme in ("light", "dark"):
    base = src.resize((64, 64), Image.LANCZOS)
    if theme == "dark":
        base = _invert(base)
    base.save(
        A + f"favicon-{theme}.ico",
        format="ICO",
        sizes=[(s, s) for s in (16, 32, 48, 64)],
    )

# thumbnail: mark fill remapped to the ground so only the ink shows
THUMB, MARK = (1220, 650), 330
BG, INK = (0xFA, 0xF8, 0xF4), (0x12, 0x12, 0x12)
logo = src.resize((MARK, MARK), Image.LANCZOS)
lum, alpha = logo.convert("L"), logo.getchannel("A")
mark = Image.merge(
    "RGB",
    [lum.point(lambda v, i=i: round(INK[i] + (BG[i] - INK[i]) * v / 255)) for i in range(3)],
).convert("RGBA")
mark.putalpha(alpha)
card = Image.new("RGBA", THUMB, BG + (255,))
card.alpha_composite(mark, ((THUMB[0] - MARK) // 2, (THUMB[1] - MARK) // 2))
card.convert("RGB").save(A + "thumbnail.png", optimize=True)
```

Gotchas:

- Do not palette-quantize `thumbnail.png`. Quantizing pulls the ground off exact `#FAF8F4` (it lands on `#F9F7F3`). Save it as RGB. The icons quantize fine because they are effectively two tones.
- Inverting a card to explore colors also inverts the ink and leaves a color cast (an earlier pass produced a `#FDFAFE` ground with a magenta tint). Always rebuild from `logo.png` rather than transforming a previous card.
- `docs/index.html` declares `og:image:width` 1200 and `og:image:height` 630, but `thumbnail.png` is 1220x650. If you resize the card, update those tags, and vice versa.
- `og:image`, `twitter:image`, `og:url`, and `canonical` are absolute deployed URLs because link-preview crawlers have no page context to resolve relative paths against. `docs/run.py` rewrites them to the local origin when serving HTML, so local previews use local assets. See "Local Preview Server" below.
- Nothing in `docs/index.html` references `logo.png` directly, so its file size does not affect page load. It exists as the master art.

## Local Preview Server

`docs/run.py` serves `docs/` on the first free port in 8000-8099 and opens a browser. Stop it with Ctrl+C or Ctrl+D.

Site UI behavior:

- The Features grid uses two columns above 600px and one column on smaller screens. Cards have uniform theme-aware borders, no tinted backgrounds or accent sidebars, short natural-height headings, and subtle link underlines that strengthen on hover or keyboard focus. The installation and video containers also use borders without box shadows. Keep these sections visually understated.
- The landing page places a compact `Pursuits` section after Vision and before Installation. It links to the active `Ch` CLI, the `index_ch` companion search tool, and the legacy `Cha` predecessor. Project names use the same bold `17px` typography as Feature titles, and descriptions, star counts, and statuses use the same `15px` UI scale as Feature descriptions. Each card places a capitalized project name and description on the left, with an inline SVG star/count above a colored status dot (`Active` green, `Companion` accent blue, `Legacy` gray) on the right. The grid uses three columns at wide desktop widths; at `<=768px`, matching the navigation's shared tablet state, it uses two columns and, when the card count is odd, the first card spans both columns via the `:has()` odd-count rule. It collapses to one column at `<=600px`, matching the Features grid's mobile state. Star counts come from `docs/js/projects.js` (`initProjectStars`), which calls the unauthenticated GitHub repos API and caches counts in `localStorage` under `projectStars` for 6 hours. The cache envelope includes a `version` field; bump `CACHE_VERSION` when the cached shape or project set changes to force a clean refresh. Cached values render immediately while stale values refresh in the background; the cards only rerender when a fetched count differs, and the latest cache timestamp is retained even when counts are unchanged. Stale values are kept on fetch failure. The star slot stays `hidden` without JS or when no count is available, so cards never depend on it. Do not switch back to shields.io badge images; they do not match the monochrome theme in dark mode.
- The main vertical scrollbar is hidden in `docs/css/main.css` via `html { scrollbar-width: none }` and `html::-webkit-scrollbar { display: none }`. Horizontal page scrolling is disabled at the root (`html` and `body` use `overflow-x: hidden`); wide rendered content must scroll inside its own code/table container instead of widening the page. Scrolling still works via keyboard, trackpad, and mouse wheel; only visible page scroll gutters are removed. Do not remove the root `overflow-x: hidden` or the page will horizontally scroll again on mobile when the rendered README contains wide tables, long links, or large images.
- The nav row (`docs/index.html` `.links-container`) is centered and always contains only `demo`, `docs`, `github`, and the `theme` toggle. Its typography is fluid from `18px` to `24px` via `clamp()` so it stays prominent on desktop without crowding narrow screens; it may wrap naturally when the viewport is too narrow, but it has no mobile-only hiding or breakpoint-specific font-size state.
- The landing page preview terminal (`docs/index.html` `#demo`) is animated by `docs/js/terminal-demo.js` and styled in `docs/css/main.css` under `.terminal-demo`. It is a multi-scene tour of Ch CLI behavior (direct prompts, verbose response stats, pipes, file/URL/web loading, YouTube scraping, codedump, provider/model switching, interactive commands, export, and continuation). Keep the static fallback HTML in sync with the JS scene content for no-JS viewers. The verbose example shows the full aligned response block, `-v`, and estimated cost; `/state` shows the current compact labels and session cost. Its sample commands, answers, and state rows should reflect the current CLI behavior. It auto-follows vertically while animating until the user manually scrolls; if the user scrolls back near the bottom, auto-follow resumes. Hidden-scrollbar vertical scrolling remains available during and after playback, desktop drag-to-scroll works horizontally, and the animation plays once on load/scroll-in, then stops indefinitely until the page is refreshed. The preview intentionally has no box shadow. Model output streams word-by-word with occasional micro-pauses for a natural token feel while commands and prompts type char-by-char. Clicking/tapping a command line copies it to the clipboard (with `execCommand` fallback for insecure contexts) and each command carries a `title="click to copy"` hint. A hint below the preview lists the interactions with separate desktop and touch variants.
- Terminal preview invariants to preserve when editing `terminal-demo.js`:
  - Hovering must never pause playback. The only pause is a hold while `document.hidden` is true, which exists because browsers throttle background timers to ~1s and would otherwise leave a returning viewer with a crawling, half-finished tour.
  - A generation counter (`genId`) prevents in-flight runs from corrupting the DOM on restart, and only the newest run may clear the `running` flag.
  - `running` guards the scroll-in observer so a tour that is still playing is never restarted underneath itself.
  - `IntersectionObserver` is feature-checked; without it the tour plays once so the preview is never left blank.
  - On bfcache restore (back/forward navigation), `pageshow` with `event.persisted === true` calls `start()` to restart the tour cleanly. Without this, burst-firing in-flight timers and frozen scroll position cause the tour to drain instantly and jump to the bottom.
  - While JS animates, the `<pre>` gets `role="img"` so assistive tech receives the single `aria-label` summary instead of a stream of mutations. No-JS viewers keep the fully readable static text.

Rendered README notes:

- `docs/js/docs.js` converts GitHub-style blockquote alerts (`[!NOTE]`, `[!TIP]`, `[!IMPORTANT]`, `[!WARNING]`, and `[!CAUTION]`) after Marked renders the README. Keep their `docs-alert-*` classes, compact spacing, and theme-aware styles in `docs/css/docs.css` aligned with the supported alert types.
- `docs/js/docs.js` wraps markdown tables in `.docs-table-wrap` after Marked renders the README. Keep horizontal table scrolling on the wrapper, not the `table`, so the table layout stays intact and does not leave an empty full-width bordered area.
- Rendered README code-block copy buttons are vertically centered by `docs/css/docs.css` using absolute positioning within `#docs-content pre`.
- Rendered README images, videos, long links, code blocks, and table wrappers are constrained in `docs/css/docs.css` so mobile screens do not get page-level horizontal scrolling. When adding new rendered-content styling, keep wide elements inside their own `overflow-x: auto` container with `max-width: 100%` / `box-sizing: border-box`; do not let them expand the page width.

It rewrites the deployed origin to the local origin in HTML responses only:

- `site_origin` reads the page's own `<link rel="canonical">` href and uses it as the deployed origin. There is no hardcoded production URL in `run.py`, so changing the domain in `docs/index.html` needs no matching change here.
- `localize` no-ops when there is no canonical tag, when the canonical href is relative, or when the origin already matches the local one. Non-HTML responses are never touched.
- `LocalPreviewHandler.send_head` returns the rewritten bytes with a corrected `Content-Length`, so GET and HEAD both stay consistent.
- Every response gets `Cache-Control: no-store`, which stops browsers from serving stale favicons after the icon set is regenerated.

Why this exists: without the rewrite, a link-preview crawler pointed at localhost reads `og:image` and fetches the deployed image instead of the local one, so asset changes appear to have no effect. Crawlers do not run JavaScript, so the swap has to happen server-side.

When editing `run.py`, keep the rewrite HTML-only and keep `Content-Length` in sync with the rewritten body.

## Documentation Expectations

README claims should match code behavior exactly. Check especially:

- Default model/platform.
- Required vs optional API keys.
- Session save/history requirements.
- Supported flags and aliases.
- Installer side effects.
- Uninstall data deletion.
- Provider names and environment variables.
- AWS Bedrock region count/list.

When a behavior is intentionally limited, document the prerequisite rather than implying it works by default.

## Git And Ignore Notes

The `.gitignore` contains a broad `ch` pattern for local binaries. This can unintentionally ignore files under `cmd/ch/` if they are newly added. There are explicit unignore rules for `cmd/ch/` and `cmd/ch/main_test.go`; add additional unignore rules if adding new files under `cmd/ch/`.

Ignored/generated files include:

- `bin/`
- local `ch` binary
- temp/export/history artifacts
- `~/.ch/cache/` (Models.dev metadata cache, generated on-demand)
- `.DS_Store`
- `*.orig`

## Code Style

- Keep changes small and direct.
- Use `gofmt` on all edited Go files.
- Prefer package-level tests near the changed behavior.
- Avoid adding abstraction unless it removes real duplication or clarifies a tricky path.
- Do not add compatibility shims unless there is persisted data, shipped behavior, or an explicit requirement.
- Keep README examples runnable and consistent with actual flags.
- Do not use em dashes in any code, comments, strings, or documentation.

## Keeping AGENTS.md Up To Date

After completing any non-trivial task, check whether AGENTS.md still reflects reality. You must update it when:

- The user says something like "good job", "well done", "looks good", "ship it", or any similar sign-off that signals the work is done.
- A git commit is made.
- Any of the following change: flags, config fields, platforms, env vars, interactive commands, file structure, test patterns, or website assets.

Do not wait to be asked. Treat AGENTS.md as a living document and keep it current as part of finishing a task.

## Unit Tests

After completing code changes, run one unit-test pass under the Verification Budget above:

```bash
go test -count=1 ./...
```

If you add a new feature, fix a bug, or change behavior, add or update tests in the relevant `_test.go` file alongside the change. Follow the existing patterns:

- Use `t.TempDir()` and `t.Setenv("HOME", ...)` / `t.Setenv("USERPROFILE", ...)` to isolate from the real `~/.ch`.
- Unset provider API keys (`t.Setenv("OPENAI_API_KEY", "")`) in tests that exercise the CLI binary.
- Do not write tests that require network, real API keys, or interactive fzf.

## Quick Triage Checklist

Before final response:

- Did any command use the real `~/.ch`? If yes, disclose it and verify no destructive operation occurred.
- For code changes, did the single `go test -count=1 ./...` pass succeed? If not, report failures and any targeted reruns.
- Were extra builds, race suites, and security scans avoided unless explicitly requested or justified under the Verification Budget?
- Did changed CLI behavior update `README.md` and `ShowHelp`?
- Did config changes include temp-home tests?
- Did installer docs match installer behavior?
- Are new files visible to git and not hidden by `.gitignore`?
- Does `-n / --no-history` skip session saving as expected?
- Are new platforms listed in both `internal/config/config.go` and `README.md`?
