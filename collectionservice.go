package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/exporter"
)

// CollectionResponse is the desktop-facing result returned after a collection
// and its Markdown/JSON bundle have been written successfully.
type CollectionResponse struct {
	Result       *collector.CollectResult `json:"result"`
	OutputDir    string                  `json:"outputDir"`
	MarkdownPath string                  `json:"markdownPath"`
	JSONPath     string                  `json:"jsonPath"`
}

// CollectionService exposes the collection pipeline to the Wails frontend.
type CollectionService struct {
	collector *collector.Collector
}

// NewCollectionService creates the desktop collection service with default settings.
func NewCollectionService() *CollectionService {
	return newCollectionService(collector.Config{})
}

func newCollectionService(config collector.Config) *CollectionService {
	return &CollectionService{
		collector: collector.New(config),
	}
}

// GetDefaultOutputDir returns the default parent directory for collection bundles.
func (s *CollectionService) GetDefaultOutputDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, "Downloads", "WebCollector_Output"), nil
}

// Collect fetches a webpage, downloads its images/audio, and writes a portable
// index.md + result.json bundle. outputRoot may be empty to use the default folder.
func (s *CollectionService) Collect(pageURL, outputRoot string) (*CollectionResponse, error) {
	if s == nil || s.collector == nil {
		return nil, errors.New("collection service is not initialized")
	}
	pageURL = strings.TrimSpace(pageURL)
	if pageURL == "" {
		return nil, collector.ErrInvalidPageURL
	}

	outputRoot = strings.TrimSpace(outputRoot)
	if outputRoot == "" {
		var err error
		outputRoot, err = s.GetDefaultOutputDir()
		if err != nil {
			return nil, err
		}
	}
	outputRoot, err := filepath.Abs(filepath.Clean(outputRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve output root: %w", err)
	}
	if err := os.MkdirAll(outputRoot, 0o755); err != nil {
		return nil, fmt.Errorf("create output root: %w", err)
	}

	collectionDir, err := os.MkdirTemp(outputRoot, collectionFolderPrefix(pageURL)+"-*")
	if err != nil {
		return nil, fmt.Errorf("create collection directory: %w", err)
	}

	result, err := s.collector.Collect(context.Background(), collector.CollectRequest{
		URL:       pageURL,
		OutputDir: collectionDir,
	})
	if err != nil {
		_ = os.Remove(collectionDir)
		return nil, err
	}
	if err := exporter.SaveBundle(result); err != nil {
		return nil, fmt.Errorf("save collection bundle: %w", err)
	}

	return &CollectionResponse{
		Result:       result,
		OutputDir:    collectionDir,
		MarkdownPath: filepath.Join(collectionDir, "index.md"),
		JSONPath:     filepath.Join(collectionDir, "result.json"),
	}, nil
}

func collectionFolderPrefix(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return "webpage"
	}

	host := strings.ToLower(parsed.Hostname())
	var builder strings.Builder
	for _, r := range host {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '.':
			builder.WriteRune(r)
		default:
			builder.WriteByte('-')
		}
	}
	prefix := strings.Trim(builder.String(), ".-")
	if prefix == "" {
		return "webpage"
	}
	return prefix
}
