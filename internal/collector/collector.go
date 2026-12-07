package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Doupq/WebCollector/internal/fetcher"
	"github.com/Doupq/WebCollector/internal/parser"
)

const (
	defaultPageTimeout = 30 * time.Second
	defaultMaxPageSize = 10 << 20 // 10 MiB
	defaultUserAgent   = "WebCollector/1.0"
)

var (
	ErrInvalidPageURL = errors.New("invalid page URL")
	ErrPageTooLarge   = errors.New("page exceeds maximum response size")
)

// ProgressEvent describes a collection pipeline milestone or resource result.
type ProgressEvent struct {
	Stage          string
	Message        string
	ResourceType   string
	ResourceURL    string
	ResourceStatus string
	Total          int
	Completed      int
	Succeeded      int
	Failed         int
	Canceled       int
	Skipped        int
}

// ProgressFunc receives collection progress snapshots.
type ProgressFunc func(ProgressEvent)

// Config controls page fetching and resource downloading.
type Config struct {
	PageTimeout  time.Duration
	MaxPageBytes int64
	UserAgent    string
	Download     fetcher.Config
	Batch        fetcher.BatchConfig
}

// CollectRequest describes one webpage collection task.
type CollectRequest struct {
	URL       string `json:"url"`
	OutputDir string `json:"outputDir"`
}

// CollectResult contains parsed page data and the outcomes of resource downloads.
type CollectResult struct {
	SourceURL  string               `json:"sourceUrl"`
	PageURL    string               `json:"pageUrl"`
	OutputDir  string               `json:"outputDir"`
	ImageDir   string               `json:"imageDir"`
	AudioDir   string               `json:"audioDir"`
	Page       *parser.PageData     `json:"page"`
	Downloads  *fetcher.BatchResult `json:"downloads"`
	StartedAt  time.Time            `json:"startedAt"`
	FinishedAt time.Time            `json:"finishedAt"`
}

// PageHTTPError reports a non-success response while fetching the webpage.
type PageHTTPError struct {
	StatusCode int
	Status     string
}

func (e *PageHTTPError) Error() string {
	return fmt.Sprintf("unexpected page HTTP status: %s", e.Status)
}

// Collector fetches webpages, parses their content, and downloads discovered images and audio.
type Collector struct {
	client       *http.Client
	maxPageBytes int64
	userAgent    string
	batch        *fetcher.BatchDownloader
}

// New creates a collector with safe defaults for page fetching and resource downloads.
func New(config Config) *Collector {
	pageTimeout := config.PageTimeout
	if pageTimeout <= 0 {
		pageTimeout = defaultPageTimeout
	}
	maxPageBytes := config.MaxPageBytes
	if maxPageBytes <= 0 {
		maxPageBytes = defaultMaxPageSize
	}
	userAgent := strings.TrimSpace(config.UserAgent)
	if userAgent == "" {
		userAgent = defaultUserAgent
	}

	downloadConfig := config.Download
	if strings.TrimSpace(downloadConfig.UserAgent) == "" {
		downloadConfig.UserAgent = userAgent
	}

	return &Collector{
		client:       &http.Client{Timeout: pageTimeout},
		maxPageBytes: maxPageBytes,
		userAgent:    userAgent,
		batch:        fetcher.NewBatchDownloader(fetcher.New(downloadConfig), config.Batch),
	}
}

// Collect fetches and parses a webpage, then downloads its discovered images and audio.
func (c *Collector) Collect(ctx context.Context, request CollectRequest) (*CollectResult, error) {
	return c.CollectWithProgress(ctx, request, nil)
}

