package fetcher

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBatchDownloadSeparatesImagesAndAudioAndSkipsDuplicates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/image" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nvalid-image"))
		} else {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3valid-audio"))
		}
	}))
	defer server.Close()

	imageDir := filepath.Join(t.TempDir(), "images")
	audioDir := filepath.Join(t.TempDir(), "audio")
	resources := []Resource{
		{URL: server.URL + "/image", Type: ResourceImage},
		{URL: server.URL + "/audio", Type: ResourceAudio},
		{URL: server.URL + "/image", Type: ResourceImage},
	}
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{Concurrency: 2, Retries: -1}).Download(
		context.Background(), resources, imageDir, audioDir,
	)
	if result.Total != 3 || result.Succeeded != 2 || result.Skipped != 1 || result.Failed != 0 {
		t.Fatalf("batch summary mismatch: %+v", result)
	}
	if result.Items[2].Status != BatchSkipped || result.Items[2].DuplicateOf == nil || *result.Items[2].DuplicateOf != 0 {
		t.Fatalf("duplicate result mismatch: %+v", result.Items[2])
	}
	if _, err := os.Stat(filepath.Join(imageDir, "image.png")); err != nil {
		t.Fatalf("image was not saved in image directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(audioDir, "audio.mp3")); err != nil {
		t.Fatalf("audio was not saved in audio directory: %v", err)
	}
}

func TestBatchDownloadSkipsIdenticalContentFromDifferentURLs(t *testing.T) {
	body := []byte("\x89PNG\r\n\x1a\nidentical-image")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(body)
	}))
	defer server.Close()

	imageDir := t.TempDir()
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{
		Concurrency: 1, Retries: -1,
	}).Download(context.Background(), []Resource{
		{URL: server.URL + "/first.png", Type: ResourceImage},
		{URL: server.URL + "/second.png", Type: ResourceImage},
	}, imageDir, t.TempDir())

	if result.Total != 2 || result.Succeeded != 1 || result.Skipped != 1 || result.Failed != 0 {
		t.Fatalf("identical content should be downloaded only once: %+v", result)
	}
	if result.Items[1].Status != BatchSkipped || result.Items[1].DuplicateOf == nil || *result.Items[1].DuplicateOf != 0 || result.Items[1].Download != nil {
		t.Fatalf("unexpected duplicate content result: %+v", result.Items[1])
	}
	if requests.Load() != 2 {
		t.Fatalf("expected both distinct URLs to be fetched before hash comparison, got %d requests", requests.Load())
	}
	entries, err := os.ReadDir(imageDir)
	if err != nil {
		t.Fatalf("read image directory: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one physical image file after content deduplication, got %d", len(entries))
	}
}

func TestBatchDownloadKeepsDifferentFilesWithSameSuggestedName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Content-Disposition", `attachment; filename="lesson.mp3"`)
		if r.URL.Path == "/first" {
			_, _ = w.Write([]byte("ID3\x04\x00\x00first-audio"))
			return
		}
		_, _ = w.Write([]byte("ID3\x04\x00\x00second-audio"))
	}))
	defer server.Close()

	audioDir := t.TempDir()
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{
		Concurrency: 2, Retries: -1,
	}).Download(context.Background(), []Resource{
		{URL: server.URL + "/first", Type: ResourceAudio},
		{URL: server.URL + "/second", Type: ResourceAudio},
	}, t.TempDir(), audioDir)

	if result.Succeeded != 2 || result.Failed != 0 {
		t.Fatalf("different files with colliding names should both succeed: %+v", result)
	}
	names := map[string]bool{
		result.Items[0].Download.FileName: true,
		result.Items[1].Download.FileName: true,
	}
	if len(names) != 2 || !names["lesson.mp3"] {
		t.Fatalf("expected unique collision-safe names, got %v", names)
	}
	if !names["lesson (1).mp3"] {
		t.Fatalf("expected suffixed collision name, got %v", names)
	}
	first, err := os.ReadFile(result.Items[0].Download.Path)
	if err != nil {
		t.Fatalf("read first audio: %v", err)
	}
	second, err := os.ReadFile(result.Items[1].Download.Path)
	if err != nil {
		t.Fatalf("read second audio: %v", err)
	}
	if string(first) == string(second) {
		t.Fatal("filename collision overwrote one resource with the other")
	}
}

