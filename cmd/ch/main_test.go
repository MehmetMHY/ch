package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MehmetMHY/ch/internal/chat"
	chconfig "github.com/MehmetMHY/ch/internal/config"
	"github.com/MehmetMHY/ch/internal/platform"
	"github.com/MehmetMHY/ch/internal/ui"
	"github.com/MehmetMHY/ch/pkg/types"
	"github.com/ergochat/readline"
)

// testBinPath is the path to the ch binary compiled once for the whole test
// package. Building it a single time in TestMain avoids the multi-second cost
// of rebuilding it for every exec-based test.
var testBinPath string

func stateTestRow(label, value string) string {
	return fmt.Sprintf("%-17s %s", label+":", value)
}

func TestVerboseCLI(t *testing.T) {
	for _, tc := range []struct {
		name                                         string
		verbose, slow, piped, loaded, missing, short bool
	}{
		{name: "streaming", verbose: true},
		{name: "non-streaming", verbose: true, slow: true},
		{name: "piped input", verbose: true, piped: true},
		{name: "loaded context", verbose: true, loaded: true},
		{name: "unavailable stats", verbose: true, missing: true},
		{name: "disabled"},
		{name: "short streaming", verbose: true, short: true},
		{name: "short non-streaming", verbose: true, slow: true, short: true},
		{name: "short piped input", verbose: true, piped: true, short: true},
		{name: "short loaded context", verbose: true, loaded: true, short: true},
		{name: "short disabled", short: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Error(err)
				}
				// Custom endpoints must not receive optional OpenAI stream options.
				if _, ok := payload["stream_options"]; ok {
					t.Error("custom endpoint received stream_options")
				}
				usage := `,"usage":{"prompt_tokens":30,"completion_tokens":7,"cost":0.0123}`
				if tc.missing {
					usage = ""
					// Redirected output stays clean even past the spinner delay.
					time.Sleep(350 * time.Millisecond)
				}
				if tc.slow {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"choices":[{"message":{"content":"ANSWER"}}]`+usage+`}`)
				} else {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ANSWER\"}}]}\n\n")
					fmt.Fprint(w, "data: {\"choices\":[]"+usage+"}\n\ndata: [DONE]\n\n")
				}
			}))
			defer server.Close()
			cfg := map[string]any{
				"models_dev_enabled": false,
				"platforms":          map[string]any{"statsfake": map[string]any{"name": "statsfake", "base_url": server.URL + "/v1", "env_name": "CH_STATS_TEST_KEY"}},
			}
			if tc.slow {
				cfg["slow_model_patterns"] = []string{".*"}
			}
			writeChConfig(t, home, cfg)
			args := []string{"-n", "--verbose=false"}
			if tc.verbose {
				args[1] = "--verbose"
			}
			if tc.short {
				args[1] = "-v=false"
				if tc.verbose {
					args[1] = "-v"
				}
			}
			if tc.loaded {
				file := filepath.Join(home, "input.txt")
				if err := os.WriteFile(file, []byte("loaded context"), 0600); err != nil {
					t.Fatal(err)
				}
				args = append(args, "-l", file)
			}
			args = append(args, "hello")
			cmd := exec.Command(testBinPath, args...)
			cmd.Env = filteredEnv(os.Environ(), map[string]string{
				"HOME": home, "USERPROFILE": home, "CH_DEFAULT_PLATFORM": "statsfake", "CH_DEFAULT_MODEL": "test-model", "CH_STATS_TEST_KEY": "fake",
			}, "OPENAI_API_KEY")
			if tc.piped {
				cmd.Stdin = strings.NewReader("piped context")
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("CLI: %v\n%s", err, stderr.String())
			}
			if stdout.String() != "ANSWER\n" {
				t.Fatalf("stdout contaminated or answer missing: %q", stdout.String())
			}
			if !tc.verbose {
				if stderr.Len() != 0 {
					t.Fatalf("disabled stats: %s", stderr.String())
				}
				return
			}
			out := stderr.String()
			if strings.Contains(out, "\033[") || strings.Count(out, "request:") != 1 {
				t.Fatal(out)
			}
			for _, removed := range []string{" (estimated)", " (end-to-end)", " (complete)", "generation rate:"} {
				if strings.Contains(out, removed) {
					t.Fatalf("verbose output still contains %q: %s", removed, out)
				}
			}
			for _, label := range []string{"input tokens:", "output tokens:", "request tokens:", "to first token:", "request duration:", "output speed:", "total input:", "total output:", "total duration:", "total cost:"} {
				if !strings.Contains(out, label) {
					t.Errorf("missing %q in %s", label, out)
				}
			}
			if tc.missing {
				if !strings.Contains(out, "~") || !strings.Contains(out, "unknown") {
					t.Fatal(out)
				}
			} else if !strings.Contains(out, "$0.012300") || strings.Contains(out, "~") {
				t.Fatal(out)
			}
		})
	}
}

func TestVerboseUtilityFlags(t *testing.T) {
	file := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(file, []byte("utility content"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, verboseFlag := range []string{"-v", "--verbose"} {
		for _, utility := range [][]string{{"--help"}, {"--version"}, {"-l", file}, {"-t", file}} {
			args := append([]string{verboseFlag}, utility...)
			out := runWithTempHome(t, testBinPath, args...)
			if strings.Contains(out, "environment variable is required") || strings.Contains(out, "request duration:") || strings.Contains(out, "total cost:") {
				t.Fatalf("utility initialized provider/stats: %v %s", args, out)
			}
			if utility[0] == "--help" && (!strings.Contains(out, "-v, --verbose") || strings.Contains(out, "-v, --version")) {
				t.Fatal("help has incorrect verbose/version aliases")
			}
		}
	}
}

func TestResolveCommandAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := chconfig.DefaultConfig()
	const argument = ` /tmp/My File.txt "https://example.com/a/b?q=!x"`
	for _, tc := range []struct {
		key       string
		arguments bool
	}{
		{cfg.ExitKey, false},
		{cfg.HelpKey, false},
		{cfg.ClearHistory, false},
		{cfg.ModelSwitch, true},
		{cfg.PlatformSwitch, true},
		{cfg.AllModels, false},
		{cfg.ReasoningEffortSwitch, true},
		{cfg.ImageControl, true},
		{cfg.LoadFiles, true},
		{cfg.CodeDump, false},
		{cfg.ShellRecord, true},
		{cfg.EditorInput, true},
		{cfg.ExportChat, true},
		{cfg.Backtrack, false},
		{cfg.AnswerSearch, true},
		{cfg.ScrapeURL, true},
		{cfg.WebSearch, true},
		{cfg.CopyToClipboard, false},
		{cfg.CompressHistory, false},
	} {
		t.Run(tc.key, func(t *testing.T) {
			alias := "/" + tc.key[1:]
			if got := ui.ResolveCommandAlias(alias, cfg); got != tc.key {
				t.Fatalf("alias %q resolved to %q, want %q", alias, got, tc.key)
			}
			want := alias + argument
			if tc.arguments {
				want = tc.key + argument
			}
			if got := ui.ResolveCommandAlias(alias+argument, cfg); got != want {
				t.Fatalf("argument form resolved to %q, want %q", got, want)
			}
			for _, input := range []string{tc.key, tc.key + argument} {
				if got := ui.ResolveCommandAlias(input, cfg); got != input {
					t.Fatalf("configured input changed: %q -> %q", input, got)
				}
			}
		})
	}
	for _, input := range []string{
		"", "/", "//", "//x", "/!x", "/!!x", "!", "!!", "!!x", "!!x printf test",
		"!printf test", "!!printf test", "/printf test", "/ echo test", "/usr/local/bin/tool",
		"/m/path", "/models anything", "/m\tmodel", "/m\nmodel", "please use /m", "cc", "/cc", "\\", ">state", "/state", "help",
	} {
		t.Run("unchanged_"+input, func(t *testing.T) {
			if got := ui.ResolveCommandAlias(input, cfg); got != input {
				t.Fatalf("ordinary text or shell syntax changed: %q -> %q", input, got)
			}
		})
	}
}

func TestResolveCommandAliasCustomBindings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, tc := range []struct {
		name      string
		configure func(*types.Config)
		input     string
		want      string
	}{
		{"renamed command", func(c *types.Config) { c.ModelSwitch = "!model" }, "/model vendor/model", "!model vendor/model"},
		{"old alias stays removed", func(c *types.Config) { c.ModelSwitch = "!model" }, "/m", "/m"},
		{"reverse alias", func(c *types.Config) { c.ModelSwitch = "/model" }, "!model vendor/model", "/model vendor/model"},
		{"slash binding unchanged", func(c *types.Config) { c.ModelSwitch = "/model" }, "/model vendor/model", "/model vendor/model"},
		{"plain binding", func(c *types.Config) { c.ModelSwitch = "model" }, "/model", "model"},
		{"disabled binding", func(c *types.Config) { c.ModelSwitch = "" }, "/m", "/m"},
		{"explicit command wins", func(c *types.Config) { c.ClearHistory = "/m" }, "/m", "/m"},
		{"explicit key reserves invalid argument form", func(c *types.Config) { c.ClearHistory = "/m" }, "/m anything", "/m anything"},
		{"reverse collision", func(c *types.Config) { c.ModelSwitch = "/m"; c.ClearHistory = "!m" }, "!m", "!m"},
		{"quick copy collision", func(c *types.Config) { c.QuickCopyLatest = "/m" }, "/m", "/m"},
		{"silent shell collision", func(c *types.Config) { c.ShellRecordSilent = "/m" }, "/m printf test", "/m printf test"},
		{"custom silent shell", func(c *types.Config) { c.ShellRecordSilent = "!quiet" }, "/quiet printf test", "!quiet printf test"},
		{"shell shortcut collision", func(c *types.Config) { c.ShellOption = "/m" }, "/m printf test", "/m printf test"},
		{"multiline collision", func(c *types.Config) { c.MultiLine = "/m" }, "/m", "/m"},
		{"double bang binding is not aliased", func(c *types.Config) { c.ModelSwitch = "!!model" }, "/!model", "/!model"},
		{"double slash binding is not aliased", func(c *types.Config) { c.ModelSwitch = "//model" }, "!/model", "!/model"},
		{"bare shell prefix is not aliased", func(c *types.Config) { c.ModelSwitch = "!" }, "/", "/"},
		{"multiword binding is not aliased", func(c *types.Config) { c.ModelSwitch = "!pick model" }, "/pick model", "/pick model"},
		{"custom quick copy", func(c *types.Config) { c.QuickCopyLatest = "!copy" }, "/copy", "!copy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := chconfig.DefaultConfig()
			tc.configure(cfg)
			if got := ui.ResolveCommandAlias(tc.input, cfg); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCommandAliasDispatch(t *testing.T) {
	for _, tc := range []struct {
		prefix string
		full   bool
	}{{"!", false}, {"/", false}, {"/", true}} {
		t.Run(fmt.Sprintf("%s/full=%t", tc.prefix, tc.full), func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("OPENAI_API_KEY", "")
			state := chconfig.InitializeAppState()
			state.Config.ModelsDevEnabled = false
			state.Config.IsPipedOutput = true
			cm := chat.NewManager(state)
			pm := platform.NewManager(state.Config)
			terminal := ui.NewTerminal(state.Config)
			command := func(short, full string) string {
				if tc.full {
					return "/" + full
				}
				return tc.prefix + short
			}
			run := func(input string) string {
				t.Helper()
				return captureStdout(t, func() {
					if !handleSpecialCommands(input, cm, pm, terminal, state, true, nil) {
						t.Errorf("command not handled: %q", input)
					}
				})
			}
			run(command("m", "model") + " vendor/model!name")
			if cm.GetCurrentModel() != "vendor/model!name" || len(state.ChatHistory) != 1 {
				t.Fatal("model command failed or added a chat turn")
			}
			run(command("r", "reasoning") + " default")
			if state.ReasoningEffort != "" || !state.ReasoningEffortExplicit {
				t.Fatal("reasoning command failed")
			}
			run(command("i", "images") + " off")
			if !state.ImagesOff {
				t.Fatal("image command failed")
			}
			path := filepath.Join(home, "My Notes.txt")
			if err := os.WriteFile(path, []byte("keep /paths and !punctuation"), 0600); err != nil {
				t.Fatal(err)
			}
			run(command("l", "load") + " " + path)
			if len(state.ChatHistory) != 2 || !strings.Contains(state.ChatHistory[1].Context, "keep /paths and !punctuation") {
				t.Fatal("file command did not preserve its path/content")
			}
			out := run(command("x", "shell") + ` printf '%s' '/tmp/My File !x'`)
			if out != "/tmp/My File !x\n" || len(state.ChatHistory) != 3 || !strings.Contains(state.ChatHistory[2].Context, "/tmp/My File !x") {
				t.Fatalf("explicit shell command changed: %q", out)
			}
			state.Config.ShellRecordSilent = "!quiet"
			if out := run(tc.prefix + "quiet printf silent-output"); out != "silent-output\n" || len(state.ChatHistory) != 3 {
				t.Fatalf("configured silent command added history or lost output: %q", out)
			}
			run(command("c", "clear"))
			if len(state.ChatHistory) != 1 || len(state.Messages) != 1 || !state.ImagesOff {
				t.Fatal("clear command failed or reset the image preference")
			}
			// An explicitly configured slash key wins over an automatically derived alias.
			state.Config.ClearHistory = "/m"
			cm.AddUserMessage("pending")
			run("/m")
			if cm.GetCurrentModel() != "vendor/model!name" || len(state.Messages) != 1 {
				t.Fatal("explicit clear binding lost to the model alias")
			}
			state.Config.ClearHistory = "/model"
			cm.AddUserMessage("discard this too")
			run("/model")
			if cm.GetCurrentModel() != "vendor/model!name" || len(state.Messages) != 1 {
				t.Fatal("explicit clear binding lost to the full model alias")
			}
			state.Config.ClearHistory = "/state"
			cm.AddUserMessage("discard this too")
			run("/state")
			if len(state.Messages) != 1 {
				t.Fatal("explicit clear binding lost to the state command")
			}
		})
	}
}

func TestSlashInputDoesNotExecuteShell(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	// Detect any accidental shell fallback without executing real commands.
	if err := os.WriteFile(filepath.Join(home, "sh"), []byte("#!/bin/sh\nprintf 'UNEXPECTED_SHELL_EXECUTION'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home)
	state := chconfig.InitializeAppState()
	state.Config.ModelSwitch = "!model"
	cm := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)
	for _, input := range []string{"/", "//", "//x", "/!x", "/usr/local/bin/tool", "/m", "/c anything", "/q anything", "/printf test", "/models anything", "/model/path", "/model\ttest", "/clear anything", "/quit anything", "/copy anything", "/shell/path", "/modelish", "/state anything", "/state/path", "/stateful", "/state\ttest", "/state\ntest"} {
		out := captureStdout(t, func() {
			if handleSpecialCommands(input, cm, nil, terminal, state, true, nil) {
				t.Errorf("ordinary slash input was handled as a command: %q", input)
			}
		})
		if out != "" || len(state.Messages) != 1 || len(state.ChatHistory) != 1 {
			t.Fatalf("slash input caused output or mutated chat state: %q, %q", input, out)
		}
	}
}

func TestHelpSlashCommandDispatch(t *testing.T) {
	for _, tc := range []struct{ binding, input, clear string }{
		{"!h", "!h", "!clear"}, {"!h", "/h", "!clear"}, {"!help", "/help", "/clear"}, {"/help", "!help", "/clear"},
		{"!h", "/help", "!c"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("OPENAI_API_KEY", "")
			script := "#!/bin/sh\nwhile IFS= read -r line; do\n  case \"$line\" in\n    '/clear - clear chat history'|'/c, /clear - clear chat history')\n      printf '%s\\n' \"$line\"\n      exit 0;;\n  esac\ndone\nexit 2\n"
			if err := os.WriteFile(filepath.Join(home, "fzf"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", home)
			state := chconfig.InitializeAppState()
			state.Config.HelpKey = tc.binding
			state.Config.ClearHistory = tc.clear
			cm := chat.NewManager(state)
			cm.AddUserMessage("discard this")
			out := captureStdout(t, func() {
				if !handleSpecialCommands(tc.input, cm, nil, ui.NewTerminal(state.Config), state, true, nil) {
					t.Error("help command not handled")
				}
			})
			if !strings.Contains(out, "history cleared") || len(state.Messages) != 1 {
				t.Fatalf("slash help selection was not dispatched: %q", out)
			}
		})
	}
}

func TestHelpMentionsFullSlashAliases(t *testing.T) {
	out := runWithTempHome(t, testBinPath, "--help")
	for _, text := range []string{"full-name slash aliases", "/model", "/platform", "/help", "no new ! aliases", "/state shows current state", "--save"} {
		if !strings.Contains(out, text) {
			t.Errorf("help missing %q:\n%s", text, out)
		}
	}
}

func TestScrapeSaveFlag(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body><p>Saved page content</p></body></html>")
	}))
	defer server.Close()

	cmd := exec.Command(testBinPath, "-s", server.URL+","+server.URL, "--save")
	cmd.Dir = workDir
	cmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME": home, "USERPROFILE": home,
		"CH_DEFAULT_PLATFORM": "openai", "CH_DEFAULT_MODEL": "gpt-5.4-mini",
	}, "OPENAI_API_KEY")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("CLI failed: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "Saved page content") {
		t.Fatalf("stdout should contain only saved paths, got scrape content:\n%s", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr for successful saves: %s", stderr.String())
	}

	entries, err := os.ReadDir(workDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected two saved files for two URLs, found %d: %v", len(entries), entries)
	}
	printedPaths := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(printedPaths) != len(entries) {
		t.Fatalf("stdout should contain one path per saved file, got %q", stdout.String())
	}
	resolvedWorkDir, err := filepath.EvalSymlinks(workDir)
	if err != nil {
		t.Fatal(err)
	}
	namePattern := regexp.MustCompile(`^ch_scrape_[a-zA-Z0-9]{8}(_[1-9][0-9]*)?\.txt$`)
	seen := make(map[string]bool)
	for _, path := range printedPaths {
		if !filepath.IsAbs(path) || filepath.Dir(path) != resolvedWorkDir || !namePattern.MatchString(filepath.Base(path)) {
			t.Errorf("unexpected saved path %q", path)
		}
		if seen[path] {
			t.Errorf("duplicate saved path %q", path)
		}
		seen[path] = true
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), "Saved page content") || !strings.Contains(string(content), server.URL) {
			t.Errorf("saved file %q missing source or scrape content: %s", path, content)
		}
	}

	plainWorkDir := t.TempDir()
	plainCmd := exec.Command(testBinPath, "-s", server.URL)
	plainCmd.Dir = plainWorkDir
	plainCmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME": home, "USERPROFILE": home,
		"CH_DEFAULT_PLATFORM": "openai", "CH_DEFAULT_MODEL": "gpt-5.4-mini",
	}, "OPENAI_API_KEY")
	var plainStdout, plainStderr bytes.Buffer
	plainCmd.Stdout = &plainStdout
	plainCmd.Stderr = &plainStderr
	if err := plainCmd.Run(); err != nil {
		t.Fatalf("plain scrape failed: %v\nstdout:\n%s\nstderr:\n%s", err, plainStdout.String(), plainStderr.String())
	}
	if !strings.Contains(plainStdout.String(), "Saved page content") {
		t.Fatalf("without --save, scrape content should remain on stdout: %s", plainStdout.String())
	}
	plainEntries, err := os.ReadDir(plainWorkDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(plainEntries) != 0 {
		t.Fatalf("plain scrape unexpectedly saved files: %v", plainEntries)
	}
}

func TestScrapeSaveYouTubeFlag(t *testing.T) {
	home := t.TempDir()
	workDir := t.TempDir()
	binDir := t.TempDir()
	fakeYtDlp := `#!/bin/sh
for arg in "$@"; do
    if [ "$arg" = "-j" ]; then
        printf '%s\n' '{"title":"Test video"}'
        exit 0
    fi
done
exit 0
`
	if err := os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fakeYtDlp), 0700); err != nil {
		t.Fatal(err)
	}
	const sourceURL = "https://www.youtube.com/watch?v=OHiKsF0JXPk"
	cmd := exec.Command(testBinPath, "-s", sourceURL, "--save")
	cmd.Dir = workDir
	cmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME": home, "USERPROFILE": home,
		"PATH":                binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"CH_DEFAULT_PLATFORM": "openai", "CH_DEFAULT_MODEL": "gpt-5.4-mini",
	}, "OPENAI_API_KEY")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("CLI failed: %v\nstdout: %s\nstderr: %s", err, stdout.String(), stderr.String())
	}
	path := strings.TrimSpace(stdout.String())
	if !filepath.IsAbs(path) || !regexp.MustCompile(`^ch_scrape_[a-zA-Z0-9]{8}\.txt$`).MatchString(filepath.Base(path)) || stderr.Len() != 0 {
		t.Fatalf("unexpected stdout/stderr: %q / %q", stdout.String(), stderr.String())
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{sourceURL, "title: Test video", "Subtitles unavailable"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("saved YouTube scrape missing %q: %s", want, content)
		}
	}
}

func TestScrapeSaveFlagRequiresScrape(t *testing.T) {
	home := t.TempDir()
	cmd := exec.Command(testBinPath, "--save")
	cmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME": home, "USERPROFILE": home,
	}, "OPENAI_API_KEY")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("CLI failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "--save requires -s <URL>") {
		t.Fatalf("expected --save prerequisite error, got:\n%s", out)
	}
}

func TestShellShortcutsUnchanged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	for _, prefix := range []string{"!", "! ", "!x ", "!!", "!! ", "!!x "} {
		t.Run(prefix, func(t *testing.T) {
			state := chconfig.InitializeAppState()
			cm := chat.NewManager(state)
			out := captureStdout(t, func() {
				if !handleSpecialCommands(prefix+"printf shell-output", cm, nil, ui.NewTerminal(state.Config), state, true, nil) {
					t.Error("shell shortcut not handled")
				}
			})
			wantHistory := 2
			if strings.HasPrefix(prefix, "!!") {
				wantHistory = 1
			}
			if out != "shell-output\n" || len(state.ChatHistory) != wantHistory {
				t.Fatalf("shell shortcut changed: output=%q history=%+v", out, state.ChatHistory)
			}
		})
	}
}

func TestSlashCommandsDirectAndPiped(t *testing.T) {
	for _, tc := range []struct {
		name   string
		input  string
		prompt bool
	}{
		{"model command", "/m vendor/model", false},
		{"full model command", "/model vendor/model", false},
		{"quit command", "/q", false},
		{"full quit command", "/quit", false},
		{"state command", "/state", false},
		{"unknown command", "/printf do-not-execute", true},
		{"absolute path", "/usr/local/bin/tool", true},
		{"invalid argument form", "/c anything", true},
		{"state with arguments", "/state anything", true},
		{"command prefix in text", "/models are useful", true},
	} {
		for _, piped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/piped=%t", tc.name, piped), func(t *testing.T) {
				home := t.TempDir()
				requests := make(chan []types.ChatMessage, 4)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var payload struct {
						Messages []types.ChatMessage `json:"messages"`
					}
					if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
						t.Errorf("decode request: %v", err)
					}
					requests <- payload.Messages
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ANSWER\"},\"index\":0}]}\n\ndata: [DONE]\n\n")
				}))
				defer server.Close()
				writeChConfig(t, home, map[string]interface{}{
					"models_dev_enabled": false,
					"platforms": map[string]interface{}{
						"ollama": map[string]interface{}{"name": "ollama", "base_url": server.URL + "/v1"},
					},
				})
				args := []string{"-n"}
				if !piped {
					args = append(args, tc.input)
				}
				cmd := exec.Command(testBinPath, args...)
				cmd.Env = filteredEnv(os.Environ(), map[string]string{
					"HOME": home, "USERPROFILE": home,
					"CH_DEFAULT_PLATFORM": "ollama", "CH_DEFAULT_MODEL": "test-model",
				}, "OPENAI_API_KEY")
				if piped {
					cmd.Stdin = strings.NewReader(tc.input)
				}
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("CLI failed: %v\n%s", err, out)
				}
				select {
				case messages := <-requests:
					if !tc.prompt || len(messages) != 2 || messages[1].Content != tc.input || string(out) != "ANSWER\n" {
						t.Fatalf("unexpected request/output: %+v, %q", messages, out)
					}
				default:
					if tc.input == "/state" {
						for _, text := range []string{"current date:", stateTestRow("platform name", "ollama"), stateTestRow("model name", "test-model"), "reasoning mode:", stateTestRow("total chats", "0"), "total tokens:", "total cost:"} {
							if !strings.Contains(string(out), text) {
								t.Errorf("state output missing %q: %s", text, out)
							}
						}
						if strings.Contains(string(out), "filename:") {
							t.Fatalf("-n state output includes session file: %s", out)
						}
					} else if tc.prompt || len(out) != 0 {
						t.Fatalf("missing prompt request or unexpected command output: %q", out)
					}
				}
			})
		}
	}
}

func TestEditorInputHistory(t *testing.T) {
	const prompt = "See this site:\n```\nhttps://www.usinflationcalculator.com/\n```\n\n  Preserve indentation, café, and 日本語.\nWhere does its data come from?"
	for _, tc := range []struct {
		name            string
		outcome         string
		nonStreaming    bool
		buffer          bool
		customCommand   bool
		slashCommand    bool
		fullCommand     bool
		empty           bool
		editorFails     bool
		withoutReadline bool
	}{
		{name: "streaming success"},
		{name: "streaming provider error", outcome: "error"},
		{name: "streaming cancelled", outcome: "cancel"},
		{name: "non-streaming success", nonStreaming: true},
		{name: "non-streaming provider error", nonStreaming: true, outcome: "error"},
		{name: "non-streaming cancelled", nonStreaming: true, outcome: "cancel"},
		{name: "buffer only", buffer: true},
		{name: "configured editor command", customCommand: true},
		{name: "slash editor command", slashCommand: true},
		{name: "slash editor buffer", slashCommand: true, buffer: true},
		{name: "configured slash editor alias", customCommand: true, slashCommand: true},
		{name: "full slash editor command", fullCommand: true},
		{name: "full slash editor buffer", fullCommand: true, buffer: true},
		{name: "empty editor", empty: true},
		{name: "failed editor", editorFails: true},
		{name: "direct mode without readline", withoutReadline: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("OPENAI_API_KEY", "")
			editor := filepath.Join(home, "fake editor")
			pathRecord := filepath.Join(home, "editor-path")
			script := "#!/bin/sh\nprintf '%s' \"$CH_TEST_EDITOR_CONTENT\" > \"$1\"\nprintf '%s' \"$1\" > \"$CH_TEST_EDITOR_PATH\"\n"
			if tc.editorFails {
				script += "exit 1\n"
			}
			if err := os.WriteFile(editor, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("EDITOR", editor)
			t.Setenv("PATH", home) // Prevent fallback to a real interactive editor.
			t.Setenv("CH_TEST_EDITOR_PATH", pathRecord)
			content := prompt
			if tc.empty {
				content = " \n\t\n"
			}
			t.Setenv("CH_TEST_EDITOR_CONTENT", content)

			cfg := chconfig.DefaultConfig()
			cfg.PreferredEditor = editor
			cfg.CurrentPlatform = "ollama"
			cfg.CurrentModel = "test-model"
			cfg.ModelsDevEnabled = false
			cfg.IsPipedOutput = true
			cfg.EnableSessionSave = true
			if tc.customCommand {
				cfg.EditorInput = "!edit"
			}
			if tc.nonStreaming {
				cfg.SlowModelPatterns = []string{".*"}
			}
			state := &types.AppState{
				Config:      cfg,
				Messages:    []types.ChatMessage{{Role: "system", Content: cfg.SystemPrompt}},
				ChatHistory: []types.ChatHistory{{User: cfg.SystemPrompt}},
			}
			requests := make(chan []types.ChatMessage, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					Messages []types.ChatMessage `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode request: %v", err)
				}
				requests <- payload.Messages
				switch tc.outcome {
				case "error":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"message":"Unrecognized request argument supplied: reasoning_effort","type":"invalid_request_error"}}`)
				case "cancel":
					cancel := state.StreamingCancel
					cancel()
					<-r.Context().Done()
				default:
					if tc.nonStreaming {
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"answer"}}]}`)
					} else {
						w.Header().Set("Content-Type", "text/event-stream")
						fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"index\":0}]}\n\ndata: [DONE]\n\n")
					}
				}
			}))
			defer server.Close()
			cfg.Platforms["ollama"] = types.Platform{Name: "ollama", BaseURL: types.BaseURLValue{Single: server.URL + "/v1"}}
			cm := chat.NewManager(state)
			pm := platform.NewManager(cfg)
			if err := pm.Initialize(); err != nil {
				t.Fatal(err)
			}
			command := cfg.EditorInput
			if tc.slashCommand {
				command = "/" + command[1:]
			}
			if tc.fullCommand {
				command = "/editor"
			}
			if tc.buffer {
				command += " buff"
			}
			valid := !tc.empty && !tc.editorFails
			wantHistory := []string{"!r default", command, "older prompt"}
			keys := "\x1b[A\x03\x1b[A\x1b[A\x03\x1b[A\x1b[A\x1b[A\r"
			if valid {
				wantHistory = append(wantHistory, prompt)
				keys = "\x1b[A\x03\x1b[A\x1b[A\x1b[A\x03\x1b[A\x1b[A\x1b[A\x1b[A\x03\x1b[A\x1b[A\r"
			}
			var rl *readline.Instance
			var recalled string
			if !tc.withoutReadline {
				// Exercise actual Up-arrow escape sequences, without a terminal or history file.
				var err error
				rl, err = readline.NewEx(&readline.Config{
					Stdin:                  strings.NewReader("\x1b[1;1R" + strings.ReplaceAll(keys, "\x03", "\x03\x1b[1;1R")),
					Stdout:                 io.Discard,
					Stderr:                 io.Discard,
					DisableAutoSaveHistory: true,
					FuncIsTerminal:         func() bool { return true },
					FuncGetSize:            func() (int, int) { return 80, 24 },
					FuncMakeRaw:            func() error { return nil },
					FuncExitRaw:            func() error { return nil },
					FuncOnWidthChanged:     func(func()) {},
					Listener: func(line []rune, _ int, key rune) ([]rune, int, bool) {
						if key != 0 {
							recalled = string(line)
						}
						return nil, 0, false
					},
				})
				if err != nil {
					t.Fatal(err)
				}
				defer rl.Close()
				for _, entry := range []string{"older prompt", command} {
					if err := rl.SaveToHistory(entry); err != nil {
						t.Fatal(err)
					}
				}
			}
			output := captureStdout(t, func() {
				stderr := os.Stderr
				os.Stderr = os.Stdout
				defer func() { os.Stderr = stderr }()
				// -n disables session persistence, not in-memory prompt recall.
				if !handleSpecialCommands(command, cm, pm, ui.NewTerminal(cfg), state, true, rl) {
					t.Error("editor command was not handled")
				}
			})
			wantRequest := valid && !tc.buffer
			select {
			case messages := <-requests:
				if !wantRequest || len(messages) != 2 || messages[1].Content != prompt {
					t.Fatalf("unexpected request messages: %+v", messages)
				}
			default:
				if wantRequest {
					t.Fatal("editor prompt was not sent")
				}
			}
			if tc.outcome == "error" && !strings.Contains(output, "Unrecognized request argument") {
				t.Fatalf("provider error missing: %s", output)
			}
			if tc.empty && !strings.Contains(output, "no input provided") {
				t.Fatalf("empty editor error missing: %s", output)
			}
			if tc.editorFails && !strings.Contains(output, "error running editor") {
				t.Fatalf("editor error missing: %s", output)
			}
			if valid && tc.outcome == "" {
				if len(state.ChatHistory) != 2 {
					t.Fatalf("editor input not recorded in conversation: %+v", state.ChatHistory)
				}
			} else if len(state.Messages) != 1 || len(state.ChatHistory) != 1 {
				t.Fatal("failed input left a pending message or conversation turn")
			}
			path, err := os.ReadFile(pathRecord)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(string(path)); !os.IsNotExist(err) {
				t.Fatalf("temporary editor file not removed: %v", err)
			}
			if rl != nil {
				if err := rl.SaveToHistory("!r default"); err != nil {
					t.Fatal(err)
				}
				for i, want := range wantHistory {
					// Ctrl+C resets navigation between lookups; Enter submits the final prompt.
					wantErr := readline.ErrInterrupt
					if i == len(wantHistory)-1 {
						wantErr = nil
					}
					got, err := rl.Readline()
					if err == readline.ErrInterrupt {
						got = recalled
					}
					if err != wantErr || got != want {
						t.Fatalf("history entry %d: got %q, %v; want %q", i, got, err, want)
					}
				}
			}
		})
	}
}

func TestNativeImageCLIAndContinuation(t *testing.T) {
	home := t.TempDir()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "screenshot.png")
	if err := os.WriteFile(path, img.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan []byte, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- body
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"index\":0}]}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	if err := os.MkdirAll(filepath.Join(home, ".ch"), 0700); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]interface{}{"current_platform": "image-test", "default_model": "vision", "models_dev_enabled": false, "enable_session_save": true, "platforms": map[string]interface{}{"image-test": map[string]interface{}{"name": "image-test", "base_url": server.URL + "/v1", "env_name": "IMAGE_CLI_TEST_KEY", "image_input": true}}}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".ch", "config.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(testBinPath, args...)
		cmd.Env = filteredEnv(os.Environ(), map[string]string{"HOME": home, "USERPROFILE": home, "CH_DEFAULT_PLATFORM": "image-test", "CH_DEFAULT_MODEL": "vision", "IMAGE_CLI_TEST_KEY": "test-key"}, "OPENAI_API_KEY")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	if out := run("-l", path, "describe the screenshot"); !strings.Contains(out, "hello") {
		t.Fatalf("native image query failed: %s", out)
	}
	first := <-requests
	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes())
	if !bytes.Contains(first, []byte(want)) || !bytes.Contains(first, []byte("describe the screenshot")) {
		t.Fatalf("image/prompt missing: %s", first)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if out := run("-c", "another question"); !strings.Contains(out, "hello") {
		t.Fatalf("continuation failed: %s", out)
	}
	if body := <-requests; !bytes.Contains(body, []byte(want)) {
		t.Fatal("continuation depended on original file")
	}
	run("-c", "!i off")
	if err := os.WriteFile(path, img.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	// The shared CLI binary is built without CGO: warn, retain the image, and send text only.
	if out := run("-c", "-l", path, "read the screenshot text"); !strings.Contains(out, "OCR unavailable") {
		t.Fatalf("paused load did not report unavailable OCR: %s", out)
	}
	if body := <-requests; bytes.Contains(body, []byte("image_url")) || bytes.Contains(body, []byte("OCR unavailable")) {
		t.Fatalf("paused load sent pixels or diagnostics to the model: %s", body)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	run("-c", "continue without images")
	if body := <-requests; bytes.Contains(body, []byte("image_url")) || bytes.Contains(body, []byte("base64")) {
		t.Fatal("persisted !i off still sends images")
	}
	sessionPath := filepath.Join(home, ".ch", "tmp", "ch_session_latest.json")
	before, err := os.ReadFile(sessionPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, img.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	run("-n", "-l", path, "a temporary image")
	if body := <-requests; !bytes.Contains(body, []byte(want)) {
		t.Fatal("no-history query did not send image")
	}
	after, err := os.ReadFile(sessionPath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("-n image query changed saved session")
	}
}

func TestImageControlsAndDirectFileLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	state := chconfig.InitializeAppState()
	state.Config.ModelsDevEnabled = false
	cm := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "shot.png")
	if err := os.WriteFile(path, img.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	loadOutput := captureStdout(t, func() { handleFileLoad(cm, terminal, state, path) })
	if strings.Contains(loadOutput, "image input:") || strings.Contains(loadOutput, "unverified") {
		t.Fatalf("unexpected capability chatter: %s", loadOutput)
	}
	if len(state.Images) != 1 || len(cm.GetMessages()[1].Images) != 1 {
		t.Fatal("!l file did not attach image")
	}
	handleImageControl("off", terminal, state)
	if len(cm.GetMessages()[1].Images) != 0 {
		t.Fatal("!i off did not exclude image")
	}
	handleImageControl("on", terminal, state)
	if len(cm.GetMessages()[1].Images) != 1 {
		t.Fatal("!i on did not restore image")
	}
	// A fake fzf selects the first row, without requiring an interactive tty.
	if err := os.WriteFile(filepath.Join(home, "fzf"), []byte("#!/bin/sh\nIFS= read -r line\nprintf '%s\\n' \"$line\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
	handleImageControl("", terminal, state)
	if !state.Images[0].Disabled || len(cm.GetMessages()[1].Images) != 0 {
		t.Fatal("image picker did not disable selected image")
	}
	handleImageControl("", terminal, state)
	if state.Images[0].Disabled || len(cm.GetMessages()[1].Images) != 1 {
		t.Fatal("image picker did not re-enable selected image")
	}
	if err := os.WriteFile(filepath.Join(home, "fzf"), []byte("#!/bin/sh\nexit 130\n"), 0700); err != nil {
		t.Fatal(err)
	}
	handleImageControl("", terminal, state)
	if state.Images[0].Disabled {
		t.Fatal("cancelled picker changed image settings")
	}
	out := captureStdout(t, func() {
		if err := handleShowState(cm, terminal, state, true); err != nil {
			t.Fatal(err)
		}
	})
	if !strings.Contains(out, fmt.Sprintf("\033[96m%-17s\033[0m \033[92m1/1 active", "images:")) || strings.Contains(out, "sending on") || strings.Contains(out, "image tokens not estimated") {
		t.Fatalf("state lacks image usage: %s", out)
	}
	// Pausing existing images must not retroactively extract text.
	originalContext := state.ChatHistory[1].Context
	handleImageControl("off", terminal, state)
	if state.ChatHistory[1].Context != originalContext || strings.Contains(originalContext, "OCR") {
		t.Fatal("pausing modified the original image context")
	}
	t.Setenv("PATH", home) // No Tesseract, even in CGO-enabled package tests.
	out = captureStdout(t, func() { handleFileLoad(cm, terminal, state, path) })
	if !strings.Contains(out, "OCR unavailable for shot.png") || len(state.Images) != 2 || len(cm.GetMessages()[2].Images) != 0 {
		t.Fatalf("paused interactive load did not retain image and warn: %s", out)
	}
	handleImageControl("on", terminal, state)
	if len(cm.GetMessages()[2].Images) != 1 {
		t.Fatal("paused image could not be resumed after OCR failure")
	}
}

func TestRawExportCommand(t *testing.T) {
	for _, tc := range []struct {
		name      string
		command   string
		argument  string
		binding   string
		noHistory bool
		cancel    bool
		piped     bool
	}{
		{name: "default name", command: "!e"},
		{name: "custom name with no history", command: "!e", argument: ` "My Snapshot.json"`, noHistory: true},
		{name: "configured command", command: "!save", argument: " snapshot.json"},
		{name: "slash alias", command: "/e", binding: "!e", argument: ` "My Snapshot.json"`, noHistory: true},
		{name: "full slash alias", command: "/export", binding: "!e", argument: ` "My Snapshot.json"`, noHistory: true},
		{name: "full slash alias with custom binding", command: "/export", binding: "!save", argument: " snapshot.json"},
		{name: "configured slash alias", command: "/save", binding: "!save", argument: " snapshot.json"},
		{name: "configured slash command", command: "/save", argument: " snapshot.json"},
		{name: "reverse bang alias", command: "!save", binding: "/save", argument: " snapshot.json"},
		{name: "piped output", command: "!e", piped: true},
		{name: "cancelled picker", command: "!e", cancel: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("OPENAI_API_KEY", "")
			t.Chdir(t.TempDir())
			// Select only a menu containing raw export. Further picker/editor calls fail.
			script := "#!/bin/sh\nwhile IFS= read -r line || [ -n \"$line\" ]; do\n  if [ \"$line\" = 'raw export' ]; then\n    printf '%s\\n' \"$line\"\n    exit 0\n  fi\ndone\nexit 2\n"
			if tc.cancel {
				script = "#!/bin/sh\nexit 130\n"
			}
			if err := os.WriteFile(filepath.Join(home, "fzf"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", home+string(os.PathListSeparator)+os.Getenv("PATH"))
			cfg := &types.Config{ExportChat: tc.command, EnableSessionSave: true, IsPipedOutput: tc.piped}
			if tc.binding != "" {
				cfg.ExportChat = tc.binding
			}
			state := &types.AppState{Config: cfg, SessionStartTime: 1793508174, ChatHistory: []types.ChatHistory{{User: "system"}, {User: "hello", Bot: "hi"}}}
			cm := chat.NewManager(state)
			out := captureStdout(t, func() {
				if !handleSpecialCommands(tc.command+tc.argument, cm, nil, ui.NewTerminal(cfg), state, tc.noHistory, nil) {
					t.Fatal("export command not handled")
				}
			})
			files, err := os.ReadDir(".")
			if err != nil {
				t.Fatal(err)
			}
			if tc.cancel {
				if len(files) != 0 || out != "" {
					t.Fatalf("cancelled export created output: %v, %q", files, out)
				}
				return
			}
			filename := "ch_session_1793508174.json"
			if tc.argument != "" {
				filename = strings.Trim(strings.TrimSpace(tc.argument), `"`)
			}
			fullPath, err := filepath.Abs(filename)
			if err != nil {
				t.Fatal(err)
			}
			wantOutput := fmt.Sprintf("\033[93mexported to %s\033[0m\n", fullPath)
			if tc.piped {
				wantOutput = fullPath + "\n"
			}
			if len(files) != 1 || files[0].Name() != filename || out != wantOutput {
				t.Fatalf("unexpected export files/output: %v, %q", files, out)
			}
			if _, err := cm.LoadCustomHistoryFile(filename); err != nil {
				t.Fatalf("raw export is not resumable: %v", err)
			}
			if _, err := os.Stat(filepath.Join(home, ".ch")); !os.IsNotExist(err) {
				t.Fatal("raw export wrote automatic session storage")
			}
		})
	}
}

