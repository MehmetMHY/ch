package ui

import (
	"strings"
	"testing"

	"github.com/MehmetMHY/ch/pkg/types"
)

func TestProcessHelpSelection(t *testing.T) {
	terminal := NewTerminal(&types.Config{})
	for _, tc := range []struct{ selected, want string }{
		{"!m - switch models", "!m"},
		{"/m - switch models", "/m"},
		{"/model - switch models", "/model"},
		{"/m, /model - switch models", "/m"},
		{"/r, /reasoning [effort] - set reasoning effort", "/r"},
		{"!x, /shell - record shell session", "!x"},
		{"/m,, /model - switch models", "/m,"},
		{"!!quiet, - shell session (not recorded)", "!!quiet,"},
		{"/reason [effort] - set reasoning effort", "/reason"},
		{"/r [effort] - set reasoning effort", "/r"},
		{"!x - record shell session", "!x"},
		{"!!x - shell session (not recorded)", "!!x"},
		{"cc - quick copy latest response", "cc"},
		{"/state - show current state", "/state"},
		{">state - show current state", ">state"},
		{">all - show all help options", ""},
		{"ctrl+c - clear prompt input", ""},
		{"ctrl+d - exit completely", ""},
		{"\\ - multi-line input mode", ""},
		{"", ""},
	} {
		t.Run(tc.selected, func(t *testing.T) {
			if got := terminal.processHelpSelection(tc.selected, []string{tc.selected}); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSlashPrimaryCommandHelp(t *testing.T) {
	for _, tc := range []struct {
		name string
		cfg  types.Config
		want string
	}{
		{"state is slash-only", types.Config{}, "/state - show current state"},
		{"default model", types.Config{ModelSwitch: "!m"}, "/m, /model - switch models"},
		{"renamed model with full alias", types.Config{ModelSwitch: "!choose"}, "/choose, /model - switch models"},
		{"renamed model", types.Config{ModelSwitch: "!model"}, "/model - switch models"},
		{"slash binding", types.Config{ModelSwitch: "/model"}, "/model - switch models"},
		{"collision", types.Config{ModelSwitch: "!m", ClearHistory: "/m"}, "!m, /model - switch models"},
		{"shell collision", types.Config{ModelSwitch: "!m", ShellOption: "/m"}, "!m, /model - switch models"},
		{"multiline collision", types.Config{ModelSwitch: "!m", MultiLine: "/m"}, "!m, /model - switch models"},
		{"full name collision", types.Config{ModelSwitch: "!m", ClearHistory: "/model"}, "/m - switch models"},
		{"derived full name collision", types.Config{ModelSwitch: "!m", ClearHistory: "!model"}, "/m - switch models"},
		{"full name shell collision", types.Config{ModelSwitch: "!m", ShellOption: "/model"}, "/m - switch models"},
		{"full name multiline collision", types.Config{ModelSwitch: "!m", MultiLine: "/model"}, "/m - switch models"},
		{"arguments", types.Config{ReasoningEffortSwitch: "!r"}, "/r, /reasoning [effort] - set reasoning effort"},
		{"shell", types.Config{ShellRecord: "!x"}, "!x, /shell - record shell session"},
		{"custom shell", types.Config{ShellRecord: "!shell"}, "!shell, /shell - record shell session"},
		{"silent shell", types.Config{ShellRecordSilent: "!!x"}, "!!x - shell session (not recorded)"},
		{"quick copy", types.Config{QuickCopyLatest: "cc"}, "cc - quick copy latest response"},
		{"multiline", types.Config{MultiLine: "\\"}, "\\ - multi-line input mode"},
		{"custom multiline", types.Config{MultiLine: "!lines"}, "!lines - multi-line input mode"},
		{"multiword binding", types.Config{ModelSwitch: "!pick model"}, "!pick model, /model - switch models"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			options := NewTerminal(&tc.cfg).getCommandList()
			for _, option := range options {
				if strings.Contains(option, "(/") || strings.Contains(option, "(!") {
					t.Fatalf("help still displays parenthesized aliases: %q", option)
				}
			}
			for _, option := range options {
				if option == tc.want {
					return
				}
			}
			t.Fatalf("help missing %q:\n%s", tc.want, strings.Join(options, "\n"))
		})
	}
}
