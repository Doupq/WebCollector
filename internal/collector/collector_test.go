package collector

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Doupq/WebCollector/internal/fetcher"
)

func TestCollectParsesPageAndDownloadsImagesAndAudio(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/lesson", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html>
<html><head><title>Japanese Lesson</title><meta name="description" content="A sample lesson"></head>
<body><main>Learn Japanese <a href="/next">Next</a>
<img src="/assets/picture.png"><audio controls><source src="/assets/sound.mp3" type="audio/mpeg"></audio>
</main></body></html>`)
	})
	mux.HandleFunc("/assets/picture.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nimage-data"))
	})
	mux.HandleFunc("/assets/sound.mp3", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00\x00audio-data"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	outputDir := filepath.Join(t.TempDir(), "collection")
	c := New(Config{
		PageTimeout: time.Second,
		MaxPageBytes: 1 << 20,
		Download: fetcher.Config{Timeout: time.Second},
		Batch: fetcher.BatchConfig{Concurrency: 2, Retries: -1},
	})
	result, err := c.Collect(context.Background(), CollectRequest{
		URL: server.URL + "/lesson",
		OutputDir: outputDir,
	})
	if err != nil {
		t.Fatalf("Collect returned error: %v", err)
	}

	if result.Page.Title != "Japanese Lesson" {
		t.Fatalf("unexpected page title: %q", result.Page.Title)
	}
	if result.Page.Description != "A sample lesson" {
		t.Fatalf("unexpected page description: %q", result.Page.Description)
	}
	if len(result.Page.Links) != 1 || result.Page.Links[0] != server.URL+"/next" {
		t.Fatalf("unexpected links: %#v", result.Page.Links)
	}
	if result.PageURL != server.URL+"/lesson" {
		t.Fatalf("unexpected final page URL: %q", result.PageURL)
	}
	if result.PageDiagnostics.URL != server.URL+"/lesson" ||
		result.PageDiagnostics.FinalURL != server.URL+"/lesson" ||
		result.PageDiagnostics.HTTPStatusCode != http.StatusOK ||
		result.PageDiagnostics.Stage != "completed" ||
		result.PageDiagnostics.SizeBytes <= 0 || result.PageDiagnostics.DurationMs < 0 {
		t.Fatalf("unexpected page diagnostics: %+v", result.PageDiagnostics)
	}
	if result.Downloads.Total != 2 || result.Downloads.Succeeded != 2 {
		t.Fatalf("unexpected download summary: %+v", result.Downloads)
	}
	if _, err := os.Stat(filepath.Join(result.ImageDir, "picture.png")); err != nil {
		t.Fatalf("image file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(result.AudioDir, "sound.mp3")); err != nil {
		t.Fatalf("audio file missing: %v", err)
	}
	if result.StartedAt.IsZero() || result.FinishedAt.Before(result.StartedAt) {
		t.Fatalf("invalid collection timestamps: start=%v finish=%v", result.StartedAt, result.FinishedAt)
	}
}

func TestCollectRejectsInvalidRequest(t *testing.T) {
	c := New(Config{})
	tests := []struct {
		name string
		request CollectRequest
		want error
	}{
		{
			name: "unsupported scheme",
			request: CollectRequest{URL: "file:///tmp/page.html", OutputDir: t.TempDir()},
			want: ErrInvalidPageURL,
		},
		{
			name: "missing host",
			request: CollectRequest{URL: "https:///page.html", OutputDir: t.TempDir()},
			want: ErrInvalidPageURL,
		},
		{
			name: "empty output directory",
			request: CollectRequest{URL: "https://example.com/page.html"},
			want: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := c.Collect(context.Background(), test.request)
			if test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("expected error %v, got %v", test.want, err)
			}
			if test.want == ErrInvalidPageURL {
				var pageErr *PageCollectionError
				if !errors.As(err, &pageErr) || pageErr.Diagnostics.ErrorKind != "invalid_url" {
					t.Errorf("invalid page URL should include structured diagnostics: %v", err)
				}
			}
			if test.want == nil && (err == nil || err.Error() != "output directory is empty") {
				t.Fatalf("expected empty output directory error, got %v", err)
			}
		})
	}
}

func TestCollectReportsPageHTTPError(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()

	_, err := New(Config{}).Collect(context.Background(), CollectRequest{
		URL: server.URL,
		OutputDir: t.TempDir(),
	})
	var statusErr *PageHTTPError
	if !errors.As(err, &statusErr) || statusErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected page 404 error, got %v", err)
	}
	var pageErr *PageCollectionError
	if !errors.As(err, &pageErr) {
		t.Fatalf("expected structured page diagnostics, got %v", err)
	}
	if pageErr.Diagnostics.HTTPStatusCode != http.StatusNotFound ||
		pageErr.Diagnostics.ErrorKind != "http_error" ||
		pageErr.Diagnostics.Stage != "page_fetch" ||
		pageErr.Diagnostics.FinalURL != server.URL {
		t.Fatalf("unexpected page failure diagnostics: %+v", pageErr.Diagnostics)
	}
}

func TestCollectEnforcesPageSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "64")
		_, _ = io.WriteString(w, "this response is intentionally larger than the configured limit")
	}))
	defer server.Close()

	_, err := New(Config{MaxPageBytes: 16}).Collect(context.Background(), CollectRequest{
		URL: server.URL,
		OutputDir: t.TempDir(),
	})
	if !errors.Is(err, ErrPageTooLarge) {
		t.Fatalf("expected page size limit error, got %v", err)
	}
}