func TestImageStatusFormatting(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	state := chconfig.InitializeAppState()
	state.Config.ModelsDevEnabled = false
	state.Images = []types.ImageAttachment{{Name: "shot.png", Data: make([]byte, 150215)}}
	cm := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)
	for _, piped := range []bool{false, true} {
		state.Config.IsPipedOutput = piped
		for _, off := range []bool{false, true} {
			state.ImagesOff = off
			active, size := 1, "0.15"
			if off {
				active, size = 0, "0"
			}
			want := fmt.Sprintf("\033[96m%-17s\033[0m \033[92m%d/1 active (%s MB)\033[0m\n", "images:", active, size)
			if piped {
				want = stateTestRow("images", fmt.Sprintf("%d/1 active (%s MB)", active, size)) + "\n"
			}
			out := captureStdout(t, func() {
				if err := handleShowState(cm, terminal, state, true); err != nil {
					t.Fatal(err)
				}
			})
			if !strings.Contains(out, want) || strings.Contains(out, ", sending ") || strings.Contains(out, "image tokens not estimated") {
				t.Fatalf("piped=%v off=%v, unexpected image status: %q", piped, off, out)
			}
			if piped && strings.Contains(out, "\033[") {
				t.Fatalf("piped output contains colors: %q", out)
			}
		}
	}
	state.Config.IsPipedOutput = true
	state.ImagesOff = false
	for _, tc := range []struct {
		bytes int
		want  string
	}{
		{1, "0.01"},
		{4999, "0.01"},
		{10000, "0.01"},
		{100000, "0.1"},
		{1000000, "1"},
		{1234000, "1.23"},
	} {
		state.Images[0].Data = make([]byte, tc.bytes)
		out := captureStdout(t, func() {
			if err := handleShowState(cm, terminal, state, true); err != nil {
				t.Fatal(err)
			}
		})
		if !strings.Contains(out, stateTestRow("images", "1/1 active ("+tc.want+" MB)")+"\n") {
			t.Fatalf("size %d bytes: unexpected output %q", tc.bytes, out)
		}
	}
	state.Config.IsPipedOutput = false
	state.ImagesOff = true
	loaded := types.LoadedContent{Images: state.Images}
	out := captureStdout(t, func() { printImageLoadStatus(loaded, terminal, state) })
	if !strings.Contains(out, "\033[91mimage sending is off (set !i to resume)\033[0m\n") || strings.Contains(out, "image input:") {
		t.Fatalf("unexpected paused image notice: %q", out)
	}
	state.Config.IsPipedOutput = true
	out = captureStdout(t, func() { printImageLoadStatus(loaded, terminal, state) })
	if out != "" {
		t.Fatalf("piped output contains image notices: %q", out)
	}
	state.Config.IsPipedOutput = false
	state.ImagesOff = false
	out = captureStdout(t, func() { printImageLoadStatus(loaded, terminal, state) })
	if !strings.Contains(out, "Loaded: shot.png (1234000 bytes)") || strings.Contains(out, "[image,") {
		t.Fatalf("unexpected image load status: %q", out)
	}
}

