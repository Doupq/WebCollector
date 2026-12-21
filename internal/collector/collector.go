package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Doupq/WebCollector/internal/fetcher"
	"github.com/Doupq/WebCollector/internal/netguard"
	"github.com/Doupq/WebCollector/internal/parser"
)

const (
	defaultPageTimeout = 30 * time.Second
	defaultMaxPageSize = 10 << 20 // 10 MiB
	defaultUserAgent   = "WebCollector/1.0"
)

var (
	ErrInvalidPageURL    = errors.New("invalid page URL")
	ErrPageTooLarge      = errors.New("page exceeds maximum response size")
	ErrTooManyRedirects  = errors.New("page exceeded the redirect limit")
	ErrUnsafeOutputPath  = errors.New("resource directory resolves outside the collection directory")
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
	// HTTPClient overrides the public-network-only page client. Callers
	// supplying a custom client are responsible for equivalent SSRF protection.
	HTTPClient *http.Client
}

// CollectRequest describes one webpage collection task.
type CollectRequest struct {
	URL       string `json:"url"`
	OutputDir string `json:"outputDir"`
}

// PageDiagnostics records the webpage request and parsing outcome.
type PageDiagnostics struct {
	URL            string `json:"url"`
	FinalURL       string `json:"finalUrl,omitempty"`
	Stage          string `json:"stage"`
	HTTPStatusCode int    `json:"httpStatusCode,omitempty"`
	ContentType    string `json:"contentType,omitempty"`
	SizeBytes      int64  `json:"sizeBytes,omitempty"`
	DurationMs      int64  `json:"durationMs"`
	ParseDurationMs int64  `json:"parseDurationMs"`
	RedirectCount    int    `json:"redirectCount,omitempty"`
	Error           string `json:"error,omitempty"`
	ErrorKind       string `json:"errorKind,omitempty"`
}

// PageCollectionError carries structured diagnostics when page fetching or parsing fails.
type PageCollectionError struct {
	Diagnostics PageDiagnostics
	Err         error
}

func (e *PageCollectionError) Error() string { return e.Err.Error() }
func (e *PageCollectionError) Unwrap() error { return e.Err }

// CollectResult contains parsed page data and the outcomes of resource downloads.
type CollectResult struct {
	SourceURL  string               `json:"sourceUrl"`
	PageURL    string               `json:"pageUrl"`
	OutputDir  string               `json:"outputDir"`
	ImageDir   string               `json:"imageDir"`
	AudioDir   string               `json:"audioDir"`
	Page            *parser.PageData     `json:"page"`
	PageDiagnostics PageDiagnostics      `json:"pageDiagnostics"`
	Downloads  *fetcher.BatchResult `json:"downloads"`
	StartedAt  time.Time            `json:"startedAt"`
	FinishedAt time.Time            `json:"finishedAt"`
	Quality    QualityReport         `json:"quality"`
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
	secure       bool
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

	pageClient := config.HTTPClient
	secure := pageClient == nil
	if pageClient == nil {
		pageClient = netguard.NewHTTPClient(pageTimeout)
	}
	return &Collector{
		client:       pageClient,
		maxPageBytes: maxPageBytes,
		userAgent:    userAgent,
		batch:        fetcher.NewBatchDownloader(fetcher.New(downloadConfig), config.Batch),
		secure:       secure,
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
	if err == nil && c.secure {
		err = fmt.Errorf("%w: %w", ErrInvalidPageURL, netguard.ValidateURL(ctx, pageURL))
	}
	if err != nil {
		return nil, &PageCollectionError{
			Diagnostics: PageDiagnostics{
				URL: request.URL, Stage: "validation", Error: err.Error(), ErrorKind: "invalid_url",
			},
			Err: err,
		}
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
	html, finalURL, pageDiagnostics, err := c.fetchPage(ctx, pageURL)
	if err != nil {
		emit(ProgressEvent{Stage: "page_fetch", Message: "网页获取失败", Failed: 1})
		return nil, &PageCollectionError{Diagnostics: *pageDiagnostics, Err: err}
	}
	emit(ProgressEvent{Stage: "page_fetch", Message: "网页获取完成", Completed: 1, Total: 1, Succeeded: 1})

	emit(ProgressEvent{Stage: "page_parse", Message: "正在解析网页"})
	parseStartedAt := time.Now()
	page, err := parser.ParseHTML(html, finalURL)
	pageDiagnostics.ParseDurationMs = time.Since(parseStartedAt).Milliseconds()
	if err != nil {
		emit(ProgressEvent{Stage: "page_parse", Message: "网页解析失败", Failed: 1})
		pageDiagnostics.Stage = "page_parse"
		pageDiagnostics.Error = err.Error()
		pageDiagnostics.ErrorKind = "parse_error"
		return nil, &PageCollectionError{Diagnostics: *pageDiagnostics, Err: fmt.Errorf("parse webpage: %w", err)}
	}
	pageDiagnostics.Stage = "completed"
	emit(ProgressEvent{Stage: "page_parse", Message: "网页解析完成", Completed: 1, Total: 1, Succeeded: 1})

	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("create collection directory %q: %w", outputDir, err)
	}
	for _, dir := range []string{imageDir, audioDir} {
		if _, err := os.Lstat(dir); err == nil {
			// Validate existing links before creating anything through them.
			if err := ensureDirectoryWithinRoot(outputDir, dir); err != nil {
				return nil, fmt.Errorf("validate resource directory %q: %w", dir, err)
			}
		} else if errors.Is(err, os.ErrNotExist) {
			// The parent exists, so a single mkdir avoids following a link inserted
			// between a prior existence check and recursive directory creation.
			if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, fmt.Errorf("create collection directory %q: %w", dir, err)
			}
			if err := ensureDirectoryWithinRoot(outputDir, dir); err != nil {
				return nil, fmt.Errorf("validate resource directory %q: %w", dir, err)
			}
		} else {
			return nil, fmt.Errorf("inspect collection directory %q: %w", dir, err)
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
	quality := CheckResourceQuality(outputDir, downloads)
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
		PageDiagnostics: *pageDiagnostics,
		Downloads:  downloads,
		StartedAt:  startedAt,
		FinishedAt: finishedAt,
		Quality:    quality,
	}, nil
}

// ensureDirectoryWithinRoot rejects symlinks and Windows junctions that redirect
// resource writes outside the collection directory.
func ensureDirectoryWithinRoot(root, dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect resource directory: %w", err)
	}
	if isDirectoryLink(info) {
		return fmt.Errorf("%w: resource directory is a symbolic link or junction: %s", ErrUnsafeOutputPath, dir)
	}

	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve collection directory: %w", err)
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("resolve resource directory: %w", err)
	}
	relative, err := filepath.Rel(resolvedRoot, resolvedDir)
	if err != nil || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("%w: %s", ErrUnsafeOutputPath, dir)
	}
	resolvedInfo, err := os.Stat(resolvedDir)
	if err != nil {
		return fmt.Errorf("inspect resource directory: %w", err)
	}
	if !resolvedInfo.IsDir() {
		return fmt.Errorf("resource path is not a directory: %s", dir)
	}
	return nil
}

