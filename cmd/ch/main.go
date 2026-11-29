package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/MehmetMHY/ch/internal/chat"
	"github.com/MehmetMHY/ch/internal/config"
	platformpkg "github.com/MehmetMHY/ch/internal/platform"
	"github.com/MehmetMHY/ch/internal/ui"
	"github.com/MehmetMHY/ch/pkg/types"
	"github.com/ergochat/readline"
	"github.com/google/uuid"
	"github.com/tiktoken-go/tokenizer"
)

// Build metadata. Overridden by ldflags at build time (see Makefile and
// install.sh execute_build). Defaults cover `go run` and unbuilt binaries.
var (
	version   = "dev"
	buildTime = "unknown"
	gitCommit = "unknown"
)

func init() {
	// Override default flag usage to show custom help
	flag.Usage = func() {
		state := config.InitializeAppState()
		terminal := ui.NewTerminal(state.Config)
		terminal.ShowHelp()
		os.Exit(0)
	}
}

func main() {
	// parse command line arguments
	var (
		helpFlag       = flag.Bool("h", false, "Show help")
		versionFlag    = flag.Bool("v", false, "Show version and exit")
		codedumpFlag   = flag.String("d", "", "Generate codedump file (optionally specify directory path)")
		buildDumpFlag  = flag.String("b", "", "Generate codedump with fzf filename picker or a named file (directory, optional filename)")
		platformFlag   = flag.String("p", "", "Switch platform (leave empty for interactive selection)")
		modelFlag      = flag.String("m", "", "Specify model to use")
		allModelsFlag  = flag.String("o", "", "Specify platform and model (format: platform|model)")
		exportCodeFlag = flag.Bool("e", false, "Export code blocks from the last response")
		tokenFlag      = flag.String("t", "", "Estimate token count in file, or piped stdin if no file is given")
		loadFileFlag   = flag.String("l", "", "Load and display file content (supports text, PDF, DOCX, XLSX, CSV)")
		webSearchFlag  = flag.String("w", "", "Perform a web search and print the results")
		scrapeURLFlag  = flag.String("s", "", "Scrape a URL and print the content")
		continueFlag   = flag.Bool("c", false, "Continue from latest session")
		clearFlag      = flag.Bool("clear", false, "Clear latest session")
		historyFlag    = flag.Bool("a", false, "Search and load previous sessions")
		fetchFlag      = flag.Bool("f", false, "Fetch a session into interactive mode (file name, path, or fzf pick)")
		yesFlag        = flag.Bool("y", false, "Skip interactive fzf prompts (codedump exclude-picker)")
		reasoningFlag  = flag.String("r", "", "Set reasoning effort (e.g., low, medium, high, or default to omit)")
	)
	flag.StringVar(tokenFlag, "token", "", "Estimate token count in file, or piped stdin if no file is given")
	flag.StringVar(codedumpFlag, "dump", "", "Generate codedump file (optionally specify directory path)")
	flag.StringVar(buildDumpFlag, "build", "", "Generate codedump with fzf filename picker or a named file (directory, optional filename)")
	flag.BoolVar(continueFlag, "continue", false, "Continue from latest session")
	flag.BoolVar(historyFlag, "history", false, "Search and load previous sessions")
	flag.BoolVar(historyFlag, "hs", false, "Search and load previous sessions")
	flag.BoolVar(fetchFlag, "fetch", false, "Fetch a session into interactive mode (file name, path, or fzf pick)")
	flag.BoolVar(exportCodeFlag, "export", false, "Export code blocks from the last response")
	flag.BoolVar(yesFlag, "yes", false, "Skip interactive fzf prompts (codedump exclude-picker)")
	flag.BoolVar(versionFlag, "version", false, "Show version and exit")
	flag.StringVar(reasoningFlag, "reasoning-effort", "", "Set reasoning effort (e.g., low, medium, high, or default to omit)")

	noHistoryFlag := flag.Bool("n", false, "Disable session saving for this run")
	flag.Bool("no-history", false, "Disable session saving for this run")

	// Allow "-t"/"--token" to be given without a following file path, so piped
	// stdin content can be used instead (e.g. `cat file | ch -t`). The flag
	// package otherwise treats a trailing/bare "-t" as a missing-argument error.
	cliArgs := append([]string(nil), os.Args[1:]...)
	for i, arg := range cliArgs {
		// Match every spelling Go's flag package accepts for these flags
		// (one or two leading dashes are equivalent).
		switch arg {
		case "-t", "--t", "-token", "--token":
			nextIsValue := i+1 < len(cliArgs) && !strings.HasPrefix(cliArgs[i+1], "-")
			if !nextIsValue {
				cliArgs[i] = arg + "="
			}
		}
	}
	if err := flag.CommandLine.Parse(cliArgs); err != nil {
		return
	}

	// handle version flag before config/provider initialization
	if *versionFlag {
		fmt.Printf("ch %s\n", version)
		return
	}

	tokenFlagProvided := false
	reasoningFlagProvided := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "t" || f.Name == "token" {
			tokenFlagProvided = true
		}
		if f.Name == "r" || f.Name == "reasoning-effort" {
			reasoningFlagProvided = true
		}
	})

	// Link -n and --no-history flags together
	if flag.Lookup("no-history").Value.String() == "true" {
		*noHistoryFlag = true
	}
	remainingArgs := flag.Args()

	// initialize application state
	state := config.InitializeAppState()

	// detect if stdout is being piped
	stdoutStat, _ := os.Stdout.Stat()
	if (stdoutStat.Mode() & os.ModeCharDevice) == 0 {
		state.Config.IsPipedOutput = true
	}

	// initialize components
	terminal := ui.NewTerminal(state.Config)
	chatManager := chat.NewManager(state)
	platformManager := platformpkg.NewManager(state.Config)
	chatManager.SetPlatformManager(platformManager)

	// Check if input is being piped
	var pipedInput string
	stat, _ := os.Stdin.Stat()
	if (stat.Mode() & os.ModeCharDevice) == 0 {
		// Input is being piped
		pipedBytes, err := io.ReadAll(os.Stdin)
		if err == nil && len(pipedBytes) > 0 {
			pipedInput = string(pipedBytes)
		}
	}

	// handle help flag
	if *helpFlag {
		terminal.ShowHelp()
		return
	}

	// handle clear session flag
	if *clearFlag {
		if !state.Config.EnableSessionSave {
			terminal.PrintError("session save feature is disabled in config")
			return
		}

		// Confirm before clearing (in red, default to No)
		fmt.Printf("\033[91mdelete all temp files? (y/N)\033[0m ")
		var response string
		_, err := fmt.Scanln(&response)

		// Convert to lowercase and check response
		response = strings.ToLower(strings.TrimSpace(response))
		if response != "y" && response != "yes" {
			fmt.Println("cancelled")
			return
		}

		// Get temp directory using centralized utility
		tmpDir, err := config.GetTempDir()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("failed to get temp directory: %v", err))
			return
		}

		// Delete and recreate temp directory
		err = os.RemoveAll(tmpDir)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error clearing temporary files: %v", err))
			return
		}

		// Recreate empty directory
		err = os.MkdirAll(tmpDir, 0700)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error recreating temporary directory: %v", err))
			return
		}

		return
	}

	// handle history search flag
	if *historyFlag {
		// Check if save_all_sessions is enabled
		if !state.Config.SaveAllSessions {
			terminal.PrintError("history search requires save_all_sessions to be enabled in config")
			return
		}

		session, err := chatManager.SearchSessions(terminal, remainingArgs)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
			return
		}

		// Restore the session and show it
		chatManager.RestoreSessionState(session)

		// Restore reasoning effort from session
		state.ReasoningEffort = session.ReasoningEffort
		state.ReasoningEffortExplicit = session.ReasoningEffortExplicit

		// Re-initialize platform client with restored state
		err = platformManager.Initialize()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("failed to initialize client: %v", err))
			return
		}
		platformManager.SetReasoningEffortPreference(state.ReasoningEffort, state.ReasoningEffortExplicit)

		// Print session info and conversation
		fmt.Printf("\033[91m%s UTC (%s)\033[0m\n", time.Unix(session.Timestamp, 0).UTC().Format("2006-01-02 15:04:05"), filepath.Base(session.SourceFile))

		// Print the entire conversation history
		printSessionHistory(session.ChatHistory, state.Config.SystemPrompt)

		return
	}

	// handle codedump flag (-d/--dump): auto-named, pipe-friendly
	if flag.Lookup("d").Value.String() != flag.Lookup("d").DefValue {
		targetDir := *codedumpFlag
		if targetDir == "" {
			targetDir = "."
		}

		if !isValidCodedumpDir(targetDir) {
			if targetDir != "." {
				terminal.PrintError("invalid directory path or permission denied")
				return
			}
		}

		codedump, err := terminal.CodeDumpFromDirForCLI(targetDir, *yesFlag)
		if err != nil {
			if strings.Contains(err.Error(), "user cancelled") {
				return
			}
			terminal.PrintError(fmt.Sprintf("error generating codedump: %v", err))
			return
		}

		currentDir, err := os.Getwd()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error getting current directory: %v", err))
			return
		}
		filename := generateUniqueCodeDumpFilename(currentDir, codedump)
		err = os.WriteFile(filename, []byte(codedump), 0600)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error writing codedump file: %v", err))
			return
		}

		fmt.Println(filename)
		return
	}

	// handle build dump flag (-b/--build): codedump with fzf filename picker
	// or a named output. The directory is the flag value; an optional filename
	// is the first remaining positional arg:
	//   ch -b .             -> fzf filename picker
	//   ch -b . name.txt    -> saves as name.txt
	if flag.Lookup("b").Value.String() != flag.Lookup("b").DefValue {
		targetDir := *buildDumpFlag
		if targetDir == "" {
			targetDir = "."
		}

		if !isValidCodedumpDir(targetDir) {
			if targetDir != "." {
				terminal.PrintError("invalid directory path or permission denied")
				return
			}
		}

		// An optional filename may be passed as the first remaining arg.
		var buildName string
		if len(remainingArgs) > 0 {
			name, nerr := chat.SanitizeCustomFilename(remainingArgs[0])
			if nerr != nil {
				terminal.PrintError(fmt.Sprintf("invalid codedump filename: %v", nerr))
				return
			}
			buildName = name
		}

		codedump, err := terminal.CodeDumpFromDirForCLI(targetDir, *yesFlag)
		if err != nil {
			if strings.Contains(err.Error(), "user cancelled") {
				return
			}
			terminal.PrintError(fmt.Sprintf("error generating codedump: %v", err))
			return
		}

		currentDir, err := os.Getwd()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error getting current directory: %v", err))
			return
		}

		var filename string
		switch {
		case buildName != "":
			filename = buildName
		case *yesFlag:
			// -y skips all fzf, so auto-name like -d does.
			filename = generateUniqueCodeDumpFilename(currentDir, codedump)
		default:
			// No name and no -y: open the fzf filename picker (same >custom
			// + existing-file overwrite flow as !e export).
			suggested := []string{generateUniqueCodeDumpFilename(currentDir, codedump)}
			picked, perr := chatManager.SelectExportFilename(terminal, nil, suggested, ".txt", "save codedump to (>custom=new): ")
			if perr != nil {
				terminal.PrintError(fmt.Sprintf("codedump cancelled: %v", perr))
				return
			}
			filename = picked
		}

		err = os.WriteFile(filename, []byte(codedump), 0600)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error writing codedump file: %v", err))
			return
		}

		fmt.Println(filename)
		return
	}

	// handle export code flag without a prompt. With a prompt, direct-query mode
	// below sends the request first, then exports code blocks from the response.
	if *exportCodeFlag && len(remainingArgs) == 0 && pipedInput == "" {
		err := handleExportCodeBlocks(chatManager, terminal)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error exporting code blocks: %v", err))
		}
		return
	}

	// handle token counting flag
	if tokenFlagProvided {
		err := handleTokenCount(*tokenFlag, *modelFlag, terminal, state, pipedInput)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error counting tokens: %v", err))
		}
		return
	}

	// Print-only utility flags should not require the default AI platform/API key.
	if *webSearchFlag != "" && len(remainingArgs) == 0 {
		queries := splitByDelimiters(*webSearchFlag)
		var allResults []string
		for _, query := range queries {
			results, err := terminal.WebSearch(query)
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error during web search for '%s': %v", query, err))
				continue
			}
			allResults = append(allResults, results)
		}
		if !state.Config.ShowSearchResults {
			fmt.Print(strings.Join(allResults, "\n\n---\n\n"))
		}
		return
	}

	if *scrapeURLFlag != "" && len(remainingArgs) == 0 {
		urls := splitByDelimiters(*scrapeURLFlag)
		var allContent []string
		for _, url := range urls {
			content, err := terminal.ScrapeURLs([]string{url})
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error scraping URL '%s': %v", url, err))
				continue
			}
			allContent = append(allContent, content)
		}
		fmt.Println(strings.TrimSpace(strings.Join(allContent, "\n\n---\n\n")))
		return
	}

	if *loadFileFlag != "" && len(remainingArgs) == 0 {
		files := splitByDelimiters(*loadFileFlag)
		var allContent []string
		for _, file := range files {
			if terminal.IsURL(file) {
				content, err := terminal.LoadFileContent([]string{file})
				if err != nil {
					terminal.PrintError(fmt.Sprintf("error loading URL '%s': %v", file, err))
					continue
				}
				allContent = append(allContent, content)
				continue
			}

			if _, err := os.Stat(file); os.IsNotExist(err) {
				terminal.PrintError(fmt.Sprintf("file does not exist: %s", file))
				continue
			}

			content, err := terminal.LoadFileContent([]string{file})
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error loading file '%s': %v", file, err))
				continue
			}
			allContent = append(allContent, content)
		}
		fmt.Println(strings.TrimSpace(strings.Join(allContent, "\n\n---\n\n")))
		return
	}

	// Handle -o flag (platform|model format)
	if *allModelsFlag != "" {
		parts := strings.Split(*allModelsFlag, "|")
		if len(parts) != 2 {
			terminal.PrintError("invalid -o format: use platform|model (e.g., openai|gpt-4)")
			return
		}

		platformName := strings.TrimSpace(parts[0])
		modelName := strings.TrimSpace(parts[1])

		if platformName == "" || modelName == "" {
			terminal.PrintError("invalid -o format: platform and model cannot be empty")
			return
		}

		// Validate platform exists
		if platformName != "openai" {
			if _, exists := state.Config.Platforms[platformName]; !exists {
				terminal.PrintError(fmt.Sprintf("platform '%s' not found", platformName))
				return
			}
		}

		*platformFlag = platformName
		*modelFlag = modelName
	}

	// Set platform and model based on precedence: flags > env vars > config file
	finalPlatform := state.Config.CurrentPlatform
	finalModel := state.Config.CurrentModel

	// Environment variables
	if p := os.Getenv("CH_DEFAULT_PLATFORM"); p != "" {
		finalPlatform = p
	}
	if m := os.Getenv("CH_DEFAULT_MODEL"); m != "" {
		finalModel = m
	}

	// Command-line flags override everything
	if *platformFlag != "" {
		finalPlatform = *platformFlag
	}
	if *modelFlag != "" {
		finalModel = *modelFlag
	}

	// Handle -f / --fetch flag: load a session by name/path or via fzf, then
	// fall through to interactive mode (or direct query if a prompt follows).
	sessionRestored := false
	if *fetchFlag {
		var session *types.SessionFile
		var err error

		if len(remainingArgs) > 0 {
			// File-load branch requires session saving to be enabled.
			if !state.Config.EnableSessionSave {
				terminal.PrintError("session save feature is disabled in config")
				return
			}

			sessionArg := remainingArgs[0]
			var resolvedPath string

			if strings.Contains(sessionArg, string(filepath.Separator)) {
				// Has slashes: treat as a literal path.
				resolvedPath = sessionArg
			} else {
				// Bare name: prefer a file in the current directory, then fall
				// back to the temp session directory for saved-session names.
				if _, statErr := os.Stat(sessionArg); statErr == nil {
					resolvedPath = sessionArg
				} else {
					tmpDir, dirErr := config.GetTempDir()
					if dirErr != nil {
						terminal.PrintError(fmt.Sprintf("failed to get temp directory: %v", dirErr))
						return
					}
					resolvedPath = filepath.Join(tmpDir, sessionArg)
				}
			}

			if _, statErr := os.Stat(resolvedPath); statErr != nil {
				terminal.PrintError(fmt.Sprintf("session file not found: %s", sessionArg))
				return
			}

			session, err = chatManager.LoadCustomHistoryFile(resolvedPath)
			if err != nil {
				terminal.PrintError(fmt.Sprintf("%v", err))
				return
			}

			// Consume the file argument so the rest can act as a prompt.
			remainingArgs = remainingArgs[1:]
		} else {
			// No argument: fzf pick across saved sessions.
			if !state.Config.SaveAllSessions {
				terminal.PrintError("session search requires save_all_sessions to be enabled in config")
				return
			}

			session, err = chatManager.SearchSessions(terminal, nil)
			if err != nil {
				terminal.PrintError(fmt.Sprintf("%v", err))
				return
			}
		}

		chatManager.RestoreSessionState(session)
		chatManager.ForkSessionOnNextSave()
		sessionRestored = true

		// Override the final platform and model with session values.
		finalPlatform = session.Platform
		finalModel = session.Model

		// Restore reasoning effort from session (unless overridden by CLI later)
		state.ReasoningEffort = session.ReasoningEffort
		state.ReasoningEffortExplicit = session.ReasoningEffortExplicit

		// Print session restoration message in red.
		fmt.Printf("\033[91m%s UTC (%s)\033[0m\n", time.Unix(session.Timestamp, 0).UTC().Format("2006-01-02 15:04:05"), filepath.Base(session.SourceFile))

		// Print the entire conversation history.
		printSessionHistory(session.ChatHistory, state.Config.SystemPrompt)
	}

	// Handle continue flag BEFORE platform initialization
	if *continueFlag {
		// Check if session save is enabled in config
		if !state.Config.EnableSessionSave {
			terminal.PrintError("session save feature is disabled in config")
			return
		}

		var session *types.SessionFile
		var err error

		// Check if a custom history file path was provided
		if len(remainingArgs) > 0 {
			customPath := remainingArgs[0]
			// Check if it's a valid file path
			if _, statErr := os.Stat(customPath); statErr == nil {
				// File exists, load it as a custom history file
				session, err = chatManager.LoadCustomHistoryFile(customPath)
				if err != nil {
					terminal.PrintError(fmt.Sprintf("%v", err))
					return
				}
				// Remove the path from remainingArgs so it doesn't get treated as a query
				remainingArgs = remainingArgs[1:]
			} else {
				// Path provided but file doesn't exist, treat as latest session
				session, err = chatManager.LoadLatestSessionState()
				if err != nil {
					// If no session found, exit with error
					if !strings.Contains(err.Error(), "no session file found") {
						terminal.PrintError(fmt.Sprintf("error loading session: %v", err))
						return
					}
					terminal.PrintError("no previous session found to continue from")
					return
				}
			}
		} else {
			// No custom path provided, load latest session
			session, err = chatManager.LoadLatestSessionState()
			if err != nil {
				// If no session found, exit with error
				if !strings.Contains(err.Error(), "no session file found") {
					terminal.PrintError(fmt.Sprintf("error loading session: %v", err))
					return
				}
				terminal.PrintError("no previous session found to continue from")
				return
			}
		}

		// Restore session state successfully
		chatManager.RestoreSessionState(session)
		sessionRestored = true

		// Override the final platform and model with session values
		finalPlatform = session.Platform
		finalModel = session.Model

		// Restore reasoning effort from session (unless overridden by CLI later)
		state.ReasoningEffort = session.ReasoningEffort
		state.ReasoningEffortExplicit = session.ReasoningEffortExplicit

		// Print session restoration message in red
		fmt.Printf("\033[91m%s UTC (%s)\033[0m\n", time.Unix(session.Timestamp, 0).UTC().Format("2006-01-02 15:04:05"), filepath.Base(session.SourceFile))

		// Print the entire conversation history
		printSessionHistory(session.ChatHistory, state.Config.SystemPrompt)

	}

	// Apply the final platform and model (if not restored from session)
	if !sessionRestored && (finalPlatform != state.Config.CurrentPlatform || finalModel != state.Config.CurrentModel) {
		// If the platform was changed via flag/env, we may need to select a model for it
		if *platformFlag != "" {
			result, err := platformManager.SelectPlatform(finalPlatform, finalModel, terminal.FzfSelect)
			if err != nil {
				terminal.PrintError(fmt.Sprintf("%v", err))
				return
			}
			if result != nil {
				chatManager.SetCurrentPlatform(result["platform_name"].(string))
				chatManager.SetCurrentModel(result["picked_model"].(string))
			}
		} else {
			chatManager.SetCurrentPlatform(finalPlatform)
			chatManager.SetCurrentModel(finalModel)
		}
	}

	// initialize platform client
	err := platformManager.Initialize()
	if err != nil {
		terminal.PrintError(fmt.Sprintf("failed to initialize client: %v", err))
		return
	}

	// Apply reasoning effort: CLI flag takes precedence over restored
	// session and config default. Apply after session restore and
	// platform init so the explicit CLI value wins.
	if reasoningFlagProvided {
		normalized := platformpkg.NormalizeEffort(*reasoningFlag)
		state.ReasoningEffort = normalized
		state.ReasoningEffortExplicit = true
		state.Config.ReasoningEffort = normalized
	}
	platformManager.SetReasoningEffortPreference(state.ReasoningEffort, state.ReasoningEffortExplicit)

	// handle web search flag
	if *webSearchFlag != "" {
		queries := splitByDelimiters(*webSearchFlag)
		prompt := strings.Join(flag.Args(), " ")

		// Combine results from multiple queries
		var allResults []string
		for _, query := range queries {
			results, err := terminal.WebSearch(query)
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error during web search for '%s': %v", query, err))
				continue
			}
			allResults = append(allResults, results)
		}

		combinedResults := strings.Join(allResults, "\n\n---\n\n")

		// If no prompt, just display results
		if prompt == "" {
			fmt.Print(combinedResults)
			return
		}

		// If prompt provided, send to AI with context
		err := handleFlagWithPrompt(chatManager, platformManager, terminal, state, combinedResults, prompt, *noHistoryFlag)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error: %v", err))
		}
		return
	}

	// handle scrape URL flag
	if *scrapeURLFlag != "" {
		urls := splitByDelimiters(*scrapeURLFlag)
		prompt := strings.Join(flag.Args(), " ")

		// Combine content from multiple URLs
		var allContent []string
		for _, url := range urls {
			content, err := terminal.ScrapeURLs([]string{url})
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error scraping URL '%s': %v", url, err))
				continue
			}
			allContent = append(allContent, content)
		}

		combinedContent := strings.Join(allContent, "\n\n---\n\n")

		// If no prompt, just display content
		if prompt == "" {
			fmt.Println(strings.TrimSpace(combinedContent))
			return
		}

		// If prompt provided, send to AI with context
		err := handleFlagWithPrompt(chatManager, platformManager, terminal, state, combinedContent, prompt, *noHistoryFlag)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error: %v", err))
		}
		return
	}

	// handle load file flag
	if *loadFileFlag != "" {
		files := splitByDelimiters(*loadFileFlag)
		prompt := strings.Join(flag.Args(), " ")
		loaded, err := terminal.LoadChatContent(files, state.ImagesOff)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error loading content: %v", err))
			return
		}
		printImageLoadWarnings(loaded, terminal)
		if len(loaded.Images) == 0 {
			err = handleFlagWithPrompt(chatManager, platformManager, terminal, state, loaded.Text, prompt, *noHistoryFlag)
		} else {
			err = chatManager.AddLoadedContent("Loaded: "+strings.Join(files, ", ")+" [image]", loaded)
			if err == nil {
				if state.Config.EnableSessionSave && !*noHistoryFlag {
					err = chatManager.SaveSessionState()
				}
				if err == nil {
					err = processDirectQuery(prompt, chatManager, platformManager, terminal, state, *exportCodeFlag, *noHistoryFlag)
				}
			}
		}
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error: %v", err))
		}
		return
	}

	// set up signal handling
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		for range sigChan {
			if state.IsStreaming && state.StreamingCancel != nil {
				fmt.Print("\r\033[K")
				state.StreamingCancel()
			} else if state.IsExecutingCommand && state.CommandCancel != nil {
				fmt.Print("\r\033[K")
				state.CommandCancel()
			} else {
				if state.Config.EnableSessionSave && !*noHistoryFlag {
					_ = chatManager.SaveSessionState()
				}
				os.Exit(0)
			}
		}
	}()

	// handle direct query mode (with piped input support)
	if len(remainingArgs) > 0 || pipedInput != "" {
		var query string

		// Build the query from piped input and/or arguments
		if pipedInput != "" && len(remainingArgs) > 0 {
			// Both piped input and arguments: combine them
			// Format: "piped content" + " " + "arguments"
			query = strings.TrimSpace(pipedInput) + " " + strings.Join(remainingArgs, " ")
		} else if pipedInput != "" {
			// Only piped input
			query = strings.TrimSpace(pipedInput)
		} else {
			// Only arguments (backward compatible)
			query = strings.Join(remainingArgs, " ")
		}

		err := processDirectQuery(query, chatManager, platformManager, terminal, state, *exportCodeFlag, *noHistoryFlag)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
		}
		return
	}

	// interactive mode
	runInteractiveMode(chatManager, platformManager, terminal, state, *noHistoryFlag)

	if state.Config.EnableSessionSave && !*noHistoryFlag {
		if err := chatManager.SaveSessionState(); err != nil {
			terminal.PrintError(fmt.Sprintf("failed to save session: %v", err))
		}
	}
}