func TestMain(m *testing.M) {
	// PTY tests run the actual CLI entry point inside this test executable so
	// go test -race also instruments the interactive child process.
	if os.Getenv("CH_TEST_TERMINAL_HELPER") == "1" {
		main()
		os.Exit(0)
	}

	tmpDir, err := os.MkdirTemp("", "ch-test-bin")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create temp dir for test binary: %v\n", err)
		os.Exit(1)
	}

	binPath := filepath.Join(tmpDir, "ch-test")
	cmd := exec.Command("go", "build", "-o", binPath, ".")
	// These CLI tests exercise flag flow only (-l, -e, -t) and never touch the
	// OCR path, so build without CGO to keep the one-time compile fast.
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "go build failed: %v\n%s", err, out)
		os.RemoveAll(tmpDir)
		os.Exit(1)
	}
	testBinPath = binPath

	code := m.Run()
	os.RemoveAll(tmpDir)
	os.Exit(code)
}

func runWithTempHome(t *testing.T, binPath string, args ...string) string {
	t.Helper()
	home := t.TempDir()
	cmd := exec.Command(binPath, args...)
	cmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME":                home,
		"USERPROFILE":         home,
		"CH_DEFAULT_PLATFORM": "openai",
		"CH_DEFAULT_MODEL":    "gpt-5.4-mini",
	}, "OPENAI_API_KEY")
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func runWithTempHomeStdin(t *testing.T, binPath string, stdin string, args ...string) string {
	t.Helper()
	home := t.TempDir()
	cmd := exec.Command(binPath, args...)
	cmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME":                home,
		"USERPROFILE":         home,
		"CH_DEFAULT_PLATFORM": "openai",
		"CH_DEFAULT_MODEL":    "gpt-5.4-mini",
	}, "OPENAI_API_KEY")
	cmd.Stdin = strings.NewReader(stdin)
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func filteredEnv(env []string, overrides map[string]string, unset ...string) []string {
	remove := map[string]bool{}
	for _, key := range unset {
		remove[key] = true
	}
	for key := range overrides {
		remove[key] = true
	}

	var result []string
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok && remove[key] {
			continue
		}
		result = append(result, entry)
	}
	for key, value := range overrides {
		result = append(result, key+"="+value)
	}
	return result
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error: %v", err)
	}
	os.Stdout = writer

	fn()

	writer.Close()
	os.Stdout = original
	out, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll() error: %v", err)
	}
	return string(out)
}

