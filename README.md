# Ch

<p align="left">
  <a href="https://opensource.org/licenses/MIT"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="License: MIT"></a>&nbsp;&nbsp;<a href="https://golang.org/"><img src="https://img.shields.io/badge/go-1.26.5+-blue.svg" alt="Go 1.26.5+"></a>&nbsp;&nbsp;<img src="https://img.shields.io/badge/platform-macos%20%7C%20linux-blue" alt="Platform: macOS | Linux"><br>
  <a href="https://github.com/MehmetMHY/ch"><img src="https://img.shields.io/github/stars/MehmetMHY/ch?label=Ch" alt="Ch Stars"></a>&nbsp;&nbsp;<a href="https://github.com/MehmetMHY/cha"><img src="https://img.shields.io/github/stars/MehmetMHY/cha?label=%F0%9F%93%A6%20Cha" alt="Cha Legacy Stars"></a>&nbsp;&nbsp;<a href="https://github.com/MehmetMHY/index_ch"><img src="https://img.shields.io/github/stars/MehmetMHY/index_ch?label=%F0%9F%A7%B0%20IndexCh" alt="IndexCh Companion Stars"></a>
</p>

<details>
<summary><strong>Table of Contents</strong></summary>

- [Overview](#overview)
- [Vision](#vision)
- [Demo](#demo)
- [Quick Start](#quick-start)
- [Features](#features)
- [Companion Search Tool](#companion-search-tool)
- [Installation](#installation)
- [Configuration](#configuration)
  - [API Keys](#api-keys)
  - [Default Settings](#default-settings)
  - [Config File](#config-file)
  - [Local & Open-Source Setup](#local--open-source-setup)
- [Usage](#usage)
  - [Basic Usage](#basic-usage)
  - [Interactive Commands](#interactive-commands)
  - [Advanced Features](#advanced-features)
  - [Web Content Interaction](#web-content-interaction)
- [Platform Compatibility](#platform-compatibility)
- [Website](#website)
- [Development](#development)
  - [Prerequisites](#prerequisites)
  - [Build from Source](#build-from-source)
  - [Build Options](#build-options)
  - [Testing](#testing)
  - [Security Checks](#security-checks)
  - [Version Management](#version-management)
- [Contributing](#contributing)
  - [Development Setup](#development-setup)
  - [Code Standards](#code-standards)
- [Uninstall](#uninstall)
  - [Clean Temporary Files](#clean-temporary-files)
- [License](#license)

</details>

## Overview

**Ch** is a lightweight, GoLang-based CLI tool for AI interaction. As the successor to the now-deprecated [Cha](https://github.com/MehmetMHY/cha/) project, Ch delivers the same core functionality with over 10x faster startup and significantly improved performance. Ch prioritizes speed and efficiency, making it ideal for developers who need rapid AI interaction with minimal overhead and full user control.

> [!TIP]
> **Looking for semantic search across saved sessions?** Check out the [**index_ch**](https://github.com/MehmetMHY/index_ch) companion tool!

## Vision

Ch provides direct terminal access to powerful AI models with minimal overhead, transparent operations, and explicit user control. It integrates seamlessly into developer environments, minimizing context switching and empowering users to leverage AI's full potential through explicit control and flexible, user-driven interactions without automated decisions or hidden costs.

## Demo

Watch the [full demo on YouTube (published on October 20, 2025)](https://www.youtube.com/watch?v=AH0xG1iStf4) to see Ch in action with interactive chat, multi-platform switching, shell session recording, code export, and more. It demonstrates how Ch keeps a lightweight focused core while remaining powerful through integration with other CLI tools.

<p align="left">
  <a href="https://www.youtube.com/watch?v=AH0xG1iStf4">
    <img src="https://github.com/user-attachments/assets/4a0df463-089c-4b91-956d-3ab992874307" alt="Demo GIF" width="100%">
  </a>
</p>

## Quick Start

**Install:**

```bash
curl -fsSL https://raw.githubusercontent.com/MehmetMHY/ch/main/install.sh | bash
```

**Configure:**

```bash
export OPENAI_API_KEY="your-api-key-here"
```

**Start using:**

```bash
ch "What are the key features of Go programming language?"
```

## Features

- **High Performance**: Built for speed with minimal startup overhead
- **Multi-Platform Support**: OpenAI, OpenRouter, Groq, DeepSeek, Anthropic, XAI, Together, Google Gemini, Mistral AI, Amazon Bedrock, and Ollama
- **Multi-Region Support**: Switch between regional endpoints for platforms like Amazon Bedrock (22 AWS regions)
- **Interactive & Direct Modes**: Chat interactively or run single queries
- **Unix Piping**: Pipe any command output or file content directly to Ch
- **Seamless Pipe Output**: Automatically suppresses colors and UI elements when output is piped, perfect for shell pipelines and automation
- **Smart File Handling**: Load text files, PDFs, Word docs (DOCX/ODT/RTF), spreadsheets (XLSX/CSV), and directories. Images are sent natively to vision models; loading with image sending off or in print-only mode supports OCR text extraction
- **Native Image Input**: Attach PNG, JPEG, GIF, and WebP images through `/l` or `-l` with a prompt. Manage individual images with `/i`, or pause/resume image sending with `/i off` / `/i on`
- **Advanced Export**: Interactive chat export with fzf selection and editor integration, with custom filename support (`>custom`) across all export and codedump flows
- **Raw Session Export**: Choose **raw export** in `/e` to save the current chat as resumable session JSON in the current directory, keeping its session filename or using a name supplied with `/e snapshot.json`
- **AI-Suggested Filenames**: When exporting, the current model proposes short snake_case filenames based on chat context. Configurable and fully optional, with a graceful fallback to the deterministic hash-based names.
- **Code Block Export**: Extract and save markdown code blocks with proper file extensions
- **Session State Viewer**: Check aligned session details like model, platform, session file, token usage, and session cost
- **Token Counting**: Estimate token usage for files or piped stdin with model-aware tokenization
- **Verbose Response Stats**: Opt in with `-v` / `--verbose` for aligned, colored usage, timing, output speed, and USD cost statistics on stderr, including totals for the current CLI run
- **Text Editor Integration**: Use your preferred editor for complex prompts
- **Dynamic Switching**: Change models and platforms mid-conversation
- **Smart Model Sorting**: Model lists are sorted newest-first using API-provided timestamps, with alphabetical fallback for platforms that don't provide them
- **Chat Backtracking**: Revert to any point in conversation history
- **Session Continuation**: Automatically save and restore sessions to continue conversations later
- **Session History Search**: Search and load any previous session from history with fuzzy or exact matching. Supports time-based filters (1d, 1w, 1m, 1y), epoch ranges, and direct session file loading. In interactive mode with `save_all_sessions=true`, continuing a loaded session forks it into a new timestamped session file so the original history remains unchanged. Ch also maintains a small latest-session pointer list so `ch -c` can continue from a recent timestamped session without scanning the full temp directory.
- **Code Dump**: Package entire directories for AI analysis (text and document files only). Use `-b`/`--build` for an interactive fzf filename picker (new names via `>custom`) or an explicit name (`ch -b ./src name.txt`); use `-y`/`--yes` to skip all interactive fzf (auto-named, pipe-friendly)
- **Shell Session Recording**: Record terminal sessions and provide them as context to the model
- **Web Scraping & Search**: Built-in URL scraping and web search capabilities
- **Thinking/Reasoning Display**: Shows model thinking tokens (reasoning) in gray before the response, supporting `reasoning_content`, `reasoning` (Ollama), and `<think>` tag formats. In streaming mode, thinking is display-only and is stripped from the saved final assistant response.
- **Clipboard Integration**: Copy AI responses to clipboard with cross-platform support
- **Colored Output**: Platform and model names displayed in distinct colors

## Companion Search Tool

For deeper meaning-based search across saved Ch sessions, use [index_ch](https://github.com/MehmetMHY/index_ch), a companion/add-on tool that indexes local chat history and adds semantic search over past conversations. It exists for heavier archived-chat search, with fzf previews, multiprocessing, embeddings, and Groq-powered reranking, while staying separate so Ch can remain lightweight and focused.

## Installation

```bash
curl -fsSL https://raw.githubusercontent.com/MehmetMHY/ch/main/install.sh | bash
```

**Alternative methods:**

```bash
# using wget
wget -qO- https://raw.githubusercontent.com/MehmetMHY/ch/main/install.sh | bash

# manual clone and install
git clone https://github.com/MehmetMHY/ch.git
cd ch
./install.sh
```

**Uninstall:**

```bash
# safe uninstall with confirmation prompt (recommended)
./install.sh --safe-uninstall

# or uninstall without confirmation
./install.sh --uninstall
```

The installer automatically:

- Checks for Go 1.26.5+ and dependencies (fzf, plus optional yt-dlp, Node.js, and Tesseract OCR).
- Attempts to install missing dependencies via system package managers (apt, brew, pkg, etc.). Node.js 22+ is needed for YouTube scraping; the installer warns if Node.js is missing or too old, or if yt-dlp lacks the runtime/EJS options Ch uses.
- Builds and installs Ch to `~/.ch/bin/ch` with temporary files in `~/.ch/tmp/`.
- Attempts to create a global symlink at `/usr/local/bin/ch` (or `$PREFIX/bin/ch` on Android/Termux).
- If the symlink creation fails due to permissions, it will automatically install to `~/.ch/bin` and provide instructions to add it to your `PATH`.
- Gracefully handles missing tesseract development libraries by building without OCR support. If tesseract dev headers are missing, the app will still install and work normally, image-to-text extraction will simply be disabled.
- When run from an existing local checkout, uses the current checkout as-is and does not run `git pull` automatically.
- On macOS, installer and Makefile builds default `MACOSX_DEPLOYMENT_TARGET` to the running macOS version to match local libraries such as Homebrew Tesseract. An explicitly set target is preserved. These are local builds; targeting an older macOS also requires libraries compatible with that older version.

The standard install does not upgrade Go modules or already-installed CLI tools, though it may install missing dependencies. In a local checkout, `./install.sh -r` or `./install.sh --refresh-deps` refreshes Go modules only and prints a warning that CLI tools are not updated. Use `./install.sh -R` or `./install.sh --refresh-all` to refresh Go modules and update installed CLI tools. The two refresh options are mutually exclusive.

## Configuration

### API Keys

Set up API keys for your chosen platforms. `OPENAI_API_KEY` is required for AI requests when using the default `openai` platform, and `BRAVE_API_KEY` is required for the web search feature. Print-only utility commands such as `ch -l file`, `ch -s URL`, and `ch -t file` do not require an AI provider key unless you also provide a prompt to send the loaded content to a model.

#### Important Note on API Keys

By default, Ch uses the `openai` platform. If you run `ch` without setting the `OPENAI_API_KEY`, you will see an error. Here’s how to get started:

1.  **Set the API Key**: If you want to use OpenAI, set the environment variable:
    ```bash
    export OPENAI_API_KEY="your-openai-key"
    ```
2.  **Switch Platforms**: Use a different platform that you have configured. For example, to use Groq:
    ```bash
    ch -p groq "Hello"
    ```
3.  **Use a Local Model**: For a completely free and offline experience, use [Ollama](https://ollama.com/):
    ```bash
    ch -p ollama "Hello"
    ```

```bash
# commonly used
export OPENAI_API_KEY="your-openai-key"    # for the default OpenAI platform
export BRAVE_API_KEY="your-brave-api-key"  # for web search

# optional
export OPENROUTER_API_KEY="your-openrouter-key"
export GROQ_API_KEY="your-groq-key"
export DEEP_SEEK_API_KEY="your-deepseek-key"
export ANTHROPIC_API_KEY="your-anthropic-key"
export XAI_API_KEY="your-xai-key"
export TOGETHER_API_KEY="your-together-key"
export GEMINI_API_KEY="your-gemini-key"
export MISTRAL_API_KEY="your-mistral-key"
export AWS_BEDROCK_API_KEY="your-bedrock-key"
```

You can find links to obtain API keys below:

| Platform       | Get API Key                                        |
| -------------- | -------------------------------------------------- |
| OpenAI         | https://openai.com/api/                            |
| Brave Search   | https://brave.com/search/api/                      |
| OpenRouter     | https://openrouter.ai/settings/keys                |
| Google Gemini  | https://ai.google.dev/gemini-api/docs/api-key      |
| xAI            | https://x.ai/api                                   |
| Groq           | https://console.groq.com/keys                      |
| Mistral AI     | https://docs.mistral.ai/getting-started/quickstart |
| Anthropic      | https://console.anthropic.com/                     |
| Together AI    | https://docs.together.ai/docs/quickstart           |
| DeepSeek       | https://api-docs.deepseek.com/                     |
| Amazon Bedrock | https://aws.amazon.com/bedrock/                    |

### Default Settings

Customize default platform and model via environment variables:

```bash
# default: openai
export CH_DEFAULT_PLATFORM="groq"

# default: gpt-5.4-mini
export CH_DEFAULT_MODEL="llama3-8b-8192"
```

### Config File

For persistent configuration, create `~/.ch/config.json` to override default settings without needing environment variables:

```json
{
  "default_model": "grok-4-fast-non-reasoning",
  "current_platform": "xai",
  "preferred_editor": "vim",
  "show_search_results": true,
  "show_thinking": true,
  "num_search_results": 10,
  "search_country": "us",
  "search_lang": "en",
  "system_prompt": "You are a helpful assistant.",
  "slow_model_patterns": ["^o\\d+", "^gpt-5$"],
  "reasoning_effort_overrides": [
    { "pattern": "(?i)gpt.*search", "effort": "default" }
  ]
}
```

**Available config options:**

- `default_model` - Set default model (automatically sets current_model if not specified)
- `current_model` - Set current active model
- `current_platform` - Set default platform
- `current_base_url` - Set default base URL/region for multi-region platforms like Amazon Bedrock
- `preferred_editor` - Set preferred text editor (default: "vim")
- `show_search_results` - Show/hide web search results (default: true)
- `num_search_results` - Number of search results to display (default: 5)
- `search_country` - Set the country for web searches (default: "us")
- `search_lang` - Set the language for web searches (default: "en")
- `system_prompt` - Customize the system prompt
- `enable_session_save` - Enable/disable automatic session saving for continuation (default: false)
- `save_all_sessions` - Save all sessions with timestamps instead of overwriting the latest (default: false). When enabled, each session gets a unique timestamped file plus a small latest-session pointer list for fast `ch -c`; when disabled, only the latest session is kept
- `show_thinking` - Show/hide model thinking/reasoning tokens (default: true). When enabled, thinking content is displayed in gray before the response. Supports `reasoning_content`, `reasoning` (Ollama), and `<think>` tag formats. In streaming mode, thinking is display-only and is stripped from the saved final assistant response.
- `slow_model_patterns` - List of regex patterns for models that should use non-streaming mode with a loading animation (default: empty). Example: `["^o\\d+", "^gpt-5$"]`
- `shallow_load_dirs` - Directories to load with only 1-level depth for `/l` and `/e` operations (default: major system directories like `/`, `/home/`, `/usr/`, `$HOME`, etc.). Set to `[]` to disable.
- `ai_name_enable` - Enable AI-suggested filenames in `/e` turn, block, and manual export modes (default: false). When true, the current model is asked to propose short snake_case filenames before each export filename prompt.
- `ai_name_char_threshold` - Minimum non-system chat content (in characters) before AI-suggested filenames are generated (default: 500). Below this, the AI naming step is skipped.
- `ai_name_count` - Number of AI-suggested filename candidates to request per export (default: 8).
- `ai_name_timeout_seconds` - Cancel the AI naming request after this many seconds and fall back to the hash list (default: 15).
- `ai_name_prompt` - Instruction sent to the model when generating filename suggestions. Use `{count}` as a placeholder for `ai_name_count`. The default asks for output as a single fenced `text` code block.
- `reasoning_effort` - Default reasoning effort sent as root-level `reasoning_effort` in chat-completions requests (default: empty, which omits the parameter and preserves the provider default). Supported values are model-specific and discovered from [Models.dev](https://models.dev/) metadata. Example: `"high"`
- `reasoning_effort_overrides` - Ordered model-specific reasoning defaults. Each entry has a regex `pattern` and an `effort`; the first matching pattern wins. Use `"default"` to omit `reasoning_effort` for matching models. A CLI `-r` or explicit `/r` choice takes precedence and is saved with the session; otherwise, a match overrides `reasoning_effort` for that model and switching to a non-matching model restores the configured/session preference. For example, `{"pattern":"(?i)gpt.*search","effort":"default"}` matches model IDs containing `gpt` followed by `search`, regardless of case.
- `reasoning_effort_switch` - Interactive command key for reasoning effort selection (default: `!r`)
- `image_control` - Interactive command key for managing native images (default: `!i`)
- `image_max_size_mb` - Maximum size per native image in MiB (default: 10)
- `image_max_total_size_mb` - Maximum total native image bytes in MiB per session and per request (default: 40). Session storage counts disabled images too; requests count only images being sent
- `models_dev_enabled` - Enable/disable network lookups to [Models.dev](https://models.dev/) for reasoning-effort/image-input capabilities, compression context limits, and optional `--verbose` pricing (default: true). With no available metadata, reasoning values and image capabilities are unverified; `/state` labels an unverified reasoning effort as `high (unverified)`. Existing cached metadata may still be used when network lookups are disabled
- `models_dev_refresh_hours` - Cache refresh interval in hours for the Models.dev catalog (default: 24). Set to 168 for weekly refresh
- `compress_history` - Interactive command key for compressing conversation history (default: `!z`)
- `compress_min_tokens` - Minimum token count in the active context before `/z` will fire (default: 4000). Below this threshold compression is skipped
- Plus all other configuration options using snake_case JSON field names

For a complete list of all configuration options and their defaults, see [internal/config/config.go](./internal/config/config.go). Environment variables take precedence over the config file for default platform and model, while `~/.ch/config.json` provides a convenient way to customize Ch without setting environment variables for each session.

### Local & Open-Source Setup

Ch supports local models via [Ollama](https://ollama.com/), allowing you to run it without relying on third-party services. This provides a completely private, open-source, and offline-capable environment.

1.  **Install Ollama**: Follow the official instructions at [ollama.com](https://ollama.com).
2.  **Pull a model**: `ollama pull llama3`

3.  **Run Ch with Ollama**: `ch -p ollama "What is the capital of France?"`

Since **Ollama** runs locally, no API key is required.

## Usage

### Basic Usage

Across all providers, Ch shows `loading...` in the terminal if a chat request takes 300 ms to produce visible output. The animation clears before the first visible reasoning text or answer. With `show_thinking: false`, it stays until the answer starts. Models matching `slow_model_patterns` still return the full answer at once. Redirected and piped output never includes the animation.

```bash
# interactive mode
ch

# direct query
ch "Explain quantum computing"

# response statistics, in either mode (put flags before the prompt)
ch -v
ch -v "Explain quantum computing"
ch --verbose "Explain quantum computing"
ch --verbose -p ollama -m llama3 "Hello"
ch --verbose "Explain Go" > answer.txt  # stats stay on stderr

# show version
ch --version

# platform-specific query
ch -p groq "Write a Go function to reverse a string"

# model-specific query
ch -m gpt-4o "Create a REST API in Python"

# platform and model together
ch -o openai|gpt-4o "Create a REST API in Python"

# set reasoning effort for a single query
ch -r high "Explain recursion"
ch --reasoning-effort low "Quick summary"
ch -r default "Use the provider default effort"
ch -r medium -p google -m models/gemini-3.7-flash "hello"

# ask the model, then export code blocks from the response to files
ch -e "Write a Python script to sort a list"
ch --export "Write a Python script to sort a list"

# generate a codedump of a directory (auto-named, prints filename)
ch -d ./src

# same as above using the long-form flag
ch --dump ./src

# codedump with fzf filename picker (>custom for a new name, same as /e)
ch -b ./src

# codedump with an explicit output filename
ch -b ./src my_dump.txt

# codedump skipping all interactive fzf (include all files, auto-named)
# note: -y must come before positional args due to flag parsing order
ch -y -d ./src
ch -y -b ./src
ch -y -b ./src my_dump.txt

# load and display file content
ch -l document.pdf
ch -l document.docx  # or .odt, .rtf
ch -l spreadsheet.xlsx
ch -l screenshot.png

# send the actual image to a vision model (no Tesseract required)
ch -l screenshot.png "Explain this screenshot"
ch -l "diagram.png,reference.jpg" "Compare these images"

# scrape web content
ch -l https://example.com
ch -l https://youtube.com/watch?v=example

# save each scrape to a generated file and print only its path
ch -s 'https://www.youtube.com/watch?v=VIDEO_ID' --save

# count tokens in files
ch -t ./README.md
ch -m "gpt-4" -t ./main.go

# count tokens from piped stdin (no file path needed)
cat ./README.md | ch -t

# disable session saving for this run (only works if enable_session_save is true in config)
ch -n "What is AI?"
ch --no-history "Explain quantum computing"

# piping support (colors/UI automatically suppressed)
cat main.py | ch "What does this code do?"
echo "hello world" | ch "Translate to Spanish"
ls -la | ch "Summarize this directory"

# perfect for shell pipelines and automation
ch "list 5 fruits" | grep apple
ch "explain golang" > output.txt
ch -w "golang features" | head -10

# session continuation - requires enable_session_save=true
ch -c                              # continue last session interactively
ch -c "follow up question"         # continue with a new query
ch -c /path/to/history.json        # load custom history file and continue

# session history search - also requires save_all_sessions=true
ch -a                              # fuzzy search and load a previous session
ch -hs                             # same as -a (alias for --history)
ch -a exact                        # exact match search for previous sessions
ch -a 1w                           # filter sessions from the last week
ch -a 1776500000-1776542796        # filter sessions by epoch range
ch -a ch_session_latest.json       # load a specific session file directly
ch --clear                         # clear temporary files and sessions when session saving is enabled

# fetch a session into interactive mode
ch -f session.json                  # load session from current directory, or from ~/.ch/tmp/ if not found locally
ch -f /path/to/session.json        # load session by full path
ch -f                              # fzf pick from saved sessions (requires save_all_sessions=true)
ch -f session.json "query"         # load session then send a single query
```

When restoring a session, context-load summaries such as `Loaded: notes.txt` appear as standalone status lines. The `user:` label is reserved for user prompts.

### Interactive Commands

When in interactive mode (`ch`), use these commands:

Ch commands accept short and full-name slash forms, such as `/m` or `/model`, with the same arguments. The `/h` help picker lists both forms. We are gradually moving toward `/` commands, while existing `!` forms such as `!m` remain supported for compatibility. New commands are slash-only and full names do not add new bang aliases such as `!model`. With default bindings, unrecognized `!` input uses the shell shortcut, so use `/model`, not `!model`.

Short slash aliases follow configured command names, while full-name slash aliases remain available: if `model_switch` is `!choose`, use `!choose`, `/choose`, or `/model`; `/m` is no longer the model command. Explicitly configured bindings and their existing prefix aliases take precedence over full-name aliases on conflicts. The same command handling applies to standalone direct queries and piped input. With default bindings, unrecognized slash-prefixed text is sent as a prompt, not executed as a shell command.

The default shell shortcuts remain distinct: `!` and `!!` run or record shell commands, while `/`, `//`, and `//x` are not shell shortcuts. The named `/x` and `/shell` commands are aliases for `!x`.

- **`/q` / `/quit`** - exit interface
- **`/h` / `/help`** - help page
- **`/state`** - show current state without opening help, using `current date`, `filename` (when session saving is active), `platform name`, `model name`, `reasoning mode`, `total chats`, `total tokens`, and `total cost` rows. All values align with verbose stats using the same compact spacing. Cost includes the restored session and new requests, even without `--verbose`. Estimates use `~`. A fresh session shows zero. Takes no arguments and has no `!state` alias or config setting. Existing configured bindings and their aliases take precedence if they conflict with `/state`.
- **`>state`** - retained help page option with the same output as `/state`.
- **`/c` / `/clear`** - clear chat history and loaded images, preserving the current `/i on/off` image-sending setting
- **`/b` / `/backtrack`** - backtrack messages
- **`/t [buff]` / `/editor [buff]`** - text editor mode; recall saved text with the Up arrow
- **`\`** - multi-line mode (exit with `\`)
- **`/m` / `/model`** - switch models
- **`/o` / `/models`** - select from all models
- **`/p` / `/platform`** - switch platforms
- **`/r [effort]` / `/reasoning [effort]`** - set reasoning effort (or fzf pick if no argument). Use `default` to omit the parameter. Supported values are filtered per model using Models.dev metadata
- **`/l [file/dir]` / `/load [file/dir]`** - load files/dirs. A file path loads directly; a directory opens the file picker. Images are loaded as native attachments; with `/i off`, OCR text is also added when available
- **`/i [on|off]` / `/images [on|off]`** - manage images. With no argument, use fzf to select images to toggle enabled/disabled (Tab selects multiple, Enter toggles selected entries). `off` pauses all image sending; `on` resumes sending individually enabled images
- **`/a [filter]` / `/history [filter]`** - search and load sessions (filters: 1d, 1w, 1m, 1y, exact, <epoch>, <range>). With `save_all_sessions=true`, new messages after `/a` are saved to a new forked session file instead of overwriting the loaded one.
- **`!x`** / **`!`** - record shell session; run a command with `!x cmd`, `! cmd`, or `!cmd` (no space)
- **`/x [cmd]` / `/shell [cmd]`** - same as `!x`: record a shell session without an argument, or run a command and add its output to context
- **`!!x`** / **`!!`** - record shell session (output not saved to history); run a command with `!!x cmd`, `!! cmd`, or `!!cmd` (no space)
- **`/s [url]` / `/scrape [url]`** - scrape URL(s) or from history
- **`/w [query]` / `/search [query]`** - web search or from history
- **`/d` / `/codedump`** - generate codedump
- **`/z` / `/compress`** - compress conversation history. Summarizes the active context into a dense continuation summary, reducing token usage for future prompts while preserving the full transcript for exports, search, and session files. Uses map-reduce chunking for oversized conversations with parallel summarization. Ctrl+C cancels safely without mutating state
- **`/e [file]` / `/export [file]`** - export chat(s) using turn, block, manual, or raw session JSON export. Surrounding quotes (`"`/`'`) are stripped, so `/e "hi.txt"` saves as `hi.txt`
- **`/y` / `/copy`** - add to clipboard
- **`cc`** - quick copy latest response
- **`ctrl+c`** - clear prompt input. At a custom export filename prompt, cancels the export and returns to interactive mode.
- **`ctrl+d`** - exit completely

After saving and exiting `/t`, the complete prompt is added to the current run's input history as one entry, preserving line breaks. Press the Up arrow at `user:` to recall, edit, or resend it, including after a failed or cancelled request or after changing settings with `/r` or `/m`. Multiline prompts remain editable inline, with newline-aware redraws when editing or navigating history. `/t buff` also remembers its saved text, while only loading it into context. Input recall works with session saving disabled and with `-n`; it does not require a successful response. Empty input or an editor error adds no text to input history.

### Advanced Features

**Response Statistics (`-v`, `--verbose`):**

Enable `-v` or `--verbose` when starting Ch to print an aligned statistics block after each model response, in interactive or direct mode. There is no config setting or interactive toggle. Put the flag before positional arguments. Print-only utilities do not produce response statistics or initialize a provider just because this flag is present.

> [!IMPORTANT]
> `-v` now enables verbose stats. Use `ch --version` to print the version. Update any scripts that previously used `ch -v` to check the version.

The block includes request input/output/total tokens, `cached tokens` and reasoning tokens when reported, request duration, `to first token`, `output speed`, request cost, and cumulative request count/input/output/cost/duration. Cumulative token and duration rows use `total input`, `total output`, and `total duration` to distinguish them from request metrics. Both verbose and state output pad labels to 17 characters before a separating space. Optional server timings, such as Ollama load and evaluation durations, appear only when returned; `cache writes` counts cache-write tokens and `prompt eval time` is the prompt-evaluation duration. Stats go exclusively to stderr, with cyan labels, green values, and yellow estimates/unavailable values on terminals. The request value is just `provider/model`, green on success and red on failure/interruption; failures also retain a separate request warning, including in plain text. Redirected stderr is plain text; `NO_COLOR` and `TERM=dumb` disable stats colors. Redirecting stdout does not disable terminal stderr colors.

Illustrative output, not a live pricing quote:

```text
request:          openai/gpt-5.4-mini
input tokens:     1200
output tokens:    150
request tokens:   1350
request duration: 2.4s
to first token:   300ms
output speed:     62.50 tokens/seconds
request cost:     ~$0.001200
total requests:   3
total input:      3200
total output:     450
total duration:   7.1s
total cost:       ~$0.003400
```

Use `/state` to see session details and cumulative session cost, including after `ch -c`. For example, with session saving enabled:

```text
current date:     2026-12-19 12:20:55 MST
filename:         ch_session_1797708045.json
platform name:    openai
model name:       gpt-5.4-mini
reasoning mode:   default
total chats:      1
total tokens:     262
total cost:       ~$0.003400
```

`total tokens` in `/state` is a text-token estimate of the current conversation content, not the accumulated provider usage shown in verbose `total input` and `total output`.

- **Per-request availability:** Every request is handled independently, including after model/provider switches. Missing fields never reuse another request's values. Unsupported timing/rate metrics show `N/A`. Non-streaming requests have no measurable time to first token. Streaming timing begins with the first non-empty answer or reasoning chunk, even when thinking is hidden. Output speed is calculated as output tokens divided by the full request duration, including first-token latency, not gaps between buffered chunks. Rates use `tokens/seconds`. If the token count is estimated, speed is prefixed with `~` too. Output speed is available in both streaming and non-streaming mode. Ollama's compatible endpoint may omit native evaluation timings; Ch does not make extra native API calls to obtain them.
- **Token fallback:** Provider counts take precedence. When absent, local text heuristics use roughly 4 characters/token for prose or 2.8 for syntax-dense code/JSON, plus chat framing overhead. Estimates use only the `~` prefix. Input counts include the full transmitted conversation on every call. Estimates exclude image pixels and unexposed reasoning; incomplete usage is disclosed. No token-counting API calls or arbitrary billing multipliers are used.
- **Cost priority:** Provider-reported USD cost takes precedence, including explicit zero. Otherwise Ch estimates using the exact provider/model's Models.dev pricing, including cache/reasoning rates and the over-200K context tier when available. Catalog-derived costs always carry the `~` prefix and are not invoices. Missing pricing shows `unknown`; Ch never borrows another provider/model's average price. Localhost/loopback Ollama has zero API cost unless a cost is explicitly reported, excluding hardware/electricity. Remote Ollama endpoints are not assumed free.
- **Independent metadata:** Ch fetches Models.dev itself; `index_ch` is not required. Verbose pricing reuses `~/.ch/cache/`, the configured refresh interval, and stale-cache fallback. Pricing refreshes have a 3-second timeout and network eligibility is retried at most once a minute during a run. With `models_dev_enabled: false`, only existing cached prices are used. Provider-reported costs and local Ollama do not trigger pricing lookups.
- **Session cost (`/state`):** Automatic saves and raw exports include per-request charges or available usage for later pricing. Restoring a session replaces the active cost history. New requests add to it. Clearing or backtracking keeps costs already incurred. For older files, Ch estimates each answered turn using its model, prior context, and reply at cached Models.dev prices. This accounts for repeated input and saved compression summaries. Historical cache discounts, image tokens, hidden reasoning, auxiliary calls, and removed turns cannot be reconstructed. If no price is available, the cost shows `unknown`. Mixed coverage can understate spend because only priced requests contribute.
- **Verbose totals (`-v`):** These reset on each CLI launch. Clearing, backtracking, restoring a session, or switching providers does not subtract already incurred usage. `total requests` counts request attempts, including failed/interrupted calls and auxiliary compression/AI filename calls, not just successful chat responses. Auxiliary calls contribute to totals but do not print their own blocks; their usage appears in the next response block or `/state`'s `total cost` row. Accounting runs quietly without `--verbose`, using reported costs and cache-only pricing; only verbose mode permits optional pricing network refreshes. Reading `/state`'s cost does not fetch pricing, send a provider request, or consume a pending verbose block. Total duration sums individual request durations, excluding typing/idle time, post-response rendering, and pricing lookups. Parallel auxiliary requests can therefore add up to more than elapsed wall-clock time.
- **Failures and cancellations:** Recoverable usage is counted, with partial/billing-incomplete usage warnings. Missing billing data cannot be recovered reliably. When some requests have no price, the displayed cost is only the known subtotal and does not identify unpriced requests; it may therefore understate actual spend. If no costs are available it stays `unknown`. Estimates and incomplete-usage warnings persist in cumulative totals after later requests start reporting exact data again.

**Native Images (`/l`, `-l`, and `/i`):**

```text
/l screenshot.png
What is wrong with this layout?
/i off
/m a-text-only-model
Continue using our earlier discussion.
/m a-vision-model
/i on
Look at the screenshot again.
```

- PNG, JPEG, GIF, and WebP files are captured when loaded. Limits default to 10 MiB per image and 40 MiB total per session/request, configurable with `image_max_size_mb` and `image_max_total_size_mb` in `~/.ch/config.json`. Use positive whole numbers; omitted options or `0` use the defaults. MiB means 1,048,576 bytes. File contents determine the MIME type. Convert BMP/TIFF images to a supported format for native input. Providers may impose stricter size, format, or animation restrictions.
- `/l` and `ch -l image.png "prompt"` send the actual image bytes. Native image input works without Tesseract and in non-CGO builds. `ch -l image.png` without a prompt continues to print metadata/OCR text and does not make an AI request.
- Set `/i off` before loading an image to add its OCR text to context while keeping the native attachment for later `/i on`. OCR requires a CGO-enabled build with Tesseract available. If OCR is unavailable or fails, Ch warns and retains the image without extracted text; images with no detected text still load normally. Pausing images already loaded does not extract text retroactively: reload them with sending off to run OCR. Extracted text remains in context after image sending resumes and is preserved in saved sessions. This also applies to `-l` with a prompt when continuing a session saved with image sending off.
- Other documents retain their existing text-extraction behavior. Image URLs are not native attachments; URL loading retains its existing scraping behavior.
- Images remain in context for follow-up questions and are resent with subsequent requests until disabled, backtracked past their load, or cleared. `/i off` pauses sending without deleting images; `/i on` respects each image's individual enabled/disabled setting. The picker changes individual settings even while global sending is off.
- `/c` removes loaded images and conversation history but preserves the global image-sending setting. After `/i off`, clearing history and loading another image keeps image sending off until you use `/i on`.
- Known text-only models are rejected before sending enabled images, with instructions to pause image sending or switch models. Missing capability metadata permits an unverified image attempt on supported transports. Provider errors preserve loaded images, so you can change settings and retry. There is no automatic OCR fallback or model switching.
- Image transport is enabled for Ch's OpenAI, OpenRouter, Groq, Anthropic, xAI, Ollama, Together, Google, and Mistral chat-completions endpoints, subject to the selected model's capabilities. DeepSeek, Amazon Bedrock, and custom platforms are not enabled by default. For a compatible custom endpoint, set `"image_input": true` in that platform's configuration; `false` disables image transport. This override controls the endpoint transport, not the model's advertised capabilities.
- With session saving enabled, captured image bytes are stored once in the session JSON, alongside references from history. Continued sessions work even if the original file moves or is deleted. Global and individual image settings persist. `-n` / `--no-history` prevents session saving for the run.
- `/z` compresses textual context while retaining original image attachments. The text summarizer is explicitly told that image pixels are not part of its transcript. Disabling an image removes its payload from future requests, but does not erase information already present in replies or summaries.
- `/state` shows active/total image counts and active image size, for example `images: 1/1 active (0.15 MB)`. Size uses decimal MB (1,000,000 bytes), rounded to at most two decimal places with trailing zeros removed. Positive sizes display at least `0.01 MB`; no active image bytes display `0 MB`. Text-token estimates do not include image token usage. Text exports include image filenames/markers, not binary payloads. Auxiliary filename-suggestion requests remain text-only.

For example, to raise Ch's limits to 20 MiB per image and 80 MiB total, add these settings to `~/.ch/config.json` and start a new Ch process:

```json
{
  "image_max_size_mb": 20,
  "image_max_total_size_mb": 80
}
```

These limits also apply when sending images restored from sessions. Changing them does not delete saved images; disable images with `/i` or raise the limits if a continued session exceeds the configured sending limits.

**Code Export (`-e` flag):**

- Automatically detects programming languages
- Saves with proper file extensions
- Supports 25+ languages and file types

**Interactive Export (`/e` and `/e [file]`):**

Offers four modes for exporting chat history:

1.  **turn export**: Select individual user prompts and bot responses to export. Uses `>all` option to quickly select everything. Opens editor for final review before saving.
2.  **block export**: Extracts all code blocks from your entire chat history. Lets you save each snippet individually, intelligently suggesting file names and extensions based on the code's language and content. Presents a prioritized list of suggested new names and existing files (marked with `[w]` for overwrite).
3.  **manual export**: Allows you to select specific chat entries, which are then combined into a single file for you to edit and save manually. Also benefits from the smart file-saving interface.
4.  **raw export**: Saves the complete current chat in Ch's resumable session JSON format directly to the directory where you launched Ch. Keeps the current session's filename (for example, `ch_session_1793508174.json` or `ch_session_latest.json`); if the chat has no session filename yet, uses `ch_session_<timestamp>.json`. No editor, filename picker, or AI naming request is involved.

Optional: Provide a filename (`/e output.txt`) to skip the file selection step and save directly to that file.

**Raw Session JSON:**

Use `/e` and select **raw export** as a shortcut for copying your session out of `~/.ch/tmp/`. To choose a different name, enter `/e snapshot.json` and select **raw export**. The snapshot includes the full history, loaded context, model/platform/base URL, reasoning effort, compression summaries, captured images, and image settings. It reflects the current chat, including changes since the last automatic save.

On success, Ch prints `exported to <full path>` in yellow, matching the other interactive export confirmations.

Raw export also works with automatic session saving disabled or with `-n` / `--no-history`: it writes only the explicitly requested export, without saving to `~/.ch/tmp/`, changing the active session file, or triggering a session fork. An existing destination file is overwritten, except that exporting onto the active session file itself is rejected; supply a different filename in that case. Resume the exported chat with `ch -f snapshot.json` (`enable_session_save=true` is required for session loading).

**Custom Filenames:**

Every filename selection step in the export flows (turn, block, manual, and `-e`/`--export` code blocks) supports entering a custom name via the `>custom` sentinel:

- **`>custom`**: Select the `>custom` entry at the top of the fzf list, then type a filename when prompted and press Enter. Press `Ctrl+C` or `Ctrl+D` at the filename prompt to cancel the export and return to interactive mode.
- **Enter**: Selects/overwrites the highlighted list item. This is how you overwrite an existing file (files already in the directory are listed and marked `[w]`).

New filenames are entered only through `>custom`; typing a query that matches nothing cancels the export instead of creating a file, so a fuzzy near-match never silently overwrites the wrong file. Custom names preserve spaces, uppercase, dots, and dashes as typed; path separators (`/`) are stripped so the file stays in the current directory. No extension is auto-appended, so include one if you want one (e.g. `my notes.txt`). Blank filename input, `Ctrl+C`, and `Ctrl+D` cancel the export without exiting Ch. When a filename is passed directly to `/e`, surrounding quotes are stripped (`/e "hi.txt"` saves as `hi.txt`).

**AI-Suggested Filenames:**

When you reach a filename selection step in `/e` turn, block, or manual export, Ch asks the currently selected model to propose a few short, `snake_case` filenames that summarize what's being saved. The model receives the full chat history plus the content being exported, so the suggestions are context-aware. AI suggestions appear at the top of the fzf list (always with a `.txt` extension), followed by the regular `ch_<hash>.<ext>` options and existing files in the directory.

Behavior notes:

- A spinner ("Loading...") is shown while the model responds. Pressing Ctrl+C aborts the export, matching how other spinners behave in Ch.
- If the chat history is short (default: under 500 characters of non-system content), AI naming is skipped automatically. There isn't enough context for useful names yet.
- If the model takes longer than the configured timeout (default 15 seconds) to respond, the request is cancelled and Ch falls back to the hash-based list.
- If the model fails, returns nothing usable, or AI naming is disabled, Ch silently falls back to the existing hash-based filename list.
- Output is parsed from a fenced code block tagged `text` for reliable extraction across providers, and each name is sanitized (lowercase, `[a-z0-9_]` only, deduped, capped at 40 characters).

Configurable via `~/.ch/config.json`. Example showing how to enable AI naming with all available keys:

````json
{
  "ai_name_enable": true,
  "ai_name_char_threshold": 500,
  "ai_name_count": 8,
  "ai_name_timeout_seconds": 15,
  "ai_name_prompt": "Based on the conversation above, propose {count} short filenames that best summarize what's being saved.\n\nRules for each name:\n- lowercase only\n- words separated by underscores\n- 1 to 4 words per name\n- no file extension\n- no punctuation, no quotes, no spaces, no commentary\n\nOutput format: respond with EXACTLY one fenced code block tagged \"text\", containing one filename per line and nothing else. Example:\n\n```text\nhello_world\napi_request_handler\nparse_json\n```\n\nDo not include any text before or after the code block."
}
````

AI-suggested filenames are disabled by default. Set `ai_name_enable` to `true` in your config to enable them. Use `{count}` as a placeholder in `ai_name_prompt` to substitute `ai_name_count` at request time.

**URL Scraping (`/s` and `-l` with URLs):**

- Supports regular web pages and YouTube videos
- Extracts clean text content from web pages using a built-in parser
- YouTube videos include metadata and subtitle extraction via yt-dlp. Subtitles are compacted (cue numbers, milliseconds, and blank lines stripped; `>>` speaker markers preserved) to reduce token usage without losing transcript content.
- Multiple URL support: `/s https://site1.com https://site2.com`
- Interactive URL selection: When called without arguments (`/s`), scans chat history for all URLs, removes duplicates, and presents them via fzf for multi-selection with tab key
- Integrated with file loading: `ch -l https://example.com`

**Web Search (`/w`):**

- Built-in Brave Search integration via the Brave Search API
- Requires `BRAVE_API_KEY` to be set in your environment variables
- Usage: `/w "search query"` or `/w` to select a sentence from chat history
- Results are automatically added to conversation context
- No need for external tools, but requires an API key

**Clipboard Copy (`/y`):**

- Four copy modes: **turn copy** (select individual prompts and responses), **block copy** (extract code blocks), **manual copy** (select responses with editor), **link copy** (select URLs)
- Use `>all` option at the top of any list to quickly select everything
- Edit content in your preferred editor before copying (manual mode)
- Cross-platform clipboard support (macOS, Linux, Android/Termux, Windows)
- Usage: `/y` then select mode and items to copy

### Web Content Interaction

The `-s` and `-w` flags in the terminal CLI are used for web content interaction:

#### `-s` flag (Scrape URL)

- Usage: `ch -s <URL>`
- Optional save: `ch -s <URL> --save` also saves each successful scrape to a generated `.txt` file in the current directory.
- Function: Scrapes content from the specified URL.
- Supports scraping normal web pages and YouTube videos.
- For normal web pages, it fetches and extracts clean text content from the HTML.
- For YouTube URLs, it uses `yt-dlp` to extract metadata and subtitles. Subtitles are compacted to reduce token usage (cue numbers, milliseconds, and blank lines removed; `>>` speaker markers preserved).
- Quote YouTube URLs in your shell: `ch -s 'https://www.youtube.com/watch?v=OHiKsF0JXPk'`.
- If subtitle downloading fails, the scrape result still contains metadata and a `Subtitles unavailable` diagnostic from `yt-dlp`. Missing English SRT subtitles and empty subtitle files are also reported explicitly. See [YouTube subtitle troubleshooting](#youtube-subtitle-troubleshooting) for rate-limit and JavaScript-runtime guidance.
- Without `--save`, the scraped content is printed directly to stdout. With `--save` and no prompt, the scrape is written to a file and stdout contains only the absolute file path for each successful URL, with no scrape text or status label.
- All URLs use filenames such as `ch_scrape_aB3xK9pQ.txt`, with an eight-character random ID generated using the same method as codedumps. Each saved scrape retains its source URL in the content. If a generated name already exists, Ch adds `_1`, `_2`, and so on rather than overwriting it. Multiple URLs create one file per successful scrape.
- `--save` saves the scraped source content, including when a prompt is also supplied. With a prompt, the model response remains on stdout and absolute saved paths are reported on stderr. `--save` requires `-s` and does not apply to `-l` or interactive `/s`.

##### YouTube subtitle troubleshooting

Ch asks `yt-dlp` for video metadata and English subtitles in separate requests. YouTube may allow metadata but rate-limit the subtitle request with HTTP 429. Ch retains the metadata and reports `Subtitles unavailable`, but there is no transcript. Ch does not transcribe the video's audio as a fallback. Wait before retrying and avoid repeated requests. A 429 does not by itself indicate a malformed URL, and installing a JavaScript runtime does not bypass YouTube's rate limits.

YouTube (Google) regularly changes its site and restrictions on automated access, so `yt-dlp` must continually adapt and scraping may temporarily stop working or become unreliable. Keep yt-dlp current as well as Node.js.

Ch explicitly configures yt-dlp to use [Node.js](https://nodejs.org/) as its JavaScript runtime and enables the EJS challenge solver download from GitHub. Install Node.js 22 or newer and make sure the `node` executable is on `PATH` when starting Ch. The installer checks for Node.js and attempts to install it as an optional dependency, but a system package repository may only provide an older release. In that case, install a current version from [nodejs.org](https://nodejs.org/). Check with `node --version`. Use a recent yt-dlp release that supports `--js-runtimes` and `--remote-components`; the installer warns if those options are not listed by the installed yt-dlp. The standard installer does not upgrade already-installed tools, but `./install.sh -R` does.

The EJS solver script is downloaded by yt-dlp from GitHub when needed, so GitHub access may be required. To test a video's original English automatic captions directly:

```sh
yt-dlp --js-runtimes node --remote-components ejs:github \
  --no-playlist --write-auto-subs --sub-langs en-orig --sub-format srt --skip-download \
  'https://www.youtube.com/watch?v=VIDEO_ID'
```

Ch uses the video metadata to select one English SRT track before downloading. It prefers manual English captions, then automatic `en-orig`, `en`, and other English variants, in that order. If the first track fails or contains no usable text, Ch can try one alternative within the same 30-second subtitle timeout. It stops on HTTP 429. Without an English SRT track, Ch returns metadata alone with a diagnostic. EJS/runtime warnings are separate from HTTP 429 errors. For more details, see the current [`yt-dlp` EJS guidance](https://github.com/yt-dlp/yt-dlp/wiki/EJS).

#### `-w` flag (Web Search)

- Usage: `ch -w <search query>`
- Function: Performs a web search using the Brave Search API.
- Requires `BRAVE_API_KEY` environment variable to be set.
- Fetches search results from Brave Search.
- Prints the formatted search results (title, URL, description) to the terminal.

Both commands help in integrating external web content and search results into CLI workflow with Ch.

## Platform Compatibility

Ch supports multiple AI platforms with seamless switching:

| Platform       | Models                      | Environment Variable  | Regions/Endpoints |
| -------------- | --------------------------- | --------------------- | ----------------- |
| OpenAI         | GPT-4o, GPT-4o-mini, etc.   | `OPENAI_API_KEY`      | 1                 |
| OpenRouter     | Various models              | `OPENROUTER_API_KEY`  | 1                 |
| Groq           | Llama3, Mixtral, etc.       | `GROQ_API_KEY`        | 1                 |
| DeepSeek       | DeepSeek-Chat, etc.         | `DEEP_SEEK_API_KEY`   | 1                 |
| Anthropic      | Claude-3.5, etc.            | `ANTHROPIC_API_KEY`   | 1                 |
| xAI            | Grok models                 | `XAI_API_KEY`         | 1                 |
| Together       | Serverless chat models      | `TOGETHER_API_KEY`    | 1                 |
| Google         | Gemini models               | `GEMINI_API_KEY`      | 1                 |
| Mistral        | Mistral-tiny, small, etc.   | `MISTRAL_API_KEY`     | 1                 |
| Amazon Bedrock | Claude, Llama, Mistral, etc | `AWS_BEDROCK_API_KEY` | 22                |
| Ollama         | Local models (Llama3, etc)  | (none)                | 1                 |

Switch platforms during conversation:

```bash
/p groq
/p anthropic
/m gpt-4o
```

**Multi-Region Platforms:**

Some platforms like Amazon Bedrock support multiple regions. When switching to a multi-region platform, you'll be prompted to select a region before choosing a model:

```bash
/p amazon
# Prompts: region: (select from 22 AWS regions)
# Prompts: model: (select from available models in that region)
```

Supported AWS Bedrock regions: US East (N. Virginia, Ohio), US West (Oregon), Asia Pacific (Tokyo, Seoul, Osaka, Mumbai, Hyderabad, Singapore, Sydney), Canada (Central), Europe (Frankfurt, Ireland, London, Milan, Paris, Spain, Stockholm, Zurich), South America (São Paulo), and AWS GovCloud (US-East, US-West).

## Website

The project website is hosted on **[GitHub Pages](https://docs.github.com/en/pages)** at: https://mehmetmhy.github.io/ch/

The website source is located in the [`docs/`](./docs/) directory. To run the website locally, you need Python 3 installed. Run the server with either of the following commands:

```bash
cd docs
./run.py
# or
python3 run.py
```

The server starts on port `8000` by default. If that port is taken, it automatically tries the next available port up to `8099`. Press `Ctrl+C` or `Ctrl+D` to stop the server.

The landing page includes an animated terminal preview that plays a multi-scene tour of common Ch workflows (direct prompts, `-v` response statistics, pipes, file/URL/web loading, YouTube scraping, codedump, provider/model switching, aligned `/state` output with session cost, export, and continuation). Sample output and pricing are illustrative, and verbose stats use stderr. The preview auto-follows while animating, supports manual scrolling, lets you click a command line to copy it, and degrades to matching readable static text without JavaScript.

## Development

Contributor and coding-agent guidance is available in [AGENTS.md](./AGENTS.md).

### Prerequisites

- [Go 1.26.5 or higher](https://go.dev/dl/)
- [fzf](https://github.com/junegunn/fzf) for interactive selections
- [yt-dlp](https://github.com/yt-dlp/yt-dlp) for [YouTube](https://www.youtube.com/) video scraping
- [Node.js 22+](https://nodejs.org/) as yt-dlp's JavaScript runtime for YouTube scraping. The installer attempts to install it as an optional dependency and warns if the installed version is too old.
- [Tesseract OCR](https://github.com/tesseract-ocr/tesseract) **(optional)** for image-to-text extraction from images. The installer will warn you if it's missing.
- [gosec](https://github.com/securego/gosec) for local security scanning (`go install github.com/securego/gosec/v2/cmd/gosec@latest`)
- [Gitleaks](https://github.com/gitleaks/gitleaks) for secret scanning (`brew install gitleaks` on macOS)
- [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) for Go vulnerability scanning (`go install golang.org/x/vuln/cmd/govulncheck@latest`)
- [Docker](https://www.docker.com/) **(optional)** for `./.install_test.sh`, which tests the installer on a clean machine
- `BRAVE_API_KEY` for web search (see [API Keys](#api-keys))
- **Clipboard utils (auto-detected)**: [pbcopy](https://ss64.com/mac/pbcopy.html), [xclip](https://github.com/astrand/xclip), [xsel](https://github.com/kfish/xsel), [wl-copy](https://man.archlinux.org/man/wl-copy.1.en), [termux-clipboard-set](https://wiki.termux.com/wiki/Termux-clipboard-set)
- [Vim](https://www.vim.org/) but [Helix IDE](https://helix-editor.com/) is recommended

Instead of installing gosec, Gitleaks, and govulncheck by hand, you can run `./install.sh --dev-setup` once to install all three security tools and activate the fast pre-commit hook in a single step.

### Build from Source

```bash
git clone https://github.com/MehmetMHY/ch.git

cd ch

# build locally without installing
./install.sh -b
```

### Build Options

```bash
# using the install script (local build options)
./install.sh -b     # build locally without installing
./install.sh -r     # refresh Go module dependencies only
./install.sh -R     # refresh Go modules and update installed CLI tools, then install
./install.sh -R -b  # refresh Go modules and update installed CLI tools, then build
./install.sh -v     # update version in Makefile interactively
./install.sh -c     # run unit tests with a pass/fail summary
./install.sh -k     # run gosec, gitleaks, and govulncheck with a pass/fail summary
./install.sh -d     # dev setup: install security tools and activate the fast pre-commit hook
./install.sh -h     # show help with all options

# using Make directly
make install  # install to $GOPATH/bin
make clean    # clean build artifacts
make test     # run tests
make lint     # run linter
make fmt      # format code
make security # run gosec and govulncheck
make verify   # full gate: fmt, vet, tests, security (portable, CI-agnostic)
make install-hooks # enable the local pre-commit hook (fmt-check + staged gitleaks)
make dev      # build and run in dev mode
```

### Testing

Run all tests:

```bash
make test
```

Quick pass/fail summary via the install script:

```bash
./install.sh -c
```

Per-function coverage report:

```bash
go test -coverprofile=/tmp/cover.out ./... && go tool cover -func=/tmp/cover.out
```

Test the installer on a clean machine (requires [Docker](https://www.docker.com/)):

```bash
./.install_test.sh
```

`.install_test.sh` builds a minimal Ubuntu image with only Go pre-installed, then runs the real `curl | bash` install command inside a throwaway container and reports pass/fail. Installer progress is streamed live; the fresh dependency installation and build can take several minutes. This verifies the end-to-end install flow without touching your own system.

### Security Checks

Local security checks use [gosec](https://github.com/securego/gosec) for source scanning, [Gitleaks](https://github.com/gitleaks/gitleaks) for secret scanning, and `govulncheck` for known Go vulnerabilities.

Install gosec once:

```bash
go install github.com/securego/gosec/v2/cmd/gosec@latest
```

Install Gitleaks once:

```bash
brew install gitleaks
```

Run the checks:

```bash
make security-static   # gosec ./...
make security-secrets  # gitleaks git --no-banner --redact .
make security-secrets-working # gitleaks dir --no-banner --redact .
make security-vuln     # go mod verify + govulncheck ./...
make security          # all checks
make verify            # full gate: fmt-check, vet, tests, and security
```

`make verify` bundles the entire quality gate into one portable command. It is intentionally provider-agnostic: any executor (a self-hosted runner or a manual pre-merge check) can run `make verify` without tying the project to a specific CI vendor.

`make build` runs `security-static` before compiling. To set up local development in one step (install `gosec`, `gitleaks`, and `govulncheck`, then activate the fast pre-commit hook):

```bash
./install.sh --dev-setup
git config --get core.hooksPath  # should print .githooks
```

If you only want to activate the pre-commit hook (and already have the tools installed), you can run `make install-hooks` directly instead.

The pre-commit hook runs only fast checks to keep commits snappy (~1s total):

- **pre-commit** runs `fmt-check` and staged-change Gitleaks scanning before allowing a commit.

The previous heavy pre-commit checks (unit tests, `gosec`, working-tree Gitleaks) and the pre-push hook (`govulncheck`) have been removed to keep day-to-day development fast. For on-demand deep security checks, run:

```bash
./install.sh --security
# or
./install.sh -k
```

This runs `gosec`, `gitleaks` (committed history + working tree), and `govulncheck` in sequence and prints a combined pass/fail summary.

Local maintenance commands also work with redirected stdin or from automation. Maintenance flags remain unavailable when the installer script itself is piped into Bash.

After upgrading Go, if a scanner reports unsupported export data or a Go version mismatch, rebuild the tools with the current Go version:

```bash
go install github.com/securego/gosec/v2/cmd/gosec@latest
go install golang.org/x/vuln/cmd/govulncheck@latest
```

These commands replace the scanner binaries in `GOBIN` (or `GOPATH/bin` by default) without changing Ch's module dependencies. If the latest tools still do not support the new Go release, use a supported Go toolchain for scanning until the tools add support. A scanner compatibility failure means the scan is incomplete.

Use the latest security-patched release of the supported Go branch. Currently, `gosec` v2.29.0 cannot read Go 1.27 export data; use Go 1.26.11 for the supported fallback:

```bash
GOTOOLCHAIN=go1.26.11 bash install.sh -k
```

This selects Go only for that command, downloading the toolchain if needed. It does not change your default Go installation or pin the project. Avoid falling back to Go 1.26.10 or earlier: current vulnerability checks flag standard-library issues fixed in Go 1.26.11.

Git hooks are local Git configuration, so they are not activated just by cloning the repository. Run `./install.sh --dev-setup` (or `make install-hooks`) once in each checkout where you want commits to be blocked by the fast security gate.

For secret testing, stage the file first and run the staged scanner:

```bash
git add --all
make security-secrets-staged
```

If the file was already committed and the staged change is only a rename or mode change, the staged diff can be empty. Run the working-tree scanner for that case:

```bash
make security-secrets-working
```

`gitleaks git .` scans committed history, not arbitrary untracked working-tree files, so it will not catch a newly created file until it is staged or committed. `gitleaks dir .` scans the current checkout.

When using `./install.sh -b` for a local repository build, the installer checks the development security tools required by `make build`: it installs `gosec` with `go install` if missing, installs Gitleaks via Homebrew on macOS when possible, and otherwise prints manual Gitleaks install guidance.

### Version Management

Check the installed version:

```bash
ch --version
```

This prints `ch <version>` and exits before any provider or config initialization, so it works without an API key. `-v` is the short form of `--verbose`, not a version flag.

Update the project version interactively:

```bash
./install.sh -v
```

The installer's `-v` / `--version` maintenance option is separate from Ch's CLI flags and remains unchanged.

This will:

- Display the current version from Makefile
- Offer semantic version bump options (patch, minor, major)
- Allow custom version input
- Update the VERSION in Makefile automatically

The Makefile `VERSION` line is the single source of truth. Both `make build` and the installer's direct `go build` path inject the same ldflags, so curl|bash and make-built binaries report the same version. A raw `go build` without ldflags reports the `dev` fallback.

## Contributing

Contributions are welcome! Here's how to get started:

1. **Report Issues**: [Open an issue](https://github.com/MehmetMHY/ch/issues) for bugs or feature requests
2. **Submit Pull Requests**: Fork, make changes, and submit a PR
3. **Improve Documentation**: Help enhance README, examples, or guides

### Development Setup

```bash
git clone https://github.com/MehmetMHY/ch.git

cd ch

# refresh dependencies and CLI tools, then build
./install.sh -R -b

# install security tools and activate the fast pre-commit hook
./install.sh --dev-setup

make dev
```

### Code Standards

- Follow existing Go conventions
- Run `make fmt` and `make lint` before submitting
- Test your changes thoroughly
- Update documentation as needed
- To add new slow models, add regex patterns to `slow_model_patterns` in `~/.ch/config.json`
- To set a default reasoning effort, add `reasoning_effort` to `~/.ch/config.json` (e.g. `"reasoning_effort": "high"`)
- To set model-specific reasoning defaults, add ordered `{ "pattern": "...", "effort": "..." }` entries to `reasoning_effort_overrides`; use `"default"` to omit the request parameter for matching models

## Uninstall

Use `--safe-uninstall` for a confirmation prompt before deletion (recommended). Both uninstall modes remove `~/.ch`, including config, history, sessions, and temporary files. The `--uninstall` flag deletes immediately without confirmation.

```bash
# safe uninstall with confirmation prompt (recommended)
./install.sh --safe-uninstall

# or uninstall without confirmation
./install.sh --uninstall
```

Manual uninstall:

```bash
# manual uninstall for Unix-based systems
sudo rm -f /usr/local/bin/ch
rm -rf ~/.ch

# manual uninstall for Android/Termux systems
rm -f $PREFIX/bin/ch
rm -rf ~/.ch
```

### Clean Temporary Files

If you want to safely remove all Ch temporary files without uninstalling the application:

```bash
[ -d "${HOME}/.ch/tmp/" ] && rm -rf "${HOME}/.ch/tmp/"
```

This is useful for reclaiming disk space if temporary files from shell sessions, file loads, or other operations have accumulated.

The Models.dev metadata cache is stored at `~/.ch/cache/` and can be safely removed if needed. With metadata enabled, Ch re-fetches it on the next reasoning-effort, native-image, compression-limit, or verbose-pricing lookup:

```bash
[ -d "${HOME}/.ch/cache/" ] && rm -rf "${HOME}/.ch/cache/"
```

## License

Ch is licensed under the **MIT License**. See [LICENSE](./LICENSE) for details.