func processDirectQuery(query string, chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState, exportCode bool, noHistory bool) error {
	if handleSpecialCommands(query, chatManager, platformManager, terminal, state, noHistory, nil) {
		return nil
	}

	chatManager.AddUserMessage(query)

	response, err := platformManager.SendChatRequest(chatManager.GetMessages(), chatManager.GetCurrentModel(), &state.StreamingCancel, &state.IsStreaming)
	if err != nil {
		chatManager.RemovePendingUserMessage(query)
		if err.Error() == "request was interrupted" {
			return nil
		}
		return err
	}

	chatManager.AddAssistantMessage(response)
	chatManager.AddToHistory(query, response)

	// Auto-save session state if enabled (unless -nh flag is set)
	if state.Config.EnableSessionSave && !noHistory {
		if err := chatManager.SaveSessionState(); err != nil {
			terminal.PrintError(fmt.Sprintf("warning: failed to save session: %v", err))
		}
	}

	// Export code blocks if -e flag was used
	if exportCode {
		filePaths, exportErr := chatManager.ExportCodeBlocks(terminal)
		if exportErr != nil {
			terminal.PrintError(fmt.Sprintf("error exporting code blocks: %v", exportErr))
		} else if len(filePaths) > 0 {
			for _, filePath := range filePaths {
				fmt.Println(filePath)
			}
		}
	}

	return nil
}