func TestStateCommand(t *testing.T) {
	for _, saving := range []string{"enabled", "disabled", "no-history"} {
		for _, piped := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/piped=%t", saving, piped), func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				t.Setenv("OPENAI_API_KEY", "")
				state := chconfig.InitializeAppState()
				state.Config.ModelsDevEnabled = false
				state.Config.EnableSessionSave = saving != "disabled"
				state.Config.SaveAllSessions = true
				state.Config.IsPipedOutput = piped
				state.ImagesOff = true
				cm := chat.NewManager(state)
				cm.AddUserMessage("keep this question")
				cm.AddAssistantMessage("keep this answer")
				cm.AddToHistory("keep this question", "keep this answer")
				terminal := ui.NewTerminal(state.Config)
				noHistory := saving == "no-history"
				contextSnapshot := func() string {
					data, err := json.Marshal([]any{state.Messages, state.ChatHistory, state.Images, state.ImagesOff, state.Compressions})
					if err != nil {
						t.Fatal(err)
					}
					return string(data)
				}
				before := contextSnapshot()
				want := captureStdout(t, func() {
					if err := handleShowState(cm, terminal, state, noHistory); err != nil {
						t.Error(err)
					}
				})
				if strings.Contains(want, "filename:") != (saving == "enabled") {
					t.Fatalf("unexpected session file visibility: %q", want)
				}
				// Select real help rows without interactive fzf or shell configuration.
				script := "#!/bin/sh\nwhile IFS= read -r line; do\n  if [ \"$line\" = \"$CH_TEST_STATE_SELECTION - show current state\" ]; then\n    printf '%s\\n' \"$line\"\n    exit 0\n  fi\ndone\nexit 2\n"
				if err := os.WriteFile(filepath.Join(home, "fzf"), []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", home)
				for _, selection := range []string{"", ">state", "/state"} {
					t.Setenv("CH_TEST_STATE_SELECTION", selection)
					input := "/state"
					if selection != "" {
						input = "/help"
					}
					out := captureStdout(t, func() {
						if !handleSpecialCommands(input, cm, nil, terminal, state, noHistory, nil) {
							t.Errorf("state command not handled: input=%q selection=%q", input, selection)
						}
					})
					// The first row contains the clock, which can tick between calls.
					_, wantRows, _ := strings.Cut(want, "\n")
					_, gotRows, _ := strings.Cut(out, "\n")
					if gotRows != wantRows || !strings.Contains(out, "current date:") {
						t.Fatalf("state output differs: input=%q selection=%q\ngot: %q\nwant: %q", input, selection, out, want)
					}
					if contextSnapshot() != before {
						t.Fatal("showing state changed conversation context or image settings")
					}
				}
			})
		}
	}
}

