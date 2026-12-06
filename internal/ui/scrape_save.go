package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// SaveScrape writes scraped content to a generated text file in the current
// directory. Existing files are preserved by adding a numeric suffix.
func (t *Terminal) SaveScrape(id, content string) (string, error) {
	if len(id) != 8 {
		return "", fmt.Errorf("invalid scrape filename ID")
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return "", fmt.Errorf("invalid scrape filename ID")
		}
	}

	baseName := "ch_scrape_" + id
	for suffix := 0; ; suffix++ {
		filename := baseName + ".txt"
		if suffix > 0 {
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