// resizeWriter updates readline's dimensions between erasing the old rendering
// and drawing the new one. A zero-length wrapped write provides that hook;
// ordinary output must not consume the pending size update.
type resizeWriter struct {
	io.Writer
	mu     sync.Mutex
	resize func()
}

func (w *resizeWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		w.mu.Lock()
		resize := w.resize
		w.resize = nil
		w.mu.Unlock()
		if resize != nil {
			resize()
		}
	}
	return w.Writer.Write(p)
}

// Readline serializes wrapped writes with prompt rendering. While prompting,
// Write(nil) erases at the old width, updates dimensions through resizeWriter,
// and redraws at the new width. Between prompts it only updates dimensions.
func makeResizeHandler(rl *readline.Instance, output *resizeWriter, stop <-chan struct{}) func(func()) {
	return func(cb func()) {
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGWINCH)
		go func() {
			defer signal.Stop(ch)
			for {
				select {
				case <-stop:
					return
				case <-ch:
					output.mu.Lock()
					output.resize = cb
					output.mu.Unlock()
					_, _ = rl.Write(nil)
				}
			}
		}()
	}
}

func runInteractiveMode(chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState, noHistory bool) {
	var resizeCallback func()
	output := &resizeWriter{Writer: os.Stdout}
	resizeStop := make(chan struct{})
	rl, err := readline.NewEx(&readline.Config{
		Prompt:                 "\033[94muser: \033[0m",
		InterruptPrompt:        "", // Don't show ^C when Ctrl+C is pressed
		EOFPrompt:              "exit",
		DisableAutoSaveHistory: true,
		Stdout:                 output,
		FuncOnWidthChanged:     func(cb func()) { resizeCallback = cb },
	})
	if err != nil {
		panic(err)
	}
	makeResizeHandler(rl, output, resizeStop)(resizeCallback)
	defer rl.Close()
	defer close(resizeStop)

	if noHistory && state.Config.EnableSessionSave {
		fmt.Printf("\033[91mChat Is Temporary\033[0m\n")
	}

	if state.Config.EnableSessionSave && !noHistory {
		if _, err := chatManager.PrepareSessionFilePath(); err != nil {
			terminal.PrintError(fmt.Sprintf("error preparing session file: %v", err))
		}
	}

	for {
		line, err := rl.Readline()
		if err != nil {
			if err == readline.ErrInterrupt {
				// Ctrl+C pressed - clear input and continue
				if !state.Config.MuteNotifications {
					fmt.Printf("\033[93mpress ctrl+d to exit\033[0m\n")
				}
				continue
			}
			// io.EOF (Ctrl+D) or other errors - exit
			break
		}
		// Save the command before handling it so editor text follows it in history.
		_ = rl.SaveToHistory(line)
		input := strings.TrimSpace(line)

		if input == "" {
			continue
		}

		// Check if input ends with backslash for automatic multi-line continuation
		if strings.HasSuffix(input, state.Config.MultiLine) && input != state.Config.MultiLine {
			// Remove trailing backslash from the first line
			input = strings.TrimSuffix(input, state.Config.MultiLine)
			input = strings.TrimRight(input, " \t")

			var lines []string
			if input != "" {
				lines = append(lines, input)
			}

			// Create a new readline instance for multi-line input.
			// FuncOnWidthChanged is a no-op so this short-lived instance does not
			// register its own SIGWINCH handler (the library's default uses a
			// global sync.Once and would hijack the main instance's resize
			// handling).
			multiLineRl, err := readline.NewEx(&readline.Config{
				Prompt:             "... ",
				HistoryFile:        "/dev/null", // Disable history for multi-line
				FuncOnWidthChanged: func(func()) {},
			})
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error creating multi-line input: %v", err))
				continue
			}

			multiLineActive := true
			for multiLineActive {
				line, err := multiLineRl.Readline()
				if err != nil {
					if err == readline.ErrInterrupt || err == io.EOF {
						_ = multiLineRl.Close()
						multiLineActive = false
						break
					}
					break
				}

				// Check if line ends with backslash
				if strings.HasSuffix(line, state.Config.MultiLine) {
					// Remove trailing backslash and continue to next line
					line = strings.TrimSuffix(line, state.Config.MultiLine)
					line = strings.TrimRight(line, " \t")
					lines = append(lines, line)
				} else {
					// No backslash at end - this is the final line
					lines = append(lines, line)
					multiLineActive = false
					break
				}
			}

			if err := multiLineRl.Close(); err != nil {
				terminal.PrintError(fmt.Sprintf("error closing multi-line input: %v", err))
			}

			input = strings.Join(lines, "\n")
			if strings.TrimSpace(input) == "" {
				continue
			}
		}

		if handleSpecialCommands(input, chatManager, platformManager, terminal, state, noHistory, rl) {
			continue
		}

		chatManager.AddUserMessage(input)

		// Start loading animation for non-streaming models
		var loadingDone chan bool
		if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
			loadingDone = make(chan bool)
			go terminal.ShowLoadingAnimation("thinking", loadingDone)
		}
		response, err := platformManager.SendChatRequest(chatManager.GetMessages(), chatManager.GetCurrentModel(), &state.StreamingCancel, &state.IsStreaming)

		// Stop loading animation if it was started
		if loadingDone != nil {
			loadingDone <- true
		}

		if err != nil {
			chatManager.RemovePendingUserMessage(input)
			if err.Error() == "request was interrupted" {
				continue
			}
			terminal.PrintError(fmt.Sprintf("%v", err))
			continue
		}

		// Print response for non-streaming models
		if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
			if state.Config.IsPipedOutput {
				fmt.Printf("%s\n", response)
			} else {
				fmt.Printf("\033[92m%s\033[0m\n", response)
			}
		}

		chatManager.AddAssistantMessage(response)
		chatManager.AddToHistory(input, response)

		// Auto-save session state if enabled (unless -nh flag is set)
		if state.Config.EnableSessionSave && !noHistory {
			if err := chatManager.SaveSessionState(); err != nil {
				terminal.PrintError(fmt.Sprintf("warning: failed to save session: %v", err))
			}
		}
	}
}

