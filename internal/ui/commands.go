package ui

import (
	"strings"

	"github.com/MehmetMHY/ch/pkg/types"
)

type commandBinding struct {
	key, fullAlias string
	arguments      bool
}

// commandBindings is shared by alias resolution and help so they agree on names.
func commandBindings(cfg *types.Config) []commandBinding {
	return []commandBinding{
		{cfg.ExitKey, "/quit", false},
		{cfg.HelpKey, "/help", false},
		{cfg.ClearHistory, "/clear", false},
		{cfg.ModelSwitch, "/model", true},
		{cfg.PlatformSwitch, "/platform", true},
		{cfg.AllModels, "/models", false},
		{cfg.ReasoningEffortSwitch, "/reasoning", true},
		{cfg.ImageControl, "/images", true},
		{cfg.LoadFiles, "/load", true},
		{cfg.CodeDump, "/codedump", false},
		{cfg.ShellRecordSilent, "", true},
		{cfg.ShellRecord, "/shell", true},
		{cfg.EditorInput, "/editor", true},
		{cfg.ExportChat, "/export", true},
		{cfg.Backtrack, "/backtrack", false},
		{cfg.AnswerSearch, "/history", true},
		{cfg.ScrapeURL, "/scrape", true},
		{cfg.WebSearch, "/search", true},
		{cfg.CopyToClipboard, "/copy", false},
		{cfg.QuickCopyLatest, "", false},
		{cfg.CompressHistory, "/compress", false},
	}
}

// ResolveCommandAlias rewrites valid named-command aliases to configured keys.
// Unknown slash input must never reach the bang-prefixed shell fallback.
func ResolveCommandAlias(input string, cfg *types.Config) string {
	if len(input) < 2 || (input[0] != '!' && input[0] != '/') {
		return input
	}

	bindings := commandBindings(cfg)
	// Configured spellings take precedence, even with invalid argument forms.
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

	// Preserve existing prefix aliases, including custom command names.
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
		if input[0] == '/' && strings.HasPrefix(input, alias+" ") {
			// A custom alias also reserves its invalid argument forms.
			return input
		}
	}

	// Full names are slash-only. Do not introduce any new bang aliases.
	if input[0] == '/' {
		for _, binding := range bindings {
			alias := binding.fullAlias
			if binding.key != "" && alias != "" && (input == alias || (binding.arguments && strings.HasPrefix(input, alias+" "))) {
				return binding.key + input[len(alias):]
			}
		}
	}
	return input
}

func (t *Terminal) commandHelpKeys(key string) string {
	primary := t.primaryCommandKey(key)
	for _, binding := range commandBindings(t.config) {
		alias := binding.fullAlias
		if key != "" && binding.key == key && alias != "" && alias != primary && ResolveCommandAlias(alias, t.config) == key {
			return primary + ", " + alias
		}
	}
	return primary
}