func (c *Collector) fetchPage(ctx context.Context, rawURL string) (html, finalURL string, diagnostics *PageDiagnostics, err error) {
	startedAt := time.Now()
	diagnostics = &PageDiagnostics{URL: rawURL, Stage: "page_fetch"}
	defer func() {
		diagnostics.DurationMs = time.Since(startedAt).Milliseconds()
		if err != nil {
			diagnostics.Error = err.Error()
			diagnostics.ErrorKind = classifyPageError(err)
		}
	}()

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if requestErr != nil {
		err = fmt.Errorf("create page request: %w", requestErr)
		return "", "", diagnostics, err
	}
	request.Header.Set("User-Agent", c.userAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml")

	requestClient := *c.client
	requestClient.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		diagnostics.RedirectCount = len(via)
		diagnostics.FinalURL = next.URL.String()
		if len(via) >= 10 {
			return fmt.Errorf("%w: %s", ErrTooManyRedirects, next.URL.String())
		}
		if c.secure {
			if err := netguard.ValidateURL(next.Context(), next.URL.String()); err != nil {
				return err
			}
		}
		return nil
	}
	response, requestErr := requestClient.Do(request)
	if requestErr != nil {
		err = fmt.Errorf("request webpage: %w", requestErr)
		return "", diagnostics.FinalURL, diagnostics, err
	}
	defer response.Body.Close()

	finalURL = rawURL
	if response.Request != nil && response.Request.URL != nil {
		finalURL = response.Request.URL.String()
	}
	diagnostics.FinalURL = finalURL
	diagnostics.HTTPStatusCode = response.StatusCode
	diagnostics.ContentType = response.Header.Get("Content-Type")
	if response.ContentLength >= 0 {
		diagnostics.SizeBytes = response.ContentLength
	}

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		err = &PageHTTPError{StatusCode: response.StatusCode, Status: response.Status}
		return "", finalURL, diagnostics, err
	}
	if response.ContentLength > c.maxPageBytes {
		err = fmt.Errorf("%w: limit is %d bytes", ErrPageTooLarge, c.maxPageBytes)
		return "", finalURL, diagnostics, err
	}

	body, readErr := io.ReadAll(io.LimitReader(response.Body, c.maxPageBytes+1))
	if readErr != nil {
		err = fmt.Errorf("read webpage: %w", readErr)
		return "", finalURL, diagnostics, err
	}
	diagnostics.SizeBytes = int64(len(body))
	if int64(len(body)) > c.maxPageBytes {
		err = fmt.Errorf("%w: limit is %d bytes", ErrPageTooLarge, c.maxPageBytes)
		return "", finalURL, diagnostics, err
	}
	return string(body), finalURL, diagnostics, nil
}

func classifyPageError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrPageTooLarge):
		return "too_large"
	case errors.Is(err, ErrTooManyRedirects), errors.Is(err, netguard.ErrUnsafeAddress):
		return "redirect_error"
	}
	var statusErr *PageHTTPError
	if errors.As(err, &statusErr) {
		return "http_error"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	return "network_error"
}

func validatePageURL(rawURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Host == "" ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%w: %q", ErrInvalidPageURL, rawURL)
	}
	return parsed.String(), nil
}
