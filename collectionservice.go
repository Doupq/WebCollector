package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/exporter"
	"github.com/Doupq/WebCollector/internal/fetcher"
	"github.com/Doupq/WebCollector/internal/publish"
)

// CollectionPage is the frontend-friendly subset of parsed webpage data.
type CollectionPage struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Text        string   `json:"text"`
	Links       []string `json:"links"`
	Images      []string `json:"images"`
	Audios      []string `json:"audios"`
}

// CollectionDownloadSummary contains aggregate resource download counts.
type CollectionDownloadSummary struct {
	Total     int                      `json:"total"`
	Succeeded int                      `json:"succeeded"`
	Failed    int                      `json:"failed"`
	Canceled  int                      `json:"canceled"`
	Skipped   int                      `json:"skipped"`
	Items     []CollectionDownloadItem `json:"items"`
}

// CollectionDownloadItem preserves each resource outcome in task history so
// the frontend can reconstruct media status after restarting the application.
type CollectionDownloadItem struct {
	Resource fetcher.Resource     `json:"resource"`
	Status   fetcher.BatchStatus `json:"status"`
}

// CollectionResponse is the desktop-facing result returned after a collection
// and its Markdown/JSON bundle have been written successfully.
type CollectionResponse struct {
	Page            CollectionPage            `json:"page"`
	PageDiagnostics collector.PageDiagnostics `json:"pageDiagnostics"`
	Downloads       CollectionDownloadSummary `json:"downloads"`
	OutputDir       string                    `json:"outputDir"`
	MarkdownPath    string                    `json:"markdownPath"`
	JSONPath        string                    `json:"jsonPath"`
}

// CollectionService exposes the collection pipeline to the Wails frontend.
type CollectionService struct {
	collector       *collector.Collector
	saveBundle      func(*collector.CollectResult) error
	tasksMu         sync.RWMutex
	tasks           map[string]*collectionTask
	historyPath     string
	progressMu      sync.RWMutex
	progressEmitter func(CollectionProgressEvent)
}

// NewCollectionService creates the desktop collection service with default settings.
func NewCollectionService() *CollectionService {
	service := newCollectionService(collector.Config{})
	if outputRoot, err := service.GetDefaultOutputDir(); err == nil {
		if err := cleanupStaleStagingDirectories(outputRoot, time.Now(), collectionStagingMaxAge); err != nil {
			log.Printf("WebCollector: clean stale staging directories: %v", err)
		}
	}
	return service
}

var errStagingCleanupFailed = errors.New("collection staging cleanup failed")

const (
	collectionTempDirectoryName = ".webcollector-temp"
	collectionStagingMaxAge     = 24 * time.Hour
)

func newCollectionService(config collector.Config) *CollectionService {
	service := &CollectionService{
		collector:   collector.New(config),
		saveBundle:  exporter.SaveBundle,
		tasks:       make(map[string]*collectionTask),
		historyPath: defaultCollectionHistoryPath(),
	}
	service.loadTaskHistory()
	return service
}

// GetDefaultOutputDir returns the default parent directory for collection bundles.
func (s *CollectionService) GetDefaultOutputDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, "Downloads", "WebCollector_Output"), nil
}

// OpenPath opens an existing local file or directory with the operating system's
// default application.
func (s *CollectionService) OpenPath(path string) error {
	if s == nil {
		return errors.New("collection service is not initialized")
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return errors.New("path is empty")
	}
	absolutePath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}
	if _, err := os.Stat(absolutePath); err != nil {
		return fmt.Errorf("path is not available: %w", err)
	}

	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("explorer.exe", absolutePath)
	case "darwin":
		command = exec.Command("open", absolutePath)
	default:
		command = exec.Command("xdg-open", absolutePath)
	}
	if err := command.Start(); err != nil {
		return fmt.Errorf("open path: %w", err)
	}
	return nil
}

// Collect fetches a webpage, downloads its images/audio, and writes a portable
// index.md + result.json bundle. outputRoot may be empty to use the default folder.
func (s *CollectionService) Collect(pageURL, outputRoot string) (*CollectionResponse, error) {
	return s.collectContext(context.Background(), pageURL, outputRoot)
}