// resolveCommandAlias rewrites only valid named-command aliases. In particular,
// unknown slash input must never reach the bang-prefixed shell fallback.
func resolveCommandAlias(input string, cfg *types.Config) string {
	if len(input) < 2 || (input[0] != '!' && input[0] != '/') {
		return input
	}

	bindings := []struct {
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
		{cfg.ShellRecordSilent, true},
		{cfg.ShellRecord, true},
		{cfg.EditorInput, true},
		{cfg.ExportChat, true},
		{cfg.Backtrack, false},
		{cfg.AnswerSearch, true},
		{cfg.ScrapeURL, true},
		{cfg.WebSearch, true},
		{cfg.CopyToClipboard, false},
		{cfg.QuickCopyLatest, false},
		{cfg.CompressHistory, false},
	}

	// Configured spellings take precedence, even when their argument form is
	// invalid. An alias must not repurpose another command's configured key.
	for _, binding := range bindings {
		if binding.key != "" && (input == binding.key || strings.HasPrefix(input, binding.key+" ")) {
			return input
		}
	}
	for _, key := range []string{cfg.ShellOption, cfg.MultiLine} {
		if key != "" && (input == key || strings.HasPrefix(input, key+" ")) {
			return input
		}
	}

	for _, binding := range bindings {
		key := binding.key
		if len(key) < 2 || (key[0] != '!' && key[0] != '/') || strings.ContainsAny(key[1:], "!/ \t\r\n") {
			continue
		}
		prefix := "/"
		if key[0] == '/' {
			prefix = "!"
		}
		alias := prefix + key[1:]
		if input == alias || (binding.arguments && strings.HasPrefix(input, alias+" ")) {
			// Preserve arguments byte-for-byte, including paths and quoting.
			return key + input[len(alias):]
		}
	}
	return input
}

func handleSpecialCommands(input string, chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState, noHistory bool, rl *readline.Instance) bool {
	return handleSpecialCommandsInternal(input, chatManager, platformManager, terminal, state, false, noHistory, rl)
}

