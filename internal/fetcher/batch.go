package fetcher

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// ResourceType identifies the destination category for a downloaded resource.
type ResourceType string

const (
	ResourceImage ResourceType = "image"
	ResourceAudio ResourceType = "audio"
)

// Resource is one image or audio URL discovered by the parser.
type Resource struct {
	URL  string       `json:"url"`
	Type ResourceType `json:"type"`
}

// BatchConfig controls worker count and retry behavior. Zero values use defaults.
type BatchConfig struct {
	Concurrency int
	Retries     int
	RetryDelay  time.Duration
}

// BatchStatus is the final state of one batch item.
type BatchStatus string

const (
	BatchPending   BatchStatus = "pending"
	BatchSucceeded BatchStatus = "success"
	BatchFailed    BatchStatus = "failed"
	BatchCanceled  BatchStatus = "canceled"
	BatchSkipped   BatchStatus = "skipped"
)

// BatchItemResult describes one input resource. Attempts includes the first try.
type BatchItemResult struct {
	Resource       Resource        `json:"resource"`
	Status         BatchStatus     `json:"status"`
	Attempts       int             `json:"attempts"`
	Download       *DownloadResult `json:"download,omitempty"`
	Error          string          `json:"error,omitempty"`
	ErrorKind      string          `json:"errorKind,omitempty"`
	HTTPStatusCode int             `json:"httpStatusCode,omitempty"`
	DurationMs     int64           `json:"durationMs"`
	DuplicateOf    *int            `json:"duplicateOf,omitempty"`
}

// BatchResult contains per-item outcomes and summary counts.
type BatchResult struct {
	Items     []BatchItemResult `json:"items"`
	Total     int               `json:"total"`
	Succeeded int               `json:"succeeded"`
	Failed    int               `json:"failed"`
	Canceled  int               `json:"canceled"`
	Skipped   int               `json:"skipped"`
}

// BatchProgress is a point-in-time snapshot emitted after a resource reaches
// a terminal state. Item is the resource that just changed.
type BatchProgress struct {
	Item      BatchItemResult
	Completed int
	Total     int
	Succeeded int
	Failed    int
	Canceled  int
	Skipped   int
}

// BatchDownloader downloads image and audio resources with bounded concurrency.
type BatchDownloader struct {
	downloader  *Downloader
	concurrency int
	retries     int
	retryDelay  time.Duration
}

// NewBatchDownloader creates a batch downloader. Defaults: 3 workers, 2 retries,
// and a 500ms delay between retry attempts.
func NewBatchDownloader(downloader *Downloader, config BatchConfig) *BatchDownloader {
	if downloader == nil {
		downloader = New(Config{})
	}
	if config.Concurrency <= 0 {
		config.Concurrency = 3
	}
	if config.Concurrency > 32 {
		config.Concurrency = 32
	}
	if config.Retries < 0 {
		config.Retries = 0
	} else if config.Retries == 0 {
		config.Retries = 2
	}
	if config.RetryDelay < 0 {
		config.RetryDelay = 0
	}
	if config.RetryDelay == 0 {
		config.RetryDelay = 500 * time.Millisecond
	}
	return &BatchDownloader{
		downloader:  downloader,
		concurrency: config.Concurrency,
		retries:     config.Retries,
		retryDelay:  config.RetryDelay,
	}
}

// Download processes resources concurrently and returns results in input order.
func (b *BatchDownloader) Download(ctx context.Context, resources []Resource, imageDir, audioDir string) *BatchResult {
	return b.DownloadWithProgress(ctx, resources, imageDir, audioDir, nil)
}

// DownloadWithProgress behaves like Download and invokes onProgress after each
// resource reaches a terminal state. Callbacks are serialized.
func (b *BatchDownloader) DownloadWithProgress(ctx context.Context, resources []Resource, imageDir, audioDir string, onProgress func(BatchProgress)) *BatchResult {
	result := &BatchResult{
		Items: make([]BatchItemResult, len(resources)),
		Total: len(resources),
	}
	if len(resources) == 0 {
		return result
	}
	if b == nil || b.downloader == nil {
		for i, resource := range resources {
			result.Items[i] = BatchItemResult{Resource: resource, Status: BatchFailed, Error: "batch downloader is nil", ErrorKind: "download_error"}
		}
		result.Failed = len(resources)
		return result
	}
	if ctx == nil {
		ctx = context.Background()
	}

	type job struct{ index int }
	jobs := make(chan job)
	var workers sync.WaitGroup
	var resultMu sync.Mutex
	seen := make(map[string]int, len(resources))
	queued := make([]int, 0, len(resources))

	for i, resource := range resources {
		result.Items[i] = BatchItemResult{Resource: resource, Status: BatchPending}
		key := string(resource.Type) + "\x00" + strings.TrimSpace(resource.URL)
		if first, exists := seen[key]; exists {
			result.Items[i].Status = BatchSkipped
			duplicateIndex := first
			result.Items[i].DuplicateOf = &duplicateIndex
			continue
		}
		seen[key] = i
		queued = append(queued, i)
	}

	emitProgress := func(item BatchItemResult) {
		if onProgress == nil {
			return
		}
		progress := BatchProgress{Item: item, Total: result.Total}
		for _, current := range result.Items {
			switch current.Status {
			case BatchSucceeded:
				progress.Succeeded++
			case BatchFailed:
				progress.Failed++
			case BatchCanceled:
				progress.Canceled++
			case BatchSkipped:
				progress.Skipped++
			}
		}
		progress.Completed = progress.Succeeded + progress.Failed + progress.Canceled + progress.Skipped
		onProgress(progress)
	}

	// Duplicates are already terminal before workers start; report them now.
	for _, item := range result.Items {
		if item.Status == BatchSkipped {
			emitProgress(item)
		}
	}

	workerCount := b.concurrency
	if workerCount > len(queued) {
		workerCount = len(queued)
	}
	for i := 0; i < workerCount; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for current := range jobs {
				item := b.downloadOne(ctx, resources[current.index], imageDir, audioDir)
				resultMu.Lock()
				result.Items[current.index] = item
				emitProgress(item)
				resultMu.Unlock()
			}
		}()
	}