func TestBatchDownloadRetriesServerErrorButNotNotFound(t *testing.T) {
	var temporaryAttempts atomic.Int32
	var missingAttempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/temporary":
			w.Header().Set("Content-Type", "audio/mpeg")
			if temporaryAttempts.Add(1) < 3 {
				http.Error(w, "try again", http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, "ID3valid-audio")
		case "/missing":
			missingAttempts.Add(1)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{
		Concurrency: 2, Retries: 2, RetryDelay: time.Millisecond,
	}).Download(context.Background(), []Resource{
		{URL: server.URL + "/temporary", Type: ResourceAudio},
		{URL: server.URL + "/missing", Type: ResourceImage},
	}, filepath.Join(t.TempDir(), "images"), filepath.Join(t.TempDir(), "audio"))

	if result.Succeeded != 1 || result.Failed != 1 {
		t.Fatalf("unexpected summary: %+v", result)
	}
	if got := result.Items[0].Attempts; got != 3 || temporaryAttempts.Load() != 3 {
		t.Fatalf("temporary resource attempts mismatch: attempts=%d requests=%d", got, temporaryAttempts.Load())
	}
	if result.Items[0].HTTPStatusCode != http.StatusOK || result.Items[0].ErrorKind != "" || result.Items[0].DurationMs < 0 {
		t.Fatalf("successful retry diagnostics mismatch: %+v", result.Items[0])
	}
	if got := result.Items[1].Attempts; got != 1 || missingAttempts.Load() != 1 {
		t.Fatalf("404 should not retry: attempts=%d requests=%d", got, missingAttempts.Load())
	}
	if result.Items[1].HTTPStatusCode != http.StatusNotFound || result.Items[1].ErrorKind != "http_error" || result.Items[1].DurationMs < 0 {
		t.Fatalf("failed HTTP diagnostics mismatch: %+v", result.Items[1])
	}
}

func TestBatchDownloadLimitsConcurrency(t *testing.T) {
	var active atomic.Int32
	var maximum atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := active.Add(1)
		for {
			old := maximum.Load()
			if current <= old || maximum.CompareAndSwap(old, current) {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
		active.Add(-1)
		w.Header().Set("Content-Type", "image/png")
		body := append([]byte("\x89PNG\r\n\x1a\nvalid-image-"), []byte(r.URL.Path)...)
		_, _ = w.Write(body)
	}))
	defer server.Close()

	resources := make([]Resource, 8)
	for i := range resources {
		resources[i] = Resource{URL: fmt.Sprintf("%s/%d", server.URL, i), Type: ResourceImage}
	}
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{Concurrency: 2, Retries: -1}).Download(
		context.Background(), resources, t.TempDir(), t.TempDir(),
	)
	if result.Succeeded != len(resources) {
		t.Fatalf("not all resources succeeded: %+v", result)
	}
	if maximum.Load() > 2 {
		t.Fatalf("concurrency limit exceeded: maximum=%d", maximum.Load())
	}
}