func TestStateCostAndAlignment(t *testing.T) {
	stripANSI := regexp.MustCompile("\x1b\\[[0-9;]*m")
	for _, tc := range []struct {
		name  string
		costs []string
		local bool
		want  string
	}{
		{name: "fresh", want: "$0.000000"},
		{name: "reported", costs: []string{"0.0123"}, want: "$0.012300"},
		{name: "partial", costs: []string{"0.0123", ""}, want: "$0.012300"},
		{name: "unknown", costs: []string{""}, want: "unknown"},
		{name: "local", costs: []string{""}, local: true, want: "$0.000000"},
	} {
		for _, verbose := range []bool{false, true} {
			for _, piped := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/verbose=%t/piped=%t", tc.name, verbose, piped), func(t *testing.T) {
					home := t.TempDir()
					t.Setenv("HOME", home)
					t.Setenv("USERPROFILE", home)
					t.Setenv("OPENAI_API_KEY", "")
					t.Setenv("STATE_COST_TEST_KEY", "fake")
					requests := make(chan struct{}, 4)
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						index := len(requests)
						requests <- struct{}{}
						if index >= len(tc.costs) {
							t.Error("state made an unexpected provider request")
							w.WriteHeader(500)
							return
						}
						cost := ""
						if tc.costs[index] != "" {
							cost = `,"cost":` + tc.costs[index]
						}
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"prompt_tokens":10,"completion_tokens":5`+cost+`}}`)
					}))
					defer server.Close()
					key := "state-cost-test"
					if tc.local {
						key = "ollama"
					}
					cfg := chconfig.DefaultConfig()
					cfg.CurrentPlatform, cfg.CurrentModel, cfg.SystemPrompt = key, "state-cost-test-model", "S"
					cfg.ModelsDevEnabled, cfg.IsPipedOutput = false, piped
					cfg.EnableSessionSave, cfg.SaveAllSessions = true, true
					cfg.SlowModelPatterns = []string{".*"}
					cfg.Platforms[key] = types.Platform{Name: key, BaseURL: types.BaseURLValue{Single: server.URL + "/v1"}, EnvName: "STATE_COST_TEST_KEY"}
					state := &types.AppState{Config: cfg, Messages: []types.ChatMessage{{Role: "system", Content: "S"}}, ChatHistory: []types.ChatHistory{{User: "S"}}, ImagesOff: true, SessionStartTime: 1783568531}
					cm, pm := chat.NewManager(state), platform.NewManager(cfg)
					cm.SetPlatformManager(pm)
					if verbose {
						pm.EnableVerbose()
					}
					if err := pm.Initialize(); err != nil {
						t.Fatal(err)
					}
					for range tc.costs {
						cm.AddUserMessage("question")
						response, err := pm.SendChatRequest(cm.GetMessages(), cfg.CurrentModel, new(func()), new(bool))
						if err != nil {
							t.Fatal(err)
						}
						cm.AddAssistantMessage(response)
						cm.AddToHistory("question", response)
					}
					out := captureStdout(t, func() {
						if err := handleShowState(cm, ui.NewTerminal(cfg), state, false); err != nil {
							t.Error(err)
						}
					})
					plain := stripANSI.ReplaceAllString(out, "")
					if !strings.Contains(plain, stateTestRow("total cost", tc.want)+"\n") {
						t.Fatalf("cost missing or wrong: %s", out)
					}
					for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
						if len(line) < 19 || line[17] != ' ' || line[18] == ' ' || strings.ContainsRune(line, '\t') {
							t.Fatalf("misaligned state row: %q", line)
						}
					}
					if piped {
						if out != plain {
							t.Fatal("piped state contains ANSI colors")
						}
					} else {
						color := "\033[92m"
						if tc.want == "unknown" || strings.Contains(tc.want, "partial") {
							color = "\033[93m"
						}
						if !strings.Contains(out, fmt.Sprintf("\033[96m%-17s\033[0m %s%s\033[0m\n", "total cost:", color, tc.want)) {
							t.Fatalf("wrong state cost color: %q", out)
						}
					}
					if len(requests) != len(tc.costs) {
						t.Fatal("reading state sent a provider request")
					}
					cm.ClearHistory()
					if cm.SessionCostSummary() != tc.want {
						t.Fatal("clear subtracted already incurred cost")
					}
				})
			}
		}
	}
}

func TestStateCommandHasNoBangAlias(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	// Capture the existing bang shell fallback without executing a real state command.
	if err := os.WriteFile(filepath.Join(home, "sh"), []byte("#!/bin/sh\nprintf 'shell:%s\\n' \"$2\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home)
	state := chconfig.InitializeAppState()
	cm := chat.NewManager(state)
	for _, input := range []string{"!state", "!state anything"} {
		if got := ui.ResolveCommandAlias(input, state.Config); got != input {
			t.Fatalf("unexpected bang alias: %q -> %q", input, got)
		}
		out := captureStdout(t, func() {
			if !handleSpecialCommands(input, cm, nil, ui.NewTerminal(state.Config), state, true, nil) {
				t.Error("existing shell shortcut not handled")
			}
		})
		if want := "shell:" + input[1:] + "\n"; out != want {
			t.Fatalf("bang input no longer uses the shell shortcut: got %q, want %q", out, want)
		}
	}
}

func TestHandleShowStateSessionFileRow(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	state := &types.AppState{
		Config: &types.Config{
			CurrentPlatform:   "openai",
			CurrentModel:      "gpt-5.4-mini",
			SystemPrompt:      "S",
			EnableSessionSave: true,
			SaveAllSessions:   true,
			IsPipedOutput:     true,
		},
		Messages: []types.ChatMessage{{Role: "system", Content: "S"}},
		ChatHistory: []types.ChatHistory{
			{User: "S"},
		},
		SessionStartTime: 1783568531,
	}
	chatManager := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)

	out := captureStdout(t, func() {
		if err := handleShowState(chatManager, terminal, state, false); err != nil {
			t.Fatalf("handleShowState() error: %v", err)
		}
	})
	if !strings.Contains(out, stateTestRow("filename", "ch_session_1783568531.json")) {
		t.Fatalf("expected state output to include session file, got:\n%s", out)
	}

	out = captureStdout(t, func() {
		if err := handleShowState(chatManager, terminal, state, true); err != nil {
			t.Fatalf("handleShowState() with noHistory error: %v", err)
		}
	})
	if strings.Contains(out, "filename:") {
		t.Fatalf("expected noHistory state output to hide session file, got:\n%s", out)
	}
}

func TestProcessDirectQueryRemovesPendingMessageOnProviderError(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	type requestMessage struct {
		Role    string      `json:"role"`
		Content interface{} `json:"content"`
	}
	var requestMessages [][]requestMessage

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Messages []requestMessage `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		requestMessages = append(requestMessages, payload.Messages)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"bad request","type":"invalid_request_error"}}`))
	}))
	defer server.Close()

	cfg := chconfig.DefaultConfig()
	cfg.CurrentPlatform = "ollama"
	cfg.CurrentModel = "test-model"
	cfg.SystemPrompt = "system prompt"
	cfg.SlowModelPatterns = []string{".*"}
	cfg.IsPipedOutput = true
	cfg.Platforms["ollama"] = types.Platform{
		Name:    "ollama",
		BaseURL: types.BaseURLValue{Single: server.URL + "/v1"},
	}
	state := &types.AppState{
		Config:      cfg,
		Messages:    []types.ChatMessage{{Role: "system", Content: cfg.SystemPrompt}},
		ChatHistory: []types.ChatHistory{{User: cfg.SystemPrompt}},
	}
	chatManager := chat.NewManager(state)
	platformManager := platform.NewManager(cfg)
	if err := platformManager.Initialize(); err != nil {
		t.Fatalf("Initialize() error: %v", err)
	}
	terminal := ui.NewTerminal(cfg)

	if err := processDirectQuery("first prompt", chatManager, platformManager, terminal, state, false, false); err == nil {
		t.Fatalf("expected first provider error")
	}
	if len(state.Messages) != 1 {
		t.Fatalf("expected failed prompt to be removed, got %v", state.Messages)
	}

	if err := processDirectQuery("second prompt", chatManager, platformManager, terminal, state, false, false); err == nil {
		t.Fatalf("expected second provider error")
	}
	if len(state.Messages) != 1 {
		t.Fatalf("expected second failed prompt to be removed, got %v", state.Messages)
	}
	if len(requestMessages) != 2 {
		t.Fatalf("expected 2 provider requests, got %d", len(requestMessages))
	}

	secondRequest := requestMessages[1]
	if len(secondRequest) != 2 {
		t.Fatalf("expected second request to contain system and current user only, got %v", secondRequest)
	}
	if secondRequest[1].Role != "user" || secondRequest[1].Content != "second prompt" {
		t.Fatalf("expected second request to exclude failed first prompt, got %v", secondRequest)
	}
}

func TestCLIUtilityAndExportFlags(t *testing.T) {
	binPath := testBinPath

	loadFile := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(loadFile, []byte("hello from load utility"), 0644); err != nil {
		t.Fatalf("failed to write load fixture: %v", err)
	}

	out := runWithTempHome(t, binPath, "-l", loadFile)
	if !strings.Contains(out, "hello from load utility") {
		t.Fatalf("-l should print file content without OpenAI key, got:\n%s", out)
	}
	if strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-l without prompt should not initialize OpenAI, got:\n%s", out)
	}

	out = runWithTempHome(t, binPath, "--export")
	if strings.Contains(out, "flag provided but not defined") {
		t.Fatalf("--export should be registered, got:\n%s", out)
	}

	// Codedump flag aliases and the build flag must all be registered.
	// These do not reach the interactive fzf flow because the directory is
	// invalid, so they are safe to run without a tty.
	for _, flagArg := range []string{"--dump", "-b", "--build", "-y", "--yes"} {
		out = runWithTempHome(t, binPath, flagArg)
		if strings.Contains(out, "flag provided but not defined") {
			t.Fatalf("%s should be registered, got:\n%s", flagArg, out)
		}
	}

	// The removed --name and --pick flags must no longer be registered.
	for _, flagArg := range []string{"--name", "--pick"} {
		out = runWithTempHome(t, binPath, flagArg)
		if !strings.Contains(out, "flag provided but not defined") {
			t.Fatalf("%s should no longer be registered, got:\n%s", flagArg, out)
		}
	}

	out = runWithTempHome(t, binPath, "-e", "write a code block")
	if strings.Contains(out, "no chat history available") {
		t.Fatalf("-e with a prompt should send the prompt before exporting, got:\n%s", out)
	}
	if !strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-e with a prompt should reach platform initialization in this test, got:\n%s", out)
	}
}

// TestVersionFlag verifies --version prints the version and exits
// before any provider/config init. The test binary is built without ldflags,
// so it reports the dev fallback (version=dev).
func TestVersionFlag(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()
	writeChConfig(t, home, map[string]any{"current_platform": "invalid-platform"})
	configPath := filepath.Join(home, ".ch", "config.json")
	if err := os.WriteFile(configPath, []byte("not JSON"), 0600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"--version"}, {"-v", "--version"}, {"--verbose", "--version"}} {
		cmd := exec.Command(binPath, args...)
		cmd.Env = filteredEnv(os.Environ(), map[string]string{
			"HOME":                home,
			"USERPROFILE":         home,
			"CH_DEFAULT_PLATFORM": "openai",
		}, "OPENAI_API_KEY")
		cmd.Stdin = strings.NewReader("must not be sent to a provider")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v should exit cleanly, got %v:\n%s", args, err, out)
		}
		line := strings.TrimSpace(string(out))
		if line != "ch dev" {
			t.Fatalf("%v should print 'ch dev' when built without ldflags, got:\n%s", args, out)
		}
		if strings.Contains(line, "OPENAI_API_KEY") {
			t.Fatalf("%v must not initialize a provider, got:\n%s", args, out)
		}
	}
}

// TestCodeDumpYesFlag verifies -y skips the interactive exclude-picker so the
// codedump runs non-interactively and writes a file without a tty.
func TestCodeDumpYesFlag(t *testing.T) {
	binPath := testBinPath

	home := t.TempDir()
	// Work directory with a couple of source files; the codedump is written
	// into it so it does not pollute the test process CWD.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package main\n"), 0600); err != nil {
		t.Fatalf("write src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("hello\n"), 0600); err != nil {
		t.Fatalf("write src: %v", err)
	}

	// -d -y on a directory with files must complete without a tty and print
	// an auto-named codedump filename (ch_cd*.txt). If the exclude-picker ran,
	// fzf would hang on stdin and this would time out.
	out := runWithPreparedHomeDir(t, binPath, home, dir, "-y", "-d", dir)
	trimmed := strings.TrimSpace(out)
	if !strings.HasPrefix(trimmed, "ch_cd") || !strings.HasSuffix(trimmed, ".txt") {
		t.Fatalf("-y -d should print an auto-named codedump filename, got:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, trimmed)); err != nil {
		t.Fatalf("codedump file %s should exist: %v", trimmed, err)
	}

	// -b -y with a name should write the named file without any fzf.
	named := "my_dump.txt"
	out = runWithPreparedHomeDir(t, binPath, home, dir, "-y", "-b", dir, named)
	if strings.TrimSpace(out) != named {
		t.Fatalf("-y -b <name> should print %q, got:\n%s", named, out)
	}
	if _, err := os.Stat(filepath.Join(dir, named)); err != nil {
		t.Fatalf("named codedump %s should exist: %v", named, err)
	}

	// -b -y with no name should auto-name without opening the filename fzf.
	out = runWithPreparedHomeDir(t, binPath, home, dir, "-y", "-b", dir)
	trimmed = strings.TrimSpace(out)
	if !strings.HasPrefix(trimmed, "ch_cd") || !strings.HasSuffix(trimmed, ".txt") {
		t.Fatalf("-y -b (no name) should auto-name, got:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, trimmed)); err != nil {
		t.Fatalf("auto-named codedump %s should exist: %v", trimmed, err)
	}
}

// extractTokenCount parses the "tokens: <n>" line from `-t` output and
// returns the numeric count. It works for both the colored and piped forms.
func extractTokenCount(out string) int {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		idx := strings.Index(line, "tokens:")
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len("tokens:"):])
		n, err := strconv.Atoi(rest)
		if err != nil {
			return -1
		}
		return n
	}
	return -1
}

func TestTokenCountFlag(t *testing.T) {
	binPath := testBinPath

	tokenFile := filepath.Join(t.TempDir(), "tokens.txt")
	if err := os.WriteFile(tokenFile, []byte("hello from token fixture"), 0644); err != nil {
		t.Fatalf("failed to write token fixture: %v", err)
	}

	out := runWithTempHome(t, binPath, "-t", tokenFile)
	if !strings.Contains(out, "tokens:") {
		t.Fatalf("-t with a file path should print a token count, got:\n%s", out)
	}
	if !strings.Contains(out, tokenFile) {
		t.Fatalf("-t with a file path should report that file as the source, got:\n%s", out)
	}
	if n := extractTokenCount(out); n != 4 {
		t.Fatalf("-t file token count for known fixture: expected 4, got %d (out=%q)", n, out)
	}

	out = runWithTempHomeStdin(t, binPath, "hello from piped stdin", "-t")
	if !strings.Contains(out, "tokens:") {
		t.Fatalf("-t with piped stdin and no file should print a token count, got:\n%s", out)
	}
	if !strings.Contains(out, "stdin") {
		t.Fatalf("-t with piped stdin and no file should report stdin as the source, got:\n%s", out)
	}
	if n := extractTokenCount(out); n != 5 {
		t.Fatalf("-t stdin token count for known input: expected 5, got %d (out=%q)", n, out)
	}

	out = runWithTempHome(t, binPath, "-t")
	if !strings.Contains(out, "no file specified and no piped input available") {
		t.Fatalf("-t with no file and no piped input should fail with a clear error, got:\n%s", out)
	}

	out = runWithTempHome(t, binPath, "-t", filepath.Join(t.TempDir(), "does-not-exist.txt"))
	if !strings.Contains(out, "file does not exist") {
		t.Fatalf("-t with a missing file should fail with a clear error, got:\n%s", out)
	}
}

// writeChConfig writes a minimal config.json under the given home directory.
func writeChConfig(t *testing.T, home string, config map[string]interface{}) {
	t.Helper()
	chDir := filepath.Join(home, ".ch")
	if err := os.MkdirAll(chDir, 0700); err != nil {
		t.Fatalf("failed to create .ch dir: %v", err)
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("failed to marshal config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chDir, "config.json"), data, 0600); err != nil {
		t.Fatalf("failed to write config: %v", err)
	}
}

// writeSessionFile writes a session JSON file under ~/.ch/tmp/ in the given home.
func writeSessionFile(t *testing.T, home string, filename string, session types.SessionFile) {
	t.Helper()
	tmpDir := filepath.Join(home, ".ch", "tmp")
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		t.Fatalf("failed to create tmp dir: %v", err)
	}
	data, err := json.Marshal(session)
	if err != nil {
		t.Fatalf("failed to marshal session: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, filename), data, 0600); err != nil {
		t.Fatalf("failed to write session file: %v", err)
	}
}

// runWithPreparedHome runs the ch binary with a pre-configured temp home,
// allowing files (config, sessions) to be written before execution.
func runWithPreparedHome(t *testing.T, binPath string, home string, args ...string) string {
	t.Helper()
	return runWithPreparedHomeDir(t, binPath, home, "", args...)
}

func runWithPreparedHomeDir(t *testing.T, binPath string, home string, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = filteredEnv(os.Environ(), map[string]string{
		"HOME":                home,
		"USERPROFILE":         home,
		"CH_DEFAULT_PLATFORM": "openai",
		"CH_DEFAULT_MODEL":    "gpt-5.4-mini",
	}, "OPENAI_API_KEY")
	out, _ := cmd.CombinedOutput()
	return string(out)
}

func TestPrintSessionHistory(t *testing.T) {
	history := []types.ChatHistory{
		{User: "system prompt"},
		{User: "Loaded: current.json", Context: "full file contents"},
		{User: "Loaded: legacy.json"},
		{User: "Loaded from ./src: main.go"},
		{User: "Codedump loaded", Context: "full codedump"},
		{User: "pending user prompt"},
		{User: "Loaded: is this a status?", Bot: "No, this is a question."},
		{User: "summarize this", Context: "prompt plus file", Bot: "Summary"},
		{Bot: "standalone response"},
	}
	out := captureStdout(t, func() {
		printSessionHistory(history, "system prompt")
	})
	want := "\033[93mLoaded: current.json\033[0m\n" +
		"\033[93mLoaded: legacy.json\033[0m\n" +
		"\033[93mLoaded from ./src: main.go\033[0m\n" +
		"\033[93mCodedump loaded\033[0m\n" +
		"\033[94muser:\033[0m pending user prompt\n" +
		"\033[94muser:\033[0m Loaded: is this a status?\n" +
		"\033[92mNo, this is a question.\033[0m\n" +
		"\033[94muser:\033[0m summarize this\n" +
		"\033[92mSummary\033[0m\n" +
		"\033[92mstandalone response\033[0m\n"
	if out != want {
		t.Fatalf("unexpected session history output:\ngot: %q\nwant: %q", out, want)
	}
}

func TestContinueSessionCost(t *testing.T) {
	stripANSI := regexp.MustCompile("\x1b\\[[0-9;]*m")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OPENAI_API_KEY", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"answer"}}],"usage":{"cost":0.25}}`)
	}))
	defer server.Close()
	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true, "models_dev_enabled": false,
		"slow_model_patterns": []string{".*"},
		"platforms": map[string]interface{}{
			"ollama": map[string]interface{}{"name": "ollama", "base_url": server.URL + "/v1"},
		},
	})
	writeSessionFile(t, home, "ch_session_latest.json", types.SessionFile{
		Timestamp: 1783804936, Platform: "ollama", Model: "local", BaseURL: server.URL + "/v1",
		ChatHistory: []types.ChatHistory{
			{User: "S"},
			{User: "Loaded: file", Context: "abcdefgh"},
			{User: "ask", Bot: "yes", Platform: "openai", Model: "a"},
			{User: "more", Bot: "done", Platform: "openai", Model: "b"},
		},
	})
	check := func(want string) {
		t.Helper()
		out := runWithPreparedHome(t, testBinPath, home, "-c", "/state")
		if !strings.Contains(stripANSI.ReplaceAllString(out, ""), stateTestRow("total cost", want)) {
			t.Fatalf("expected session cost %s, got %s", want, out)
		}
	}
	check("unknown")
	cache := filepath.Join(home, ".ch", "cache")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	prices := `{"openai":{"models":{"a":{"cost":{"input":1,"output":2}},"b":{"cost":{"input":3,"output":4}}}}}`
	if err := os.WriteFile(filepath.Join(cache, "models_dev.json"), []byte(prices), 0600); err != nil {
		t.Fatal(err)
	}
	// 19 input + 1 output on a, then 29 input + 1 output on b.
	check("~$0.000112")
	for _, want := range []string{"~$0.250112", "~$0.500112"} {
		out := runWithPreparedHome(t, testBinPath, home, "-c", "continue")
		if !strings.Contains(out, "answer") {
			t.Fatalf("continuation failed: %s", out)
		}
		check(want)
	}
}