func handleSpecialCommandsInternal(input string, chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState, fromHelp bool, noHistory bool, rl *readline.Instance) bool {
	input = resolveCommandAlias(input, state.Config)
	config := state.Config

	switch {
	case input == config.ExitKey:
		if state.Config.EnableSessionSave && !noHistory {
			_ = chatManager.SaveSessionState()
		}
		os.Exit(0)
		return true

	case input == config.HelpKey || input == "help":
		selectedCommand := terminal.ShowHelpFzf()
		if selectedCommand == ">state" {
			err := handleShowState(chatManager, terminal, state, noHistory)
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error showing state: %v", err))
			}
			return true
		}
		if selectedCommand != "" {
			// Recursively handle the selected command
			return handleSpecialCommandsInternal(selectedCommand, chatManager, platformManager, terminal, state, true, noHistory, rl)
		}
		return true

	case input == config.ClearHistory:
		chatManager.ClearHistory()
		terminal.PrintInfo("history cleared")
		return true

	case input == config.ModelSwitch:
		models, err := platformManager.ListModels()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error fetching models: %v", err))
			return true
		}

		selectedModel, err := terminal.FzfSelect(models, "model: ")
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error selecting model: %v", err))
			return true
		}

		if selectedModel != "" {
			chatManager.SetCurrentModel(selectedModel)
			if !config.MuteNotifications {
				terminal.PrintModelSwitch(selectedModel)
			}
		}
		return true

	case strings.HasPrefix(input, config.ModelSwitch+" "):
		modelName := strings.TrimPrefix(input, config.ModelSwitch+" ")
		chatManager.SetCurrentModel(modelName)
		if !config.MuteNotifications {
			terminal.PrintModelSwitch(modelName)
		}
		return true

	case input == config.PlatformSwitch:
		result, err := platformManager.SelectPlatform("", "", terminal.FzfSelect)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
		} else if result != nil {
			chatManager.SetCurrentPlatform(result["platform_name"].(string))
			chatManager.SetCurrentModel(result["picked_model"].(string))
			config.CurrentBaseURL = result["base_url"].(string)
			err = platformManager.Initialize()
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error initializing client: %v", err))
			} else {
				if !config.MuteNotifications {
					terminal.PrintPlatformSwitch(result["platform_name"].(string), result["picked_model"].(string))
				}
			}
		}
		return true

	case strings.HasPrefix(input, config.PlatformSwitch+" "):
		platformName := strings.TrimPrefix(input, config.PlatformSwitch+" ")
		result, err := platformManager.SelectPlatform(platformName, "", terminal.FzfSelect)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
		} else if result != nil {
			chatManager.SetCurrentPlatform(result["platform_name"].(string))
			chatManager.SetCurrentModel(result["picked_model"].(string))
			config.CurrentBaseURL = result["base_url"].(string)
			err = platformManager.Initialize()
			if err != nil {
				terminal.PrintError(fmt.Sprintf("error initializing client: %v", err))
			} else {
				if !config.MuteNotifications {
					terminal.PrintPlatformSwitch(result["platform_name"].(string), result["picked_model"].(string))
				}
			}
		}
		return true

	case input == config.AllModels:
		return handleAllModels(chatManager, platformManager, terminal, state)

	case input == config.ReasoningEffortSwitch:
		return handleReasoningEffort("", chatManager, platformManager, terminal, state)

	case strings.HasPrefix(input, config.ReasoningEffortSwitch+" "):
		arg := strings.TrimSpace(strings.TrimPrefix(input, config.ReasoningEffortSwitch+" "))
		return handleReasoningEffort(arg, chatManager, platformManager, terminal, state)

	case config.ImageControl != "" && (input == config.ImageControl || strings.HasPrefix(input, config.ImageControl+" ")):
		handled := handleImageControl(strings.TrimSpace(strings.TrimPrefix(input, config.ImageControl)), terminal, state)
		if state.Config.EnableSessionSave && !noHistory {
			if err := chatManager.SaveSessionState(); err != nil {
				terminal.PrintError(fmt.Sprintf("failed to save image settings: %v", err))
			}
		}
		return handled

	case input == config.LoadFiles:
		return handleFileLoad(chatManager, terminal, state, "")

	case strings.HasPrefix(input, config.LoadFiles+" "):
		dirPath := strings.TrimSpace(strings.TrimPrefix(input, config.LoadFiles+" "))
		return handleFileLoad(chatManager, terminal, state, dirPath)

	case input == config.CodeDump:
		return handleCodeDump(chatManager, terminal, state)

	case input == config.ShellRecordSilent:
		if fromHelp {
			fmt.Printf("\033[93m%s - record shell session (output not saved to history)\033[0m\n", config.ShellRecordSilent)
			return true
		}
		return handleShellRecord(chatManager, terminal, state, false)

	case strings.HasPrefix(input, config.ShellRecordSilent+" "):
		command := strings.TrimPrefix(input, config.ShellRecordSilent+" ")
		if fromHelp {
			return true
		}
		return handleShellCommand(command, chatManager, terminal, state, false)

	case input == config.ShellRecord, input == config.ShellOption:
		if fromHelp {
			fmt.Printf("\033[93m%s - record shell session\033[0m\n", config.ShellRecord)
			return true
		}
		return handleShellRecord(chatManager, terminal, state, true)

	case strings.HasPrefix(input, config.ShellRecord+" "), strings.HasPrefix(input, config.ShellOption+" "):
		var command string
		if strings.HasPrefix(input, config.ShellRecord+" ") {
			command = strings.TrimPrefix(input, config.ShellRecord+" ")
		} else {
			command = strings.TrimPrefix(input, config.ShellOption+" ")
		}
		if fromHelp {
			fmt.Printf("\033[93m%s [command] - record shell session\033[0m\n", config.ShellRecord)
			return true
		}
		return handleShellCommand(command, chatManager, terminal, state, true)

	case input == "!!":
		if fromHelp {
			return true
		}
		return handleShellRecord(chatManager, terminal, state, false)

	case strings.HasPrefix(input, "!! "):
		if fromHelp {
			return true
		}
		command := strings.TrimPrefix(input, "!! ")
		return handleShellCommand(command, chatManager, terminal, state, false)

	case strings.HasPrefix(input, config.EditorInput+" "):
		arg := strings.TrimSpace(strings.TrimPrefix(input, config.EditorInput+" "))

		if fromHelp {
			fmt.Printf("\033[93m%s [buff] - text editor mode (saved text: Up to recall)\033[0m\n", config.EditorInput)
			return true
		}

		if arg == "buff" {
			// Buffer mode: load content into memory without sending to model
			userInput, err := chatManager.HandleTerminalInput()
			if err != nil {
				terminal.PrintError(fmt.Sprintf("%v", err))
				return true
			}

			// Editor text bypasses Readline, so remember it explicitly for Up-arrow recall.
			if rl != nil {
				_ = rl.SaveToHistory(userInput)
			}

			fmt.Printf("\033[94m> %s\033[0m\n", strings.ReplaceAll(userInput, "\n", "\n> "))

			chatManager.AddUserMessage(userInput)
			chatManager.AddToHistoryWithContext("Text editor buffer loaded", "", userInput)
			return true
		}

		// Unknown argument
		terminal.PrintError(fmt.Sprintf("unknown argument '%s'. Use '%s' or '%s buff'", arg, config.EditorInput, config.EditorInput))
		return true

	case input == config.EditorInput:
		if fromHelp {
			fmt.Printf("\033[93m%s [buff] - text editor mode (saved text: Up to recall)\033[0m\n", config.EditorInput)
			return true
		}

		userInput, err := chatManager.HandleTerminalInput()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
			return true
		}

		// Remember the complete prompt before sending, including on failure or cancellation.
		if rl != nil {
			_ = rl.SaveToHistory(userInput)
		}

		fmt.Printf("\033[94m> %s\033[0m\n", strings.ReplaceAll(userInput, "\n", "\n> "))

		chatManager.AddUserMessage(userInput)

		var loadingDone chan bool
		if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
			loadingDone = make(chan bool)
			go terminal.ShowLoadingAnimation("Thinking", loadingDone)
		}

		response, err := platformManager.SendChatRequest(chatManager.GetMessages(), chatManager.GetCurrentModel(), &state.StreamingCancel, &state.IsStreaming)

		if loadingDone != nil {
			loadingDone <- true
		}

		if err != nil {
			chatManager.RemovePendingUserMessage(userInput)
			if err.Error() == "request was interrupted" {
				return true
			}
			terminal.PrintError(fmt.Sprintf("%v", err))
			return true
		}

		if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
			fmt.Printf("\033[92m%s\033[0m\n", response)
		}

		chatManager.AddAssistantMessage(response)
		chatManager.AddToHistory(userInput, response)
		return true

	case input == config.ExportChat || strings.HasPrefix(input, config.ExportChat+" "):
		// Extract optional filename from "!e <filename>"
		targetFile := ""
		if strings.HasPrefix(input, config.ExportChat+" ") {
			targetFile = strings.TrimSpace(strings.TrimPrefix(input, config.ExportChat+" "))
			// Strip surrounding quotes (e.g. !e "hi.txt" -> hi.txt) so the
			// shell-style quoting does not become part of the filename.
			targetFile = strings.Trim(targetFile, "\"'")
			// Sanitize: strip path separators so the file stays in cwd.
			if targetFile != "" {
				if sanitized, serr := chat.SanitizeCustomFilename(targetFile); serr == nil {
					targetFile = sanitized
				}
			}
		}
		err := handleExportChatInteractive(chatManager, terminal, state, targetFile)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error exporting chat: %v", err))
		}
		return true

	case input == config.Backtrack:
		backtrackedCount, err := chatManager.BacktrackHistory(terminal)
		if err != nil {
			terminal.PrintError(err.Error())
		} else {
			terminal.PrintInfo(fmt.Sprintf("backtracked by %d", backtrackedCount))
		}
		return true

	case input == config.AnswerSearch || strings.HasPrefix(input, config.AnswerSearch+" "):
		if !config.SaveAllSessions {
			terminal.PrintError("session search requires save_all_sessions to be enabled in config")
			return true
		}

		args := strings.Fields(strings.TrimPrefix(input, config.AnswerSearch))
		session, err := chatManager.SearchSessions(terminal, args)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
			return true
		}

		// Restore the session
		chatManager.RestoreSessionState(session)
		chatManager.ForkSessionOnNextSave()

		// Populate readline history with the loaded session's user prompts
		if rl != nil {
			for _, entry := range session.ChatHistory {
				if entry.User != "" && entry.User != state.Config.SystemPrompt {
					_ = rl.SaveToHistory(entry.User)
				}
			}
		}

		// Re-initialize platform client
		err = platformManager.Initialize()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error initializing client: %v", err))
			return true
		}

		// Print session info and conversation
		fmt.Printf("\033[91m%s UTC (%s)\033[0m\n", time.Unix(session.Timestamp, 0).UTC().Format("2006-01-02 15:04:05"), filepath.Base(session.SourceFile))

		// Print the entire conversation history
		printSessionHistory(session.ChatHistory, state.Config.SystemPrompt)

		return true

	case input == config.ScrapeURL:
		if fromHelp {
			fmt.Printf("\033[93m%s [url] - scrape URL(s)\033[0m\n", config.ScrapeURL)
			return true
		}

		// Extract all URLs from both chat history and messages
		historyURLs := terminal.ExtractURLsFromChatHistory(chatManager.GetChatHistory())
		messageURLs := terminal.ExtractURLsFromMessages(chatManager.GetMessages())

		// Combine and deduplicate URLs while preserving order
		seen := make(map[string]bool)
		var allURLs []string
		for _, url := range historyURLs {
			if !seen[url] {
				allURLs = append(allURLs, url)
				seen[url] = true
			}
		}
		for _, url := range messageURLs {
			if !seen[url] {
				allURLs = append(allURLs, url)
				seen[url] = true
			}
		}

		if len(allURLs) == 0 {
			terminal.PrintError("no URLs found in chat history")
			return true
		}

		// Let user select URLs using fzf with multi-select (tab key)
		selectedURLs, err := terminal.FzfMultiSelect(allURLs, "select urls to scrape (tab=multi): ")
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error selecting URLs: %v", err))
			return true
		}

		if len(selectedURLs) == 0 {
			return true
		}

		// Scrape the selected URLs
		return handleScrapeURLs(selectedURLs, chatManager, terminal, state)

	case strings.HasPrefix(input, config.ScrapeURL+" "):
		urls := strings.Fields(strings.TrimPrefix(input, config.ScrapeURL+" "))
		return handleScrapeURLs(urls, chatManager, terminal, state)

	case input == config.WebSearch:
		if fromHelp {
			fmt.Printf("\033[93m%s [query] - web search\033[0m\n", config.WebSearch)
			return true
		}

		// Extract all sentences from chat history
		allSentences := terminal.ExtractSentencesFromChatHistory(chatManager.GetChatHistory(), chatManager.GetMessages())

		if len(allSentences) == 0 {
			terminal.PrintError("no sentences found in chat history")
			return true
		}

		// Let user select a sentence using fzf
		selectedSentence, err := terminal.FzfSelect(allSentences, "select sentence to search: ")
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error selecting sentence: %v", err))
			return true
		}

		if selectedSentence == "" {
			return true
		}

		// Use the selected sentence as the search query
		return handleWebSearch(selectedSentence, chatManager, terminal, state)

	case strings.HasPrefix(input, config.WebSearch+" "):
		query := strings.TrimPrefix(input, config.WebSearch+" ")
		return handleWebSearch(query, chatManager, terminal, state)

	case input == config.CopyToClipboard:
		err := terminal.CopyResponsesInteractive(chatManager.GetChatHistory(), chatManager.GetMessages())
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
		}
		return true

	case input == config.QuickCopyLatest:
		err := terminal.CopyLatestResponseToClipboard(chatManager.GetChatHistory())
		if err != nil {
			terminal.PrintError(fmt.Sprintf("%v", err))
		} else {
			terminal.PrintInfo("latest response copied to clipboard")
		}
		return true

	case input == config.MultiLine:
		var lines []string
		terminal.PrintInfo("multi-line mode (exit with '\\')")

		// Create a new readline instance for multi-line input.
		// FuncOnWidthChanged is a no-op so this short-lived instance does not
		// register its own SIGWINCH handler (the library's default uses a global
		// sync.Once and would hijack the main instance's resize handling).
		multiLineRl, err := readline.NewEx(&readline.Config{
			Prompt:             "... ",
			HistoryFile:        "/dev/null", // Disable history for multi-line
			FuncOnWidthChanged: func(func()) {},
		})
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error creating multi-line input: %v", err))
			return true
		}
		defer multiLineRl.Close()

		for {
			line, err := multiLineRl.Readline()
			if err != nil {
				if err == readline.ErrInterrupt || err == io.EOF {
					return true // Exit silently
				}
				break // Exit for other errors
			}
			if line == config.MultiLine {
				break
			}
			lines = append(lines, line)
		}

		fullInput := strings.Join(lines, "\n")
		if strings.TrimSpace(fullInput) == "" {
			return true
		}

		chatManager.AddUserMessage(fullInput)

		// Start loading animation for non-streaming models
		var loadingDone chan bool
		if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
			loadingDone = make(chan bool)
			go terminal.ShowLoadingAnimation("Thinking", loadingDone)
		}

		response, err := platformManager.SendChatRequest(chatManager.GetMessages(), chatManager.GetCurrentModel(), &state.StreamingCancel, &state.IsStreaming)

		// Stop loading animation if it was started
		if loadingDone != nil {
			loadingDone <- true
		}

		if err != nil {
			chatManager.RemovePendingUserMessage(fullInput)
			if err.Error() == "request was interrupted" {
				return true
			}
			terminal.PrintError(fmt.Sprintf("%v", err))
			return true
		}

		// Print response for non-streaming models
		if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
			if state.Config.IsPipedOutput {
				fmt.Printf("%s\n", response)
			} else {
				fmt.Printf("\033[92m%s\033[0m\n", response)
			}
		}

		chatManager.AddAssistantMessage(response)
		chatManager.AddToHistory(fullInput, response)
		return true

	case input == config.CompressHistory:
		if fromHelp {
			fmt.Printf("\033[93m%s - compress conversation history\033[0m\n", config.CompressHistory)
			return true
		}
		return handleCompress(chatManager, platformManager, terminal, state)

	case strings.HasPrefix(input, "!!"):
		if fromHelp {
			return true
		}
		command := strings.TrimPrefix(input, "!!")
		return handleShellCommand(command, chatManager, terminal, state, false)

	case strings.HasPrefix(input, config.ShellOption):
		if fromHelp {
			return true
		}
		command := strings.TrimPrefix(input, config.ShellOption)
		return handleShellCommand(command, chatManager, terminal, state, true)

	default:
		return false
	}
}