func TestBatchDownloadCancellation(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *BatchResult, 1)
	go func() {
		done <- NewBatchDownloader(newTestDownloader(Config{Timeout: 5 * time.Second}), BatchConfig{
			Concurrency: 1, Retries: -1,
		}).Download(ctx, []Resource{
			{URL: server.URL + "/1", Type: ResourceAudio},
			{URL: server.URL + "/2", Type: ResourceAudio},
		}, t.TempDir(), t.TempDir())
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("download did not start")
	}
	cancel()
	select {
	case result := <-done:
		if result.Canceled != 2 || result.Succeeded != 0 {
			t.Fatalf("unexpected cancellation result: %+v", result)
		}
		for i, item := range result.Items {
			if item.ErrorKind != "canceled" {
				t.Errorf("canceled item %d should include canceled error kind: %+v", i, item)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("batch download did not stop after cancellation")
	}
}

func TestBatchDownloadInvalidResourceAndEmptyInput(t *testing.T) {
	empty := NewBatchDownloader(nil, BatchConfig{}).Download(context.Background(), nil, "", "")
	if empty.Total != 0 || len(empty.Items) != 0 {
		t.Fatalf("empty batch should return an empty result: %+v", empty)
	}

	result := NewBatchDownloader(nil, BatchConfig{Retries: -1}).Download(context.Background(), []Resource{
		{URL: "file:///tmp/nope", Type: ResourceImage},
		{URL: "https://example.com/file", Type: ResourceType("video")},
	}, t.TempDir(), t.TempDir())
	if result.Failed != 2 || result.Items[0].Attempts != 0 || result.Items[1].Attempts != 0 {
		t.Fatalf("invalid resources should fail without network attempts: %+v", result)
	}
}

func TestBatchDownloadRejectsHTMLErrorPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><body>temporary error</body></html>")
	}))
	defer server.Close()

	dir := t.TempDir()
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{Retries: -1}).Download(
		context.Background(),
		[]Resource{{URL: server.URL + "/image.png", Type: ResourceImage}},
		dir,
		dir,
	)
	if result.Failed != 1 || result.Items[0].Status != BatchFailed {
		t.Fatalf("HTML error page should fail validation: %+v", result.Items[0])
	}
	if result.Items[0].ErrorKind != "invalid_content" || result.Items[0].HTTPStatusCode != http.StatusOK {
		t.Fatalf("invalid-content diagnostics mismatch: %+v", result.Items[0])
	}
	if !strings.Contains(result.Items[0].Error, ErrInvalidResourceContent.Error()) {
		t.Fatalf("unexpected validation error: %q", result.Items[0].Error)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read destination directory: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid response left a file behind: %#v", entries)
	}
}


func TestBatchDownloadRetriesInvalidResourceContent(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "<html>temporary proxy error</html>")
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "ID3\x04\x00\x00valid-audio")
	}))
	defer server.Close()

	audioDir := t.TempDir()
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{
		Concurrency: 1, Retries: 1, RetryDelay: time.Millisecond,
	}).Download(context.Background(), []Resource{
		{URL: server.URL + "/lesson.mp3", Type: ResourceAudio},
	}, t.TempDir(), audioDir)

	if result.Succeeded != 1 || result.Failed != 0 {
		t.Fatalf("invalid first response should be retried successfully: %+v", result)
	}
	if result.Items[0].Attempts != 2 || attempts.Load() != 2 {
		t.Fatalf("unexpected retry count: attempts=%d requests=%d", result.Items[0].Attempts, attempts.Load())
	}
	if _, err := os.Stat(filepath.Join(audioDir, "lesson.mp3")); err != nil {
		t.Fatalf("validated audio file was not saved: %v", err)
	}
}


func TestBatchContentDeduplicationKeepsEarliestInputResource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/first.png" {
			time.Sleep(60 * time.Millisecond)
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nidentical-image-content"))
	}))
	defer server.Close()

	imageDir := t.TempDir()
	result := NewBatchDownloader(newTestDownloader(Config{}), BatchConfig{
		Concurrency: 2, Retries: -1,
	}).Download(context.Background(), []Resource{
		{URL: server.URL + "/first.png", Type: ResourceImage},
		{URL: server.URL + "/second.png", Type: ResourceImage},
	}, imageDir, t.TempDir())

	if result.Succeeded != 1 || result.Skipped != 1 || result.Failed != 0 {
		t.Fatalf("unexpected deduplication summary: %+v", result)
	}
	if result.Items[0].Status != BatchSucceeded || result.Items[0].Download == nil {
		t.Fatalf("earliest input resource should remain canonical: %+v", result.Items[0])
	}
	if result.Items[1].Status != BatchSkipped || result.Items[1].DuplicateOf == nil || *result.Items[1].DuplicateOf != 0 {
		t.Fatalf("later identical resource should refer to input index 0: %+v", result.Items[1])
	}
	entries, err := os.ReadDir(imageDir)
	if err != nil {
		t.Fatalf("read image directory: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected one canonical image file, found %d", len(entries))
	}
}