func TestSessionFlagsLoadSummary(t *testing.T) {
	for _, flag := range []string{"-f", "--fetch", "-c", "--continue"} {
		t.Run(flag, func(t *testing.T) {
			home := t.TempDir()
			writeChConfig(t, home, map[string]interface{}{
				"enable_session_save": true,
			})
			session := types.SessionFile{
				Timestamp: 1783804936,
				Platform:  "openai",
				Model:     "gpt-5.4-mini",
				ChatHistory: []types.ChatHistory{
					{User: "Loaded: ch_session_1753435166.json"},
					{User: "Loaded: notes.txt", Context: "notes content"},
					{User: "hello", Bot: "Hello!"},
				},
			}
			filename := "ch_session_1783804936.json"
			writeSessionFile(t, home, filename, session)
			path := filepath.Join(home, ".ch", "tmp", filename)
			out := runWithPreparedHome(t, testBinPath, home, flag, path)
			for _, summary := range []string{"Loaded: ch_session_1753435166.json", "Loaded: notes.txt"} {
				if !strings.Contains(out, "\033[93m"+summary+"\033[0m\n") {
					t.Fatalf("expected standalone load summary %q, got:\n%s", summary, out)
				}
			}
			if !strings.Contains(out, "\033[94muser:\033[0m hello\n") {
				t.Fatalf("expected user prompt to retain its label, got:\n%s", out)
			}
		})
	}
}