dispatch:
	for _, index := range queued {
		select {
		case jobs <- job{index: index}:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	workers.Wait()

	// Resolve content duplicates after all workers finish so the earliest
	// resource in input order is always the canonical copy, independent of
	// network response timing.
	seenContent := make(map[string]int, len(resources))
	for index := range result.Items {
		item := &result.Items[index]
		if item.Status != BatchSucceeded || item.Download == nil {
			continue
		}
		contentKey := string(item.Resource.Type) + "\x00" + item.Download.SHA256
		if first, exists := seenContent[contentKey]; exists {
			if removeErr := os.Remove(item.Download.Path); removeErr != nil {
				item.Status = BatchFailed
				item.Error = fmt.Sprintf("remove duplicate resource file: %v", removeErr)
				item.ErrorKind = classifyError(removeErr)
				item.Download = nil
			} else {
				item.Status = BatchSkipped
				duplicateIndex := first
				item.DuplicateOf = &duplicateIndex
				item.Download = nil
				item.Error = ""
				item.ErrorKind = ""
			}
			emitProgress(*item)
		} else {
			seenContent[contentKey] = index
		}
	}

	resultMu.Lock()
	for _, index := range queued {
		if result.Items[index].Status == BatchPending {
			result.Items[index].Status = BatchCanceled
			if ctx.Err() != nil {
				result.Items[index].Error = ctx.Err().Error()
				result.Items[index].ErrorKind = classifyError(ctx.Err())
			}
			emitProgress(result.Items[index])
		}
	}
	resultMu.Unlock()

	for _, item := range result.Items {
		switch item.Status {
		case BatchSucceeded:
			result.Succeeded++
		case BatchFailed:
			result.Failed++
		case BatchCanceled:
			result.Canceled++
		case BatchSkipped:
			result.Skipped++
		}
	}
	return result
}

func (b *BatchDownloader) downloadOne(ctx context.Context, resource Resource, imageDir, audioDir string) (item BatchItemResult) {
	startedAt := time.Now()
	item = BatchItemResult{Resource: resource, Status: BatchFailed}
	defer func() { item.DurationMs = time.Since(startedAt).Milliseconds() }()
	if err := validateResource(resource); err != nil {
		item.Error = err.Error()
		item.ErrorKind = classifyError(err)
		return item
	}
	destDir := imageDir
	if resource.Type == ResourceAudio {
		destDir = audioDir
	}
	if strings.TrimSpace(destDir) == "" {
		item.Error = "destination directory is empty"
		item.ErrorKind = "download_error"
		return item
	}

	for attempt := 1; attempt <= b.retries+1; attempt++ {
		if err := ctx.Err(); err != nil {
			item.Status = BatchCanceled
			item.Error = err.Error()
			item.ErrorKind = classifyError(err)
			return item
		}
		item.Attempts = attempt
		download, err := b.downloader.DownloadResource(ctx, resource.URL, destDir, resource.Type)
		if err == nil {
			item.Status = BatchSucceeded
			item.Download = download
			item.HTTPStatusCode = download.HTTPStatusCode
			item.Error = ""
			item.ErrorKind = ""
			return item
		}
		item.Error = err.Error()
		item.ErrorKind = classifyError(err)
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) {
			item.HTTPStatusCode = statusErr.StatusCode
		}
		var responseErr *HTTPResponseError
		if errors.As(err, &responseErr) {
			item.HTTPStatusCode = responseErr.StatusCode
		}
		if ctx.Err() != nil {
			item.Status = BatchCanceled
			item.Error = ctx.Err().Error()
			item.ErrorKind = classifyError(ctx.Err())
			return item
		}
		if attempt > b.retries || !isRetryable(err) {
			return item
		}
		timer := time.NewTimer(b.retryDelay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			item.Status = BatchCanceled
			item.Error = ctx.Err().Error()
			item.ErrorKind = classifyError(ctx.Err())
			return item
		case <-timer.C:
		}
	}
	return item
}

func validateResource(resource Resource) error {
	if resource.Type != ResourceImage && resource.Type != ResourceAudio {
		return fmt.Errorf("unsupported resource type %q", resource.Type)
	}
	parsed, err := url.Parse(strings.TrimSpace(resource.URL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("%w: %q", ErrInvalidURL, resource.URL)
	}
	return nil
}


func classifyError(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, ErrInvalidURL):
		return "invalid_url"
	case errors.Is(err, ErrTooLarge):
		return "too_large"
	case errors.Is(err, ErrInvalidResourceContent):
		return "invalid_content"
	}
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return "http_error"
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return "timeout"
		}
		return "network_error"
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return "filesystem_error"
	}
	return "download_error"
}

func isRetryable(err error) bool {
	if errors.Is(err, ErrInvalidURL) || errors.Is(err, ErrTooLarge) {
		return false
	}
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == 429 || statusErr.StatusCode >= 500
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return true
}
