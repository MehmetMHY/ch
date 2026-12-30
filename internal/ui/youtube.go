package ui

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// youtubeCommandError preserves yt-dlp diagnostics instead of only an exit code.
func youtubeCommandError(err error, stderr string) error {
	detail := strings.TrimSpace(stderr)
	if detail == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, detail)
}

type subtitleTrack struct {
	language string
	auto     bool
}

// yt-dlp treats --sub-langs as a list of regular expressions. Only accept
// literal language codes that are also safe as filename components.
var englishCode = regexp.MustCompile(`(?i)^en([-_][a-z0-9]+)*$`)

func englishSubtitleTracks(metadata []byte) ([]subtitleTrack, error) {
	type formats map[string][]struct{ Ext string }
	var info struct {
		Manual formats `json:"subtitles"`
		Auto   formats `json:"automatic_captions"`
	}
	if err := json.Unmarshal(metadata, &info); err != nil {
		return nil, err
	}
	var tracks []subtitleTrack
	for i, group := range []formats{info.Manual, info.Auto} {
		for lang, choices := range group {
			if !englishCode.MatchString(lang) {
				continue
			}
			for _, choice := range choices {
				if choice.Ext == "srt" {
					tracks = append(tracks, subtitleTrack{lang, i == 1})
					break
				}
			}
		}
	}
	// Manual captions first. Generic automatic "en" can be a translation.
	rank := func(t subtitleTrack) int {
		switch {
		case !t.auto && t.language == "en":
			return 0
		case !t.auto:
			return 1
		case t.language == "en-orig":
			return 2
		case t.language == "en":
			return 3
		default:
			return 4
		}
	}
	slices.SortFunc(tracks, func(a, b subtitleTrack) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a.language, b.language)
	})
	return tracks, nil
}

var srtTiming = regexp.MustCompile(`^\d{2,}:\d\d:\d\d(,\d+)?\s+-->\s+\d{2,}:\d\d:\d\d(,\d+)?`)

// compactSRT strips yt-dlp's SRT chrome to cut token usage without altering the
// transcript text itself. Per cue it:
//
//  1. Drops cue indices outside timed text, preserving spoken numbers.
//  2. Drops the millisecond portion of each timestamp (everything after the comma)
//     and shortens " --> " to " - ".
//  3. Drops blank lines.
//  4. Passes every other line through verbatim, including ">>" speaker markers.
//
// The goal is robustness over cleverness: no merging, no guessing at sentence
// boundaries, no assumptions about ">>". Only pure waste is removed, so the
// output stays valid for auto-subs and manual subs alike.
func compactSRT(srt string) string {
	var out strings.Builder
	out.Grow(len(srt))
	var inCue, hasText bool

	for _, line := range strings.Split(srt, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			inCue = false
			continue
		}

		// Timestamp line: "00:00:00,160 --> 00:00:04,880"
		// -> "00:00:00 - 00:00:04" (drop millis, shorten arrow).
		if srtTiming.MatchString(line) {
			inCue = true
			out.WriteString(compactTimestampLine(line))
			out.WriteByte('\n')
			continue
		}

		// Any other line (subtitle text, ">>" speaker markers, etc.): verbatim.
		if inCue {
			hasText = true
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	if !hasText {
		return ""
	}
	return out.String()
}

// compactTimestampLine turns "00:00:00,160 --> 00:00:04,880" into
// "00:00:00 - 00:00:04". It drops the milliseconds from each side and replaces
// the " --> " separator with " - ".
func compactTimestampLine(line string) string {
	parts := strings.SplitN(line, "-->", 2)
	if len(parts) != 2 {
		return line
	}

	left := stripMillis(parts[0])
	right := stripMillis(parts[1])
	return left + " - " + right
}

// stripMillis trims surrounding whitespace and removes anything after a comma,
// turning " 00:00:00,160 " into "00:00:00". If there is no comma, the trimmed
// value is returned unchanged.
func stripMillis(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, ','); i >= 0 {
		return s[:i]
	}
	return s
}