func TestFetchFlagBareName(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	session := types.SessionFile{
		Timestamp: 1783572299,
		Platform:  "openai",
		Model:     "gpt-5.4-mini",
		ChatHistory: []types.ChatHistory{
			{User: "hello from saved session"},
			{User: "what is 2+2", Bot: "4"},
		},
	}
	writeSessionFile(t, home, "ch_session_1783572299.json", session)

	out := runWithPreparedHome(t, binPath, home, "-f", "ch_session_1783572299.json")

	if !strings.Contains(out, "hello from saved session") {
		t.Fatalf("-f with bare name should print session history, got:\n%s", out)
	}
	if !strings.Contains(out, "what is 2+2") {
		t.Fatalf("-f with bare name should print user message, got:\n%s", out)
	}
	if !strings.Contains(out, "4") {
		t.Fatalf("-f with bare name should print bot response, got:\n%s", out)
	}
	if !strings.Contains(out, "ch_session_1783572299.json") {
		t.Fatalf("-f should print session filename, got:\n%s", out)
	}
	if !strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-f should fall through to platform init, got:\n%s", out)
	}
}

func TestFetchFlagFullPath(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	session := types.SessionFile{
		Timestamp: 1783572299,
		Platform:  "openai",
		Model:     "gpt-5.4-mini",
		ChatHistory: []types.ChatHistory{
			{User: "full path session content"},
		},
	}
	fullPath := filepath.Join(home, ".ch", "tmp", "ch_session_1783572299.json")
	writeSessionFile(t, home, "ch_session_1783572299.json", session)

	out := runWithPreparedHome(t, binPath, home, "-f", fullPath)

	if !strings.Contains(out, "full path session content") {
		t.Fatalf("-f with full path should print session history, got:\n%s", out)
	}
	if !strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-f should fall through to platform init, got:\n%s", out)
	}
}

func TestFetchFlagBareNameFromCurrentDirectory(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()
	workDir := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	session := types.SessionFile{
		Timestamp: 1784674737,
		Platform:  "openai",
		Model:     "gpt-5.4-mini",
		ChatHistory: []types.ChatHistory{
			{User: "current directory session content"},
		},
	}
	data, err := json.MarshalIndent(session, "", "  ")
	if err != nil {
		t.Fatalf("failed to marshal session: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "index_ch_dump_1784674737_5.json"), data, 0600); err != nil {
		t.Fatalf("failed to write current directory session file: %v", err)
	}

	out := runWithPreparedHomeDir(t, binPath, home, workDir, "-f", "index_ch_dump_1784674737_5.json")

	if !strings.Contains(out, "current directory session content") {
		t.Fatalf("-f with bare current-directory file should print session history, got:\n%s", out)
	}
	if !strings.Contains(out, "index_ch_dump_1784674737_5.json") {
		t.Fatalf("-f should print current-directory session filename, got:\n%s", out)
	}
	if !strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-f should fall through to platform init, got:\n%s", out)
	}
}