// printSessionHistory distinguishes context-load summaries from user prompts.
func printSessionHistory(history []types.ChatHistory, systemPrompt string) {
	for _, entry := range history {
		if entry.User == systemPrompt {
			continue
		}
		if entry.User != "" {
			// Older sessions can have file-load summaries without a Context field.
			isLoadSummary := entry.Bot == "" && (entry.Context != "" ||
				strings.HasPrefix(entry.User, "Loaded: ") ||
				strings.HasPrefix(entry.User, "Loaded from "))
			if isLoadSummary {
				fmt.Printf("\033[93m%s\033[0m\n", entry.User)
			} else {
				fmt.Printf("\033[94muser:\033[0m %s\n", entry.User)
			}
		}
		if entry.Bot != "" {
			fmt.Printf("\033[92m%s\033[0m\n", entry.Bot)
		}
	}
}

func handleFileLoad(chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState, dirPath string) bool {
	dirPath = strings.Trim(strings.TrimSpace(dirPath), "\"'")
	if dirPath != "" {
		if info, err := os.Stat(dirPath); err == nil && !info.IsDir() {
			loaded, err := terminal.LoadChatContent([]string{dirPath}, state.ImagesOff)
			if err == nil {
				err = chatManager.AddLoadedContent("Loaded: "+dirPath, loaded)
			}
			if err != nil {
				terminal.PrintError(err.Error())
			} else {
				printImageLoadStatus(loaded, terminal, state)
			}
			return true
		}
	}
	var files []string
	var err error
	var targetPath string

	if dirPath == "" {
		// Use current directory
		targetPath, _ = os.Getwd()
		files, err = terminal.GetCurrentDirFilesRecursive()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error reading current directory: %v", err))
			return true
		}
		if len(files) == 0 {
			terminal.PrintError("no files found in current directory")
			return true
		}
	} else {
		// Use specified directory
		if _, err := os.Stat(dirPath); os.IsNotExist(err) {
			terminal.PrintError(fmt.Sprintf("directory does not exist: %s", dirPath))
			return true
		}
		targetPath = dirPath
		files, err = terminal.GetDirFilesRecursive(dirPath)
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error reading directory %s: %v", dirPath, err))
			return true
		}
		if len(files) == 0 {
			terminal.PrintError(fmt.Sprintf("no files found in directory: %s", dirPath))
			return true
		}
	}

	// Check if this is a shallow load directory and inform the user
	if config.IsShallowLoadDir(state.Config, targetPath) {
		terminal.PrintInfo("shallow loading")
	}

	selections, err := terminal.FzfMultiSelect(files, "files: ")
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error selecting files: %v", err))
		return true
	}

	if len(selections) == 0 {
		return true
	}

	// Resolve full paths if using custom directory
	var fullPaths []string
	if dirPath != "" {
		for _, selection := range selections {
			fullPaths = append(fullPaths, filepath.Join(dirPath, selection))
		}
	} else {
		fullPaths = selections
	}

	loaded, err := terminal.LoadChatContent(fullPaths, state.ImagesOff)
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error loading content: %v", err))
		return true
	}

	if loaded.Text != "" || len(loaded.Images) != 0 {
		var historySummary string
		if dirPath != "" {
			historySummary = fmt.Sprintf("Loaded from %s: %s", dirPath, strings.Join(selections, ", "))
		} else {
			historySummary = fmt.Sprintf("Loaded: %s", strings.Join(selections, ", "))
		}
		if err := chatManager.AddLoadedContent(historySummary, loaded); err != nil {
			terminal.PrintError(err.Error())
		} else {
			printImageLoadStatus(loaded, terminal, state)
		}
	}

	return true
}

func printImageLoadStatus(loaded types.LoadedContent, terminal *ui.Terminal, state *types.AppState) {
	printImageLoadWarnings(loaded, terminal)
	for _, img := range loaded.Images {
		terminal.PrintInfo(fmt.Sprintf("Loaded: %s (%d bytes)", img.Name, len(img.Data)))
	}
	if len(loaded.Images) != 0 {
		printImageSendingOff(terminal, state)
	}
}

func printImageLoadWarnings(loaded types.LoadedContent, terminal *ui.Terminal) {
	for _, warning := range loaded.Warnings {
		terminal.PrintError(warning)
	}
}

func printImageSendingOff(terminal *ui.Terminal, state *types.AppState) {
	if state.ImagesOff && !state.Config.IsPipedOutput {
		terminal.PrintError("image sending is off (set " + state.Config.ImageControl + " to resume)")
	}
}

func handleImageControl(arg string, terminal *ui.Terminal, state *types.AppState) bool {
	switch arg {
	case "off", "on":
		state.ImagesOff = arg == "off"
		terminal.PrintInfo("image sending: " + arg)
		return true
	case "":
	default:
		terminal.PrintError("usage: " + state.Config.ImageControl + " [on|off]")
		return true
	}
	if len(state.Images) == 0 {
		terminal.PrintInfo("no images loaded")
		return true
	}
	printImageSendingOff(terminal, state)
	var options []string
	for i, img := range state.Images {
		label := "enabled"
		if img.Disabled {
			label = "disabled"
		}
		options = append(options, fmt.Sprintf("%d [%s] %s (%d bytes)", i+1, label, img.Name, len(img.Data)))
	}
	selected, err := terminal.FzfMultiSelect(options, "toggle images (tab=multi): ")
	if err != nil {
		terminal.PrintError(err.Error())
		return true
	}
	for _, selection := range selected {
		for i, option := range options {
			if selection == option {
				state.Images[i].Disabled = !state.Images[i].Disabled
				label := "enabled"
				if state.Images[i].Disabled {
					label = "disabled"
				}
				terminal.PrintInfo(state.Images[i].Name + ": " + label)
			}
		}
	}
	return true
}

func handleCodeDump(chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState) bool {
	codedump, err := terminal.CodeDump()
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error generating codedump: %v", err))
		return true
	}

	if codedump != "" {
		chatManager.AddUserMessage(codedump)
		chatManager.AddToHistoryWithContext("Codedump loaded", "", codedump)
	}

	return true
}

func handleShellRecord(chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState, saveToHistory bool) bool {
	sessionContent, err := terminal.RecordShellSession()
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error recording shell session: %v", err))
		return true
	}

	if strings.TrimSpace(sessionContent) != "" {
		lines := strings.Split(sessionContent, "\n")
		var cleanedLines []string
		for _, line := range lines {
			if !strings.HasPrefix(line, "Script started on") && !strings.HasPrefix(line, "Script done on") {
				cleanedLines = append(cleanedLines, line)
			}
		}
		cleanedContent := strings.Join(cleanedLines, "\n")

		formattedContent := fmt.Sprintf("The user ran the following shell session and here is the output:\n\n---\n%s\n---", cleanedContent)

		if saveToHistory {
			chatManager.AddUserMessage(formattedContent)
			chatManager.AddToHistoryWithContext("Shell session loaded", "", formattedContent)
		}
	} else {
		terminal.PrintInfo("no activity recorded in shell session")
	}

	return true
}

