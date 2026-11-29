package ui

import (
	"strings"
	"testing"

	"github.com/MehmetMHY/ch/internal/config"
	"github.com/MehmetMHY/ch/pkg/types"
)

func TestFullSlashCommandAliases(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := config.DefaultConfig()
	const argument = `  /tmp/My File.txt "https://example.com/a/b?q=!x"`
	for _, tc := range []struct {
		alias, key string
		arguments  bool
	}{
		{"/quit", "!q", false},
		{"/help", "!h", false},
		{"/clear", "!c", false},
		{"/model", "!m", true},
		{"/platform", "!p", true},
		{"/models", "!o", false},
		{"/reasoning", "!r", true},
		{"/images", "!i", true},
		{"/load", "!l", true},
		{"/codedump", "!d", false},
		{"/editor", "!t", true},
		{"/export", "!e", true},
		{"/backtrack", "!b", false},
		{"/history", "!a", true},
		{"/scrape", "!s", true},
		{"/search", "!w", true},
		{"/copy", "!y", false},
		{"/compress", "!z", false},
		{"/shell", "!x", true},
	} {
		t.Run(tc.alias, func(t *testing.T) {
			if got := ResolveCommandAlias(tc.alias, cfg); got != tc.key {
				t.Fatalf("got %q, want %q", got, tc.key)
			}
			want := tc.alias + argument
			if tc.arguments {
				want = tc.key + argument
			}
			if got := ResolveCommandAlias(tc.alias+argument, cfg); got != want {
				t.Fatalf("argument form got %q, want %q", got, want)
			}
			bang := "!" + tc.alias[1:]
			for _, input := range []string{bang, bang + argument, tc.alias + "/path", tc.alias + "ish", tc.alias + "\tvalue", tc.alias + "\nvalue", "please use " + tc.alias} {
				if got := ResolveCommandAlias(input, cfg); got != input {
					t.Errorf("bang syntax or ordinary text changed: %q -> %q", input, got)
				}
			}
			terminal := NewTerminal(cfg)
			keys := terminal.commandHelpKeys(tc.key)
			if !strings.Contains(keys, tc.alias) {
				t.Fatalf("help missing full alias: %q", keys)
			}
			selection := keys + " - description"
			selected := terminal.processHelpSelection(selection, []string{selection})
			if got := ResolveCommandAlias(selected, cfg); got != tc.key {
				t.Fatalf("help selection %q resolved to %q, want %q", selected, got, tc.key)
			}
		})
	}
}

func TestFullSlashCommandAliasCustomBindings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, tc := range []struct {
		name      string
		configure func(*types.Config)
		input     string
		want      string
	}{
		{"renamed model", func(c *types.Config) { c.ModelSwitch = "!choose" }, "/model vendor/model", "!choose vendor/model"},
		{"no new bang alias for renamed model", func(c *types.Config) { c.ModelSwitch = "!choose" }, "!model", "!model"},
		{"disabled model", func(c *types.Config) { c.ModelSwitch = "" }, "/model", "/model"},
		{"disabled shell", func(c *types.Config) { c.ShellRecord = "" }, "/shell printf test", "/shell printf test"},
		{"explicit full alias collision", func(c *types.Config) { c.ClearHistory = "/model" }, "/model", "/model"},
		{"explicit full alias reserves invalid arguments", func(c *types.Config) { c.ClearHistory = "/model" }, "/model anything", "/model anything"},
		{"custom prefix alias wins", func(c *types.Config) { c.ClearHistory = "!model" }, "/model", "!model"},
		{"custom prefix alias reserves invalid arguments", func(c *types.Config) { c.ClearHistory = "!model" }, "/model anything", "/model anything"},
		{"quick copy wins", func(c *types.Config) { c.QuickCopyLatest = "!model" }, "/model", "!model"},
		{"silent shell wins", func(c *types.Config) { c.ShellRecordSilent = "!model" }, "/model printf test", "!model printf test"},
		{"shell shortcut wins", func(c *types.Config) { c.ShellOption = "/model" }, "/model printf test", "/model printf test"},
		{"multiline wins", func(c *types.Config) { c.MultiLine = "/model" }, "/model", "/model"},
		{"existing reverse bang alias", func(c *types.Config) { c.ModelSwitch = "/model" }, "!model test", "/model test"},
		{"full alias to custom slash binding", func(c *types.Config) { c.ModelSwitch = "/choose" }, "/model test", "/choose test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.DefaultConfig()
			tc.configure(cfg)
			if got := ResolveCommandAlias(tc.input, cfg); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