func TestFetchFlagFileNotFound(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	out := runWithPreparedHome(t, binPath, home, "-f", "ch_session_nonexistent.json")

	if !strings.Contains(out, "session file not found: ch_session_nonexistent.json") {
		t.Fatalf("-f with missing file should error clearly, got:\n%s", out)
	}
}

func TestFetchFlagLiteralPathNotFound(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	missingPath := filepath.Join(home, "missing", "session.json")

	out := runWithPreparedHome(t, binPath, home, "-f", missingPath)

	if !strings.Contains(out, "session file not found") {
		t.Fatalf("-f with missing literal path should error clearly, got:\n%s", out)
	}
}

func TestFetchFlagRequiresEnableSessionSave(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	// Config without enable_session_save (defaults to false).
	writeChConfig(t, home, map[string]interface{}{
		"default_model": "gpt-5.4-mini",
	})

	session := types.SessionFile{
		Timestamp: 1783572299,
		Platform:  "openai",
		Model:     "gpt-5.4-mini",
		ChatHistory: []types.ChatHistory{
			{User: "should not load"},
		},
	}
	writeSessionFile(t, home, "ch_session_1783572299.json", session)

	out := runWithPreparedHome(t, binPath, home, "-f", "ch_session_1783572299.json")

	if !strings.Contains(out, "session save feature is disabled in config") {
		t.Fatalf("-f with file arg should require enable_session_save, got:\n%s", out)
	}
	if strings.Contains(out, "should not load") {
		t.Fatalf("-f should not load session when feature is disabled, got:\n%s", out)
	}
}

func TestFetchFlagNoArgRequiresSaveAllSessions(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	// enable_session_save=true but save_all_sessions=false.
	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	out := runWithPreparedHome(t, binPath, home, "-f")

	if !strings.Contains(out, "session search requires save_all_sessions to be enabled in config") {
		t.Fatalf("-f with no arg should require save_all_sessions, got:\n%s", out)
	}
}

func TestFetchFlagNoArgNoSessions(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
		"save_all_sessions":   true,
	})

	out := runWithPreparedHome(t, binPath, home, "-f")

	if !strings.Contains(out, "no sessions found") {
		t.Fatalf("-f with no sessions should report no sessions found, got:\n%s", out)
	}
}

func TestFetchFlagFollowUpPrompt(t *testing.T) {
	binPath := testBinPath
	home := t.TempDir()

	writeChConfig(t, home, map[string]interface{}{
		"enable_session_save": true,
	})

	session := types.SessionFile{
		Timestamp: 1783572299,
		Platform:  "openai",
		Model:     "gpt-5.4-mini",
		ChatHistory: []types.ChatHistory{
			{User: "prior exchange"},
		},
	}
	writeSessionFile(t, home, "ch_session_1783572299.json", session)

	out := runWithPreparedHome(t, binPath, home, "-f", "ch_session_1783572299.json", "follow up query")

	if !strings.Contains(out, "prior exchange") {
		t.Fatalf("-f with prompt should still print loaded session history, got:\n%s", out)
	}
	// Should reach platform init (and fail without API key) rather than
	// entering interactive mode.
	if !strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-f with prompt should fall through to direct query / platform init, got:\n%s", out)
	}
}

// TestReasoningEffortFlagRegistered verifies -r and --reasoning-effort are
// registered as valid flags.
func TestReasoningEffortFlagRegistered(t *testing.T) {
	binPath := testBinPath

	for _, flagArg := range []string{"-r", "--reasoning-effort"} {
		out := runWithTempHome(t, binPath, flagArg)
		if strings.Contains(out, "flag provided but not defined") {
			t.Fatalf("%s should be registered, got:\n%s", flagArg, out)
		}
	}
}

// TestReasoningEffortFlagReachesPlatformInit verifies that -r with a prompt
// reaches platform initialization (and fails without an API key), proving
// the flag value is consumed and the prompt is treated as a direct query.
func TestReasoningEffortFlagReachesPlatformInit(t *testing.T) {
	binPath := testBinPath

	out := runWithTempHome(t, binPath, "-r", "medium", "test prompt")
	if strings.Contains(out, "flag provided but not defined") {
		t.Fatalf("-r should be registered, got:\n%s", out)
	}
	// Should reach platform init (and fail without API key).
	if !strings.Contains(out, "OPENAI_API_KEY") {
		t.Fatalf("-r with prompt should reach platform init, got:\n%s", out)
	}
}

// TestStateOutputIncludesReasoning verifies that >state (handleShowState)
// includes a reasoning line.
func TestStateOutputIncludesReasoning(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	state := &types.AppState{
		Config: &types.Config{
			CurrentPlatform: "openai",
			CurrentModel:    "gpt-5.4-mini",
			SystemPrompt:    "S",
			IsPipedOutput:   true,
		},
		Messages:    []types.ChatMessage{{Role: "system", Content: "S"}},
		ChatHistory: []types.ChatHistory{{User: "S"}},
	}
	chatManager := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)

	out := captureStdout(t, func() {
		_ = handleShowState(chatManager, terminal, state, true)
	})

	if !strings.Contains(out, "reasoning mode:") {
		t.Fatalf("expected state output to include reasoning line, got:\n%s", out)
	}
	if !strings.Contains(out, "default") {
		t.Fatalf("expected 'default' in reasoning state, got:\n%s", out)
	}
}

func TestStateOutputUsesModelReasoningEffortOverride(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	state := &types.AppState{
		Config: &types.Config{
			CurrentPlatform: "openai",
			CurrentModel:    "legacy-model",
			SystemPrompt:    "S",
			IsPipedOutput:   true,
			ReasoningEffortOverrides: []types.ReasoningEffortOverride{
				{Pattern: `^legacy-`, Effort: "default"},
			},
		},
		Messages:        []types.ChatMessage{{Role: "system", Content: "S"}},
		ChatHistory:     []types.ChatHistory{{User: "S"}},
		ReasoningEffort: "high",
	}
	chatManager := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)

	out := captureStdout(t, func() {
		_ = handleShowState(chatManager, terminal, state, true)
	})
	if !strings.Contains(out, stateTestRow("reasoning mode", "default")) {
		t.Fatalf("expected model-specific default reasoning in state output, got:\n%s", out)
	}
}

// TestStateOutputIncludesReasoningEffort verifies that >state shows the
// active reasoning effort when set.
func TestStateOutputIncludesReasoningEffort(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	state := &types.AppState{
		Config: &types.Config{
			CurrentPlatform: "openai",
			CurrentModel:    "gpt-5.4-mini",
			SystemPrompt:    "S",
			IsPipedOutput:   true,
		},
		Messages:        []types.ChatMessage{{Role: "system", Content: "S"}},
		ChatHistory:     []types.ChatHistory{{User: "S"}},
		ReasoningEffort: "high",
	}
	chatManager := chat.NewManager(state)
	terminal := ui.NewTerminal(state.Config)

	out := captureStdout(t, func() {
		_ = handleShowState(chatManager, terminal, state, true)
	})

	if !strings.Contains(out, stateTestRow("reasoning mode", "high")) {
		t.Fatalf("expected 'reasoning: high' in state output, got:\n%s", out)
	}
}

// TestCompressHistoryConfigDefault verifies the default config has
// compress_history set to !z and compress_min_tokens set to 4000.
func TestCompressHistoryConfigDefault(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)
	t.Setenv("CH_DEFAULT_PLATFORM", "")
	t.Setenv("CH_DEFAULT_MODEL", "")

	state := chconfig.InitializeAppState()
	if state.Config.CompressHistory != "!z" {
		t.Errorf("expected CompressHistory=!z, got %q", state.Config.CompressHistory)
	}
	if state.Config.CompressMinTokens != 4000 {
		t.Errorf("expected CompressMinTokens=4000, got %d", state.Config.CompressMinTokens)
	}
}

// TestCompressHistoryLowTokens verifies that CompressHistory refuses
// when the active token count is below the minimum threshold.
func TestCompressHistoryLowTokens(t *testing.T) {
	tempHome := t.TempDir()
	t.Setenv("HOME", tempHome)
	t.Setenv("USERPROFILE", tempHome)

	cfg := &types.Config{
		SystemPrompt:      "S",
		CurrentPlatform:   "openai",
		CurrentModel:      "gpt-4o",
		CompressMinTokens: 4000,
	}
	state := &types.AppState{
		Config: cfg,
		Messages: []types.ChatMessage{
			{Role: "system", Content: "S"},
			{Role: "user", Content: "Q1"},
			{Role: "assistant", Content: "A1"},
		},
		ChatHistory: []types.ChatHistory{
			{User: "S"},
			{User: "Q1", Bot: "A1"},
		},
	}
	m := chat.NewManager(state)
	terminal := ui.NewTerminal(cfg)

	err := m.CompressHistory(terminal)
	if err == nil {
		t.Fatal("expected error for low-token conversation, got nil")
	}
	if !strings.Contains(err.Error(), "compression skipped") {
		t.Errorf("expected 'compression skipped' in error, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "minimum is 4000") {
		t.Errorf("expected 'minimum is 4000' in error, got %q", err.Error())
	}
}

// TestCompressHistoryNoPlatformManager verifies that CompressHistory
// returns an error when the platform manager is not set but the
// token count exceeds the threshold.
func TestCompressHistoryNoPlatformManager(t *testing.T) {
	cfg := &types.Config{
		SystemPrompt:      "S",
		CurrentPlatform:   "openai",
		CurrentModel:      "gpt-4o",
		CompressMinTokens: 4000,
	}
	// Build a large enough message body to exceed the 4000 token threshold.
	// ~4 chars/token, so 20000 chars is ~5000 tokens.
	bigContent := strings.Repeat("This is a test message with enough content to exceed the token threshold. ", 300)
	state := &types.AppState{
		Config:   cfg,
		Messages: []types.ChatMessage{{Role: "system", Content: "S"}, {Role: "user", Content: bigContent}},
		ChatHistory: []types.ChatHistory{
			{User: "S"},
			{User: bigContent, Bot: "response"},
		},
	}
	m := chat.NewManager(state)
	terminal := ui.NewTerminal(cfg)

	err := m.CompressHistory(terminal)
	if err == nil {
		t.Fatal("expected error when platform manager is nil, got nil")
	}
	if !strings.Contains(err.Error(), "platform manager not initialized") {
		t.Errorf("expected 'platform manager not initialized', got %q", err.Error())
	}
}