func handleShellCommand(command string, chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState, saveToHistory bool) bool {
	if command == "" {
		terminal.PrintError("no command specified")
		return true
	}

	// Execute the command with live streaming
	cmd := exec.Command("sh", "-c", command) // #nosec G204 -- Shell execution is an explicit user-triggered CLI feature.

	// Create pipes for stdout and stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		terminal.PrintError(fmt.Sprintf("failed to create stdout pipe: %v", err))
		return true
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		terminal.PrintError(fmt.Sprintf("failed to create stderr pipe: %v", err))
		return true
	}

	// Start the command
	if err := cmd.Start(); err != nil {
		terminal.PrintError(fmt.Sprintf("failed to start command: %v", err))
		return true
	}

	// Set up signal handling for command interruption
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt)
	defer signal.Stop(sigChan)

	// Capture output while streaming it live
	var outputBuffer strings.Builder

	// Read stdout and stderr concurrently
	done := make(chan bool, 2)

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Println(line)
			outputBuffer.WriteString(line + "\n")
		}
		done <- true
	}()

	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Println(line)
			outputBuffer.WriteString(line + "\n")
		}
		done <- true
	}()

	// Wait for either command completion or interruption
	cmdDone := make(chan error, 1)
	go func() {
		cmdDone <- cmd.Wait()
	}()

	var cmdErr error
	select {
	case <-sigChan:
		// Interrupt received - kill the command
		if err := cmd.Process.Kill(); err != nil {
			terminal.PrintError(fmt.Sprintf("failed to kill command: %v", err))
		}
		fmt.Println("\ncommand interrupted")

		// Wait for goroutines to finish reading any remaining output
		go func() {
			<-done
			<-done
		}()

		cmdErr = fmt.Errorf("command interrupted by user")

	case cmdErr = <-cmdDone:
		// Command completed normally
		// Wait for both goroutines to finish
		<-done
		<-done
	}

	outputStr := outputBuffer.String()

	var result string
	if cmdErr != nil {
		result = fmt.Sprintf("Command: %s\nError: %v\nOutput:\n%s", command, cmdErr, outputStr)
	} else {
		result = fmt.Sprintf("Command: %s\nOutput:\n%s", command, outputStr)
	}

	// Format the content for the chat context (uses full output)
	formattedContent := fmt.Sprintf("The user executed the following command and here is the output:\n\n---\n%s\n---", result)

	if saveToHistory {
		chatManager.AddUserMessage(formattedContent)
		chatManager.AddToHistoryWithContext(fmt.Sprintf("!x %s", command), "Command executed and output added to context", formattedContent)
	}

	return true
}

func isValidCodedumpDir(dirPath string) bool {
	// Never allow root directory
	if dirPath == "/" {
		return false
	}

	// Check if path exists and is a directory
	info, err := os.Stat(dirPath)
	if err != nil {
		return false
	}

	return info.IsDir()
}

func handleExportCodeBlocks(chatManager *chat.Manager, terminal *ui.Terminal) error {
	filePaths, err := chatManager.ExportCodeBlocks(terminal)
	if err != nil {
		return err
	}

	if len(filePaths) == 0 {
		terminal.PrintInfo("no code blocks found in the last response")
		return nil
	}

	for _, filePath := range filePaths {
		fmt.Println(filePath)
	}

	return nil
}

func handleExportChatInteractive(chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState, targetFile string) error {
	filePath, err := chatManager.ExportChatInteractive(terminal, targetFile)
	if err != nil {
		return err
	}

	if filePath != "" {
		fmt.Println(filePath)
	}

	return nil
}

func handleShowState(chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState, noHistory bool) error {
	// Get current time
	currentDate := time.Now().Format("2006-01-02")
	currentTime := time.Now().Format("15:04:05 MST")

	// Get platform and model
	platformName := chatManager.GetCurrentPlatform()
	model := chatManager.GetCurrentModel()
	sessionFile := ""
	if state.Config.EnableSessionSave && !noHistory {
		if _, err := chatManager.PrepareSessionFilePath(); err != nil {
			return err
		}
		sessionFile = chatManager.CurrentSessionFileName()
	}

	// Get chat history and count
	chatHistory := chatManager.GetChatHistory()
	chatCount := len(chatHistory) - 1 // Subtract system prompt

	// Calculate total token count (including both history and messages for accuracy)
	var totalContent string
	for _, entry := range chatHistory {
		totalContent += entry.User + " " + entry.Bot + " "
	}
	// Also include messages to account for web search results and scrapes
	for _, message := range chatManager.GetMessages() {
		totalContent += message.Content + " "
	}

	encoding := tokenizer.Cl100kBase
	enc, err := tokenizer.Get(encoding)
	if err != nil {
		return fmt.Errorf("error getting tokenizer: %v", err)
	}

	tokenCount, err := enc.Count(totalContent)
	if err != nil {
		return fmt.Errorf("error counting tokens: %v", err)
	}

	// Print the state
	combinedDateTime := currentDate + " " + currentTime
	if state.Config.IsPipedOutput {
		fmt.Printf("%s %s\n", "date:", combinedDateTime)
		if sessionFile != "" {
			fmt.Printf("%s %s\n", "file:", sessionFile)
		}
		fmt.Printf("%s %s\n", "platform:", platformName)
		fmt.Printf("%s %s\n", "model:", model)
		effectiveEffort := platformpkg.ResolveConfiguredReasoningEffort(state.Config, model, state.ReasoningEffort, state.ReasoningEffortExplicit)
		reasoningDesc := platformpkg.DescribeEffortState(effectiveEffort,
			platformpkg.ResolveCapability(platformName, model, state.Config))
		fmt.Printf("%s %s\n", "reasoning:", reasoningDesc)
		fmt.Printf("%s %d\n", "chats:", chatCount)
		fmt.Printf("%s %d\n", "tokens:", tokenCount)
	} else {
		fmt.Printf("\033[96m%s\033[0m \033[93m%s\033[0m\n", "date:", combinedDateTime)
		if sessionFile != "" {
			fmt.Printf("\033[96m%s\033[0m \033[93m%s\033[0m\n", "file:", sessionFile)
		}
		fmt.Printf("\033[96m%s\033[0m \033[95m%s\033[0m\n", "platform:", platformName)
		fmt.Printf("\033[96m%s\033[0m \033[95m%s\033[0m\n", "model:", model)
		effectiveEffort := platformpkg.ResolveConfiguredReasoningEffort(state.Config, model, state.ReasoningEffort, state.ReasoningEffortExplicit)
		reasoningDesc := platformpkg.DescribeEffortState(effectiveEffort,
			platformpkg.ResolveCapability(platformName, model, state.Config))
		fmt.Printf("\033[96m%s\033[0m \033[95m%s\033[0m\n", "reasoning:", reasoningDesc)
		fmt.Printf("\033[96m%s\033[0m \033[92m%d\033[0m\n", "chats:", chatCount)
		fmt.Printf("\033[96m%s\033[0m \033[91m%d\033[0m\n", "tokens:", tokenCount)
	}

	if len(state.Images) != 0 || state.ImagesOff {
		active, bytes := 0, 0
		for _, img := range state.Images {
			if !state.ImagesOff && !img.Disabled {
				active++
				bytes += len(img.Data)
			}
		}
		sizeMB := float64(bytes) / 1_000_000
		if bytes > 0 && sizeMB < 0.01 {
			sizeMB = 0.01
		}
		size := strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", sizeMB), "0"), ".")
		if state.Config.IsPipedOutput {
			fmt.Printf("images: %d/%d active (%s MB)\n", active, len(state.Images), size)
		} else {
			fmt.Printf("\033[96mimages:\033[0m \033[92m%d/%d active (%s MB)\033[0m\n", active, len(state.Images), size)
		}
	}
	return nil
}

func handleTokenCount(filePath string, model string, terminal *ui.Terminal, state *types.AppState, pipedInput string) error {
	var content string
	sourceLabel := filePath

	if filePath != "" {
		// Check if file exists
		if _, err := os.Stat(filePath); os.IsNotExist(err) {
			return fmt.Errorf("file does not exist: %s", filePath)
		}

		// Read file content
		data, err := os.ReadFile(filePath) // #nosec G304 -- Token counting intentionally reads a user-provided file path.
		if err != nil {
			return fmt.Errorf("error reading file: %v", err)
		}
		content = string(data)
	} else if pipedInput != "" {
		content = pipedInput
		sourceLabel = "stdin"
	} else {
		return fmt.Errorf("no file specified and no piped input available")
	}

	// Determine model for tokenization
	targetModel := model
	if targetModel == "" {
		targetModel = state.Config.CurrentModel
		if targetModel == "" {
			targetModel = state.Config.DefaultModel
		}
	}

	// Map model names to tokenizer encodings
	var encoding tokenizer.Encoding
	switch {
	case strings.Contains(strings.ToLower(targetModel), "gpt-4"):
		encoding = tokenizer.Cl100kBase
	case strings.Contains(strings.ToLower(targetModel), "gpt-3.5"):
		encoding = tokenizer.Cl100kBase
	case strings.Contains(strings.ToLower(targetModel), "gpt-2"):
		encoding = tokenizer.R50kBase
	case strings.Contains(strings.ToLower(targetModel), "claude"):
		encoding = tokenizer.Cl100kBase // Use cl100k_base as approximation for Claude
	default:
		encoding = tokenizer.Cl100kBase // Default to cl100k_base
	}

	// Get tokenizer
	enc, err := tokenizer.Get(encoding)
	if err != nil {
		return fmt.Errorf("error getting tokenizer: %v", err)
	}

	// Count tokens without materializing the token slice
	tokenCount, err := enc.Count(content)
	if err != nil {
		return fmt.Errorf("error counting tokens: %v", err)
	}

	// Print results with colors matching the project's style
	if state.Config.IsPipedOutput {
		fmt.Printf("%s %s\n", "file:", sourceLabel)
		fmt.Printf("%s %s\n", "model:", targetModel)
		fmt.Printf("%s %d\n", "tokens:", tokenCount)
	} else {
		fmt.Printf("\033[96m%s\033[0m %s\n", "file:", sourceLabel)
		fmt.Printf("\033[96m%s\033[0m \033[95m%s\033[0m\n", "model:", targetModel)
		fmt.Printf("\033[96m%s\033[0m \033[91m%d\033[0m\n", "tokens:", tokenCount)
	}

	return nil
}

// splitByDelimiters splits a string by both commas and pipes, trimming whitespace
func splitByDelimiters(input string) []string {
	// First split by comma
	parts := strings.Split(input, ",")
	var result []string

	for _, part := range parts {
		// Then split each part by pipe
		subParts := strings.Split(part, "|")
		for _, subPart := range subParts {
			trimmed := strings.TrimSpace(subPart)
			if trimmed != "" {
				result = append(result, trimmed)
			}
		}
	}

	return result
}