// collectContext is the context-aware implementation shared by synchronous and
// asynchronous collection entry points.
func (s *CollectionService) collectContext(ctx context.Context, pageURL, outputRoot string) (*CollectionResponse, error) {
	if s == nil || s.collector == nil {
		return nil, errors.New("collection service is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	pageURL = strings.TrimSpace(pageURL)
	if pageURL == "" {
		return nil, collector.ErrInvalidPageURL
	}
	if err := ctx.Err(); err != nil {
		return nil, err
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if err := cleanupStaleStagingDirectories(outputRoot, time.Now(), collectionStagingMaxAge); err != nil {
		return nil, fmt.Errorf("clean stale collection staging directories: %w", err)
	}
	stagingRoot := filepath.Join(outputRoot, collectionTempDirectoryName)
	if err := os.MkdirAll(stagingRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create collection temporary directory: %w", err)
	}
	stagingDir, err := os.MkdirTemp(stagingRoot, "collection-"+collectionFolderPrefix(pageURL)+"-*.partial")
	if err != nil {
		return nil, fmt.Errorf("create collection staging directory: %w", err)
	}
	cleanup := func() error { return os.RemoveAll(stagingDir) }
	failAndCleanup := func(cause error) error {
		if cleanupErr := cleanup(); cleanupErr != nil {
			return fmt.Errorf("%w: %w; cleanup partial output %q: %v", errStagingCleanupFailed, cause, stagingDir, cleanupErr)
		}
		return cause
	}

	result, err := s.collector.CollectWithProgress(ctx, collector.CollectRequest{
		URL:       pageURL,
		OutputDir: stagingDir,
	}, func(progress collector.ProgressEvent) {
		// Refresh the staging directory heartbeat so another application
		// instance's age-based startup cleanup cannot mistake active work for
		// an abandoned .partial directory.
		now := time.Now()
		if touchErr := os.Chtimes(stagingDir, now, now); touchErr != nil {
			log.Printf("WebCollector: refresh staging heartbeat %q: %v", stagingDir, touchErr)
		}
		s.emitProgress(ctx, pageURL, progress)
	})
	if err != nil {
		return nil, failAndCleanup(err)
	}
	if err := ctx.Err(); err != nil {
		return nil, failAndCleanup(err)
	}
	if err := s.saveBundle(result); err != nil {
		return nil, failAndCleanup(fmt.Errorf("save collection bundle: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return nil, failAndCleanup(err)
	}

	// Publish with an atomic no-replace rename. This avoids the check-then-rename
	// race and preserves any destination created concurrently by another process.
	collectionName := strings.TrimSuffix(filepath.Base(stagingDir), ".partial")
	collectionName = strings.TrimPrefix(collectionName, "collection-")
	collectionDir := filepath.Join(outputRoot, collectionName)
	if err := publish.Directory(stagingDir, collectionDir); err != nil {
		return nil, failAndCleanup(fmt.Errorf("publish collection directory: %w", err))
	}

	response := &CollectionResponse{
		Page: CollectionPage{
			URL:         result.Page.URL,
			Title:       result.Page.Title,
			Description: result.Page.Description,
			Text:        result.Page.Text,
			Links:       result.Page.Links,
			Images:      result.Page.Images,
			Audios:      result.Page.Audios,
		},
		PageDiagnostics: result.PageDiagnostics,
		OutputDir:       collectionDir,
		MarkdownPath:    filepath.Join(collectionDir, "index.md"),
		JSONPath:        filepath.Join(collectionDir, "result.json"),
	}
	if result.Downloads != nil {
		response.Downloads = CollectionDownloadSummary{
			Total:     result.Downloads.Total,
			Succeeded: result.Downloads.Succeeded,
			Failed:    result.Downloads.Failed,
			Canceled:  result.Downloads.Canceled,
			Skipped:   result.Downloads.Skipped,
			Items:     make([]CollectionDownloadItem, 0, len(result.Downloads.Items)),
		}
		for _, item := range result.Downloads.Items {
			response.Downloads.Items = append(response.Downloads.Items, CollectionDownloadItem{
				Resource: item.Resource,
				Status:   item.Status,
			})
		}
	}
	return response, nil
}

// cleanupStaleStagingDirectories removes only old, real directories created by
// WebCollector under the dedicated temporary directory. Recent directories are
// retained because another application instance may still be using them.
func cleanupStaleStagingDirectories(outputRoot string, now time.Time, maxAge time.Duration) error {
	if strings.TrimSpace(outputRoot) == "" {
		return errors.New("output root is empty")
	}
	if maxAge <= 0 {
		return errors.New("staging cleanup age must be positive")
	}
	stagingRoot := filepath.Join(outputRoot, collectionTempDirectoryName)
	rootInfo, err := os.Lstat(stagingRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect collection temporary directory: %w", err)
	}
	if !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("collection temporary path is not a real directory: %q", stagingRoot)
	}
	entries, err := os.ReadDir(stagingRoot)
	if err != nil {
		return fmt.Errorf("read collection temporary directory: %w", err)
	}
	cutoff := now.Add(-maxAge)
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "collection-") || !strings.HasSuffix(name, ".partial") {
			continue
		}
		path := filepath.Join(stagingRoot, name)
		info, err := os.Lstat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("inspect stale staging directory %q: %w", path, err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("remove stale staging directory %q: %w", path, err)
		}
	}
	return nil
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
	// Keep the generated directory component comfortably below Windows limits.
	const maxPrefixBytes = 80
	if len(prefix) > maxPrefixBytes {
		prefix = strings.TrimRight(prefix[:maxPrefixBytes], ".-")
	}
	if prefix == "" {
		return "webpage"
	}
	return prefix
}
