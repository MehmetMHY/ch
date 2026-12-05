package ui

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// SaveScrape writes scraped content to a generated text file in the current
// directory. Existing files are preserved by adding a numeric suffix.
func (t *Terminal) SaveScrape(sourceURL, content string) (string, error) {
	baseName := scrapeOutputBaseName(t.cleanURL(sourceURL))
	for suffix := 1; ; suffix++ {
		filename := baseName + ".txt"
		if suffix > 1 {
			filename = fmt.Sprintf("%s_%d.txt", baseName, suffix)
		}
		fullPath, err := filepath.Abs(filename)
		if err != nil {
			return "", fmt.Errorf("resolve scrape file path: %w", err)
		}

		file, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("create scrape file: %w", err)
		}

		if _, err := file.WriteString(content); err != nil {
			file.Close()
			os.Remove(fullPath)
			return "", fmt.Errorf("write scrape file: %w", err)
		}
		if err := file.Close(); err != nil {
			os.Remove(fullPath)
			return "", fmt.Errorf("close scrape file: %w", err)
		}
		return fullPath, nil
	}
}

func scrapeOutputBaseName(sourceURL string) string {
	parsed, err := url.Parse(sourceURL)
	if err == nil {
		if videoID := youtubeVideoID(parsed); videoID != "" {
			return "ch_yt_" + videoID
		}
	}

	host := "url"
	if err == nil && parsed.Hostname() != "" {
		host = strings.ToLower(parsed.Hostname())
		host = strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				return r
			}
			return '_'
		}, host)
	}
	hash := sha256.Sum256([]byte(sourceURL))
	return fmt.Sprintf("ch_scrape_%s_%x", host, hash[:4])
}

func youtubeVideoID(parsed *url.URL) string {
	host := strings.ToLower(parsed.Hostname())
	if !isYouTubeHost(host) {
		return ""
	}

	var candidate string
	if host == "youtu.be" {
		candidate = strings.Trim(parsed.Path, "/")
		if slash := strings.IndexByte(candidate, '/'); slash >= 0 {
			candidate = candidate[:slash]
		}
	} else if id := parsed.Query().Get("v"); id != "" {
		candidate = id
	} else {
		parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
		for i := 0; i+1 < len(parts); i++ {
			switch parts[i] {
			case "shorts", "embed", "live", "v":
				candidate = parts[i+1]
			}
			if candidate != "" {
				break
			}
		}
	}

	if len(candidate) != 11 {
		return ""
	}
	for _, r := range candidate {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-') {
			return ""
		}
	}
	return candidate
}

func isYouTubeHost(host string) bool {
	for _, domain := range []string{"youtube.com", "youtube-nocookie.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return host == "youtu.be" || strings.HasSuffix(host, ".youtu.be")
}