// handleFlagWithPrompt sends context and prompt to AI, then displays response
// context: the loaded/scraped/searched content
// prompt: the user's query/instruction
func handleFlagWithPrompt(chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState, context string, prompt string, noHistory bool) error {
	// Combine context and prompt for the message
	combinedMessage := context + "\n\n" + prompt

	chatManager.AddUserMessage(combinedMessage)

	// Start loading animation for non-streaming models
	var loadingDone chan bool
	if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
		loadingDone = make(chan bool)
		go terminal.ShowLoadingAnimation("thinking", loadingDone)
	}

	response, err := platformManager.SendChatRequest(chatManager.GetMessages(), chatManager.GetCurrentModel(), &state.StreamingCancel, &state.IsStreaming)

	// Stop loading animation if it was started
	if loadingDone != nil {
		loadingDone <- true
	}

	if err != nil {
		chatManager.RemovePendingUserMessage(combinedMessage)
		if err.Error() == "request was interrupted" {
			return nil
		}
		return err
	}

	// Print response for non-streaming models
	if platformManager.IsReasoningModel(chatManager.GetCurrentModel()) {
		if state.Config.IsPipedOutput {
			fmt.Printf("%s\n", response)
		} else {
			fmt.Printf("\033[92m%s\033[0m\n", response)
		}
	}

	chatManager.AddAssistantMessage(response)
	chatManager.AddToHistoryWithContext(prompt, response, context)

	// Auto-save session state if enabled (unless -nh flag is set)
	if state.Config.EnableSessionSave && !noHistory {
		if err := chatManager.SaveSessionState(); err != nil {
			terminal.PrintError(fmt.Sprintf("warning: failed to save session: %v", err))
		}
	}

	return nil
}

// handleScrapeURLs handles the !s command for scraping URLs
func handleScrapeURLs(urls []string, chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState) bool {
	if len(urls) == 0 {
		terminal.PrintError("no URLs provided")
		return true
	}

	content, err := terminal.ScrapeURLs(urls)
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error scraping URLs: %v", err))
		return true
	}

	if content != "" {
		chatManager.AddUserMessage(content)
		historySummary := fmt.Sprintf("Scraped: %s", strings.Join(urls, ", "))
		chatManager.AddToHistoryWithContext(historySummary, "", content)
	}

	return true
}

// handleWebSearch handles the !w command for web search
func handleWebSearch(query string, chatManager *chat.Manager, terminal *ui.Terminal, state *types.AppState) bool {
	if query == "" {
		terminal.PrintError("no search query provided")
		return true
	}

	content, err := terminal.WebSearch(query)
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error searching: %v", err))
		return true
	}

	if content != "" {
		chatManager.AddUserMessage(content)
		historySummary := fmt.Sprintf("Web search: %s", query)
		chatManager.AddToHistoryWithContext(historySummary, "", content)
	}

	return true
}

// generateUniqueCodeDumpFilename generates a unique filename for code dump with collision detection
func generateUniqueCodeDumpFilename(currentDir, content string) string {
	baseHash := chat.GenerateHashFromContent(content, 8)
	filename := fmt.Sprintf("ch_cd%s.txt", baseHash)
	fullPath := filepath.Join(currentDir, filename)

	// Check if file exists, if not return it
	if _, err := os.Stat(fullPath); os.IsNotExist(err) {
		return filename
	}

	// If file exists, try with different offsets
	for offset := 1; offset <= 10; offset++ {
		newHash := chat.GenerateHashFromContentWithOffset(content, 8, offset)
		filename = fmt.Sprintf("ch_cd%s.txt", newHash)
		fullPath = filepath.Join(currentDir, filename)

		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			return filename
		}
	}

	// If still colliding, add a numeric suffix
	for counter := 1; counter <= 999; counter++ {
		filename = fmt.Sprintf("ch_cd%s_%03d.txt", baseHash, counter)
		fullPath = filepath.Join(currentDir, filename)

		if _, err := os.Stat(fullPath); os.IsNotExist(err) {
			return filename
		}
	}

	// Fallback to original UUID if everything fails
	return fmt.Sprintf("ch_cd%s.txt", uuid.New().String())
}

// handleReasoningEffort handles the !r command for selecting or setting
// reasoning effort. With an empty arg it opens an fzf picker filtered to
// the current model's supported values. With a non-empty arg it sets
// the value directly after validation.
func handleReasoningEffort(arg string, chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState) bool {
	currentModel := chatManager.GetCurrentModel()
	currentPlatform := chatManager.GetCurrentPlatform()

	cap := platformpkg.ResolveCapability(currentPlatform, currentModel, state.Config)

	// Direct argument: !r low, !r default
	if arg != "" {
		normalized := platformpkg.NormalizeEffort(arg)

		if platformpkg.IsProviderDefault(normalized) {
			state.ReasoningEffort = ""
			state.ReasoningEffortExplicit = true
			platformManager.SetReasoningEffort("")
			if !state.Config.MuteNotifications {
				terminal.PrintInfo("reasoning: default")
			}
			return true
		}

		// Validate against metadata if available.
		if cap.Status == platformpkg.CapStatusSupported {
			if !platformpkg.IsEffortValueValid(normalized, cap.AllowedValues) {
				terminal.PrintError(fmt.Sprintf("unsupported reasoning effort '%s' for %s on %s (supported: %s)",
					normalized, currentModel, currentPlatform, strings.Join(cap.AllowedValues, ", ")))
				return true
			}
		} else if cap.Status == platformpkg.CapStatusUnsupported {
			terminal.PrintError(fmt.Sprintf("reasoning effort is not supported by %s on %s", currentModel, currentPlatform))
			return true
		}
		// CapStatusUnknown: allow as unverified user override.

		state.ReasoningEffort = normalized
		state.ReasoningEffortExplicit = true
		platformManager.SetReasoningEffort(normalized)
		if !state.Config.MuteNotifications {
			label := normalized
			if cap.Status == platformpkg.CapStatusUnknown {
				label = normalized + " (unverified)"
			}
			terminal.PrintInfo("reasoning: " + label)
		}
		return true
	}

	// No argument: open fzf picker.
	options := platformpkg.BuildEffortOptions(cap)
	if len(options) <= 1 && cap.Status == platformpkg.CapStatusUnsupported {
		terminal.PrintError(fmt.Sprintf("reasoning effort is not supported by %s on %s", currentModel, currentPlatform))
		return true
	}

	selected, err := terminal.FzfSelect(options, "reasoning effort: ")
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error selecting reasoning effort: %v", err))
		return true
	}

	if selected == "" {
		return true
	}

	effort := platformpkg.LabelToEffort(selected)
	state.ReasoningEffort = effort
	state.ReasoningEffortExplicit = true
	platformManager.SetReasoningEffort(effort)

	if !state.Config.MuteNotifications {
		if effort == "" {
			terminal.PrintInfo("reasoning: provider default")
		} else if cap.Status == platformpkg.CapStatusUnknown {
			terminal.PrintInfo("reasoning: " + effort + " (unverified)")
		} else {
			terminal.PrintInfo("reasoning: " + effort)
		}
	}
	return true
}

// handleCompress handles the !z command for compressing conversation
// history. It delegates to chatManager.CompressHistory which summarises
// the active Messages via a silent model request and rebuilds the
// runtime context. On failure (too short, not enough tokens, request
// error, or cancellation) nothing is mutated.
func handleCompress(chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState) bool {
	if err := chatManager.CompressHistory(terminal); err != nil {
		terminal.PrintError(fmt.Sprintf("%v", err))
		return true
	}
	if !state.Config.MuteNotifications {
		terminal.PrintInfo("history compressed")
	}
	return true
}

// handleAllModels handles the !o command for selecting from all available models
func handleAllModels(chatManager *chat.Manager, platformManager *platformpkg.Manager, terminal *ui.Terminal, state *types.AppState) bool {
	// Create channels for async operation
	type modelResult struct {
		models []string
		err    error
	}
	resultChan := make(chan modelResult)

	// Start fetching models in a goroutine
	go func() {
		models, err := platformManager.FetchAllModelsAsync()
		resultChan <- modelResult{models, err}
	}()

	// Show loading animation
	done := make(chan bool)
	go terminal.ShowLoadingAnimation("fetching models", done)

	// Wait for models to be fetched
	result := <-resultChan
	done <- true // Stop animation

	if result.err != nil {
		terminal.PrintError(fmt.Sprintf("%v", result.err))
		return true
	}

	if len(result.models) == 0 {
		terminal.PrintError("no models found")
		return true
	}

	models := result.models

	// Create a map to store platform and model info indexed by display string
	type modelInfo struct {
		platform string
		model    string
	}
	modelMap := make(map[string]modelInfo)

	for _, m := range models {
		parts := strings.SplitN(m, "|", 2)
		if len(parts) == 2 {
			platform := parts[0]
			modelName := parts[1]
			modelMap[m] = modelInfo{platform, modelName}
		}
	}

	selectedModel, err := terminal.FzfSelect(models, "model: ")
	if err != nil {
		terminal.PrintError(fmt.Sprintf("error selecting model: %v", err))
		return true
	}

	if selectedModel == "" {
		return true
	}

	// Look up the platform and model from the map
	info, exists := modelMap[selectedModel]
	if !exists {
		terminal.PrintError("invalid model selection")
		return true
	}

	platformName := info.platform
	modelName := info.model

	// Store current platform to detect if it changed
	currentPlatform := state.Config.CurrentPlatform

	// Update the current platform and model in config
	state.Config.CurrentPlatform = platformName
	state.Config.CurrentModel = modelName

	// Update chatManager with the new values
	chatManager.SetCurrentPlatform(platformName)
	chatManager.SetCurrentModel(modelName)

	// If platform changed, reinitialize the client
	if platformName != currentPlatform {
		// Clear CurrentBaseURL to ensure the new platform uses its correct base URL
		state.Config.CurrentBaseURL = ""
		err := platformManager.Initialize()
		if err != nil {
			terminal.PrintError(fmt.Sprintf("error initializing client: %v", err))
			// Restore previous state on error
			state.Config.CurrentPlatform = currentPlatform
			return true
		}
	}

	if !state.Config.MuteNotifications {
		terminal.PrintModelSwitch(modelName)
	}

	return true
}