// CollectWithProgress performs collection and reports stage/resource progress.
func (c *Collector) CollectWithProgress(ctx context.Context, request CollectRequest, onProgress ProgressFunc) (*CollectResult, error) {
	if c == nil || c.client == nil || c.batch == nil {
		return nil, errors.New("collector is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	emit := func(event ProgressEvent) {
		if onProgress != nil {
			onProgress(event)
		}
	}

	pageURL, err := validatePageURL(request.URL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(request.OutputDir) == "" {
		return nil, errors.New("output directory is empty")
	}

	outputDir, err := filepath.Abs(filepath.Clean(request.OutputDir))
	if err != nil {
		return nil, fmt.Errorf("resolve output directory: %w", err)
	}
	imageDir := filepath.Join(outputDir, "images")
	audioDir := filepath.Join(outputDir, "audio")

	startedAt := time.Now()
	emit(ProgressEvent{Stage: "page_fetch", Message: "正在获取网页"})
	html, finalURL, err := c.fetchPage(ctx, pageURL)
	if err != nil {
		emit(ProgressEvent{Stage: "page_fetch", Message: "网页获取失败", Failed: 1})
		return nil, err
	}
	emit(ProgressEvent{Stage: "page_fetch", Message: "网页获取完成", Completed: 1, Total: 1, Succeeded: 1})

	emit(ProgressEvent{Stage: "page_parse", Message: "正在解析网页"})
	page, err := parser.ParseHTML(html, finalURL)
	if err != nil {
		emit(ProgressEvent{Stage: "page_parse", Message: "网页解析失败", Failed: 1})
		return nil, fmt.Errorf("parse webpage: %w", err)
	}
	emit(ProgressEvent{Stage: "page_parse", Message: "网页解析完成", Completed: 1, Total: 1, Succeeded: 1})

	for _, dir := range []string{outputDir, imageDir, audioDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create collection directory %q: %w", dir, err)
		}
	}

	resources := make([]fetcher.Resource, 0, len(page.Images)+len(page.Audios))
	for _, resourceURL := range page.Images {
		resources = append(resources, fetcher.Resource{URL: resourceURL, Type: fetcher.ResourceImage})
	}
	for _, resourceURL := range page.Audios {
		resources = append(resources, fetcher.Resource{URL: resourceURL, Type: fetcher.ResourceAudio})
	}

	emit(ProgressEvent{Stage: "resource_download", Message: "开始下载图片和音频", Total: len(resources)})
	downloads := c.batch.DownloadWithProgress(ctx, resources, imageDir, audioDir, func(progress fetcher.BatchProgress) {
		emit(ProgressEvent{
			Stage:          "resource_download",
			Message:        "资源下载进度更新",
			ResourceType:   string(progress.Item.Resource.Type),
			ResourceURL:    progress.Item.Resource.URL,
			ResourceStatus: string(progress.Item.Status),
			Total:          progress.Total,
			Completed:      progress.Completed,
			Succeeded:      progress.Succeeded,
			Failed:         progress.Failed,
			Canceled:       progress.Canceled,
			Skipped:        progress.Skipped,
		})
	})
	finishedAt := time.Now()
	emit(ProgressEvent{
		Stage:     "resource_download",
		Message:   "资源下载处理完成",
		Total:     downloads.Total,
		Completed: downloads.Succeeded + downloads.Failed + downloads.Canceled + downloads.Skipped,
		Succeeded: downloads.Succeeded,
		Failed:    downloads.Failed,
		Canceled:  downloads.Canceled,
		Skipped:   downloads.Skipped,
	})

	return &CollectResult{
		SourceURL:  pageURL,
		PageURL:    finalURL,
		OutputDir:  outputDir,
		ImageDir:   imageDir,
		AudioDir:   audioDir,
		Page:       page,
		Downloads:  downloads,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
	}, nil
}

func (c *Collector) fetchPage(ctx context.Context, rawURL string) (string, string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", fmt.Errorf("create page request: %w", err)
	}
	request.Header.Set("User-Agent", c.userAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml")

	response, err := c.client.Do(request)
	if err != nil {
		return "", "", fmt.Errorf("request webpage: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return "", "", &PageHTTPError{StatusCode: response.StatusCode, Status: response.Status}
	}
	if response.ContentLength > c.maxPageBytes {
		return "", "", fmt.Errorf("%w: limit is %d bytes", ErrPageTooLarge, c.maxPageBytes)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, c.maxPageBytes+1))
	if err != nil {
		return "", "", fmt.Errorf("read webpage: %w", err)
	}
	if int64(len(body)) > c.maxPageBytes {
		return "", "", fmt.Errorf("%w: limit is %d bytes", ErrPageTooLarge, c.maxPageBytes)
	}

	finalURL := rawURL
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	return string(body), finalURL, nil
}

func validatePageURL(rawURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPageURL, rawURL)
	}
	return parsed.String(), nil
}
