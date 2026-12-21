package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Doupq/WebCollector/internal/fetcher"
)

func newTestCollector(config Config) *Collector {
	config.HTTPClient = &http.Client{Timeout: config.PageTimeout}
	config.Download.HTTPClient = &http.Client{Timeout: config.Download.Timeout}
	return New(config)
}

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
	c := newTestCollector(Config{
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
	if result.Quality.Status != "passed" || result.Quality.Checked != 2 ||
		result.Quality.Passed != 2 || result.Quality.Warnings != 0 {
		t.Fatalf("unexpected resource quality report: %+v", result.Quality)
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
	c := newTestCollector(Config{})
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

	_, err := newTestCollector(Config{}).Collect(context.Background(), CollectRequest{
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

func TestCollectRecordsSuccessfulRedirect(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/start", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/final", http.StatusFound)
	})
	mux.HandleFunc("/final", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>Redirected</title></head><body>ok</body></html>")
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	result, err := newTestCollector(Config{}).Collect(context.Background(), CollectRequest{
		URL: server.URL + "/start", OutputDir: filepath.Join(t.TempDir(), "output"),
	})
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if result.PageDiagnostics.RedirectCount != 1 ||
		result.PageDiagnostics.FinalURL != server.URL+"/final" ||
		result.PageDiagnostics.HTTPStatusCode != http.StatusOK {
		t.Fatalf("unexpected redirect diagnostics: %+v", result.PageDiagnostics)
	}
}

func TestCollectReportsTooManyRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := 1
		if _, err := fmt.Sscanf(r.URL.Path, "/redirect/%d", &next); err != nil {
			next = 1
		}
		http.Redirect(w, r, fmt.Sprintf("/redirect/%d", next+1), http.StatusFound)
	}))
	defer server.Close()

	_, err := newTestCollector(Config{}).Collect(context.Background(), CollectRequest{
		URL: server.URL + "/redirect/1", OutputDir: filepath.Join(t.TempDir(), "output"),
	})
	var pageErr *PageCollectionError
	if !errors.As(err, &pageErr) {
		t.Fatalf("expected PageCollectionError, got %v", err)
	}
	if pageErr.Diagnostics.ErrorKind != "redirect_error" ||
		pageErr.Diagnostics.RedirectCount != 10 ||
		pageErr.Diagnostics.FinalURL == "" {
		t.Fatalf("unexpected redirect failure diagnostics: %+v", pageErr.Diagnostics)
	}
}

func TestCollectReportsPageTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	_, err := newTestCollector(Config{PageTimeout: 25 * time.Millisecond}).Collect(context.Background(), CollectRequest{
		URL: server.URL, OutputDir: filepath.Join(t.TempDir(), "output"),
	})
	var pageErr *PageCollectionError
	if !errors.As(err, &pageErr) {
		t.Fatalf("expected PageCollectionError, got %v", err)
	}
	if pageErr.Diagnostics.ErrorKind != "timeout" ||
		pageErr.Diagnostics.Stage != "page_fetch" ||
		pageErr.Diagnostics.DurationMs < 10 {
		t.Fatalf("unexpected timeout diagnostics: %+v", pageErr.Diagnostics)
	}
}

func TestCollectReportsPageCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := newTestCollector(Config{}).Collect(ctx, CollectRequest{
		URL: server.URL, OutputDir: filepath.Join(t.TempDir(), "output"),
	})
	var pageErr *PageCollectionError
	if !errors.As(err, &pageErr) {
		t.Fatalf("expected PageCollectionError, got %v", err)
	}
	if pageErr.Diagnostics.ErrorKind != "canceled" ||
		pageErr.Diagnostics.Stage != "page_fetch" {
		t.Fatalf("unexpected cancellation diagnostics: %+v", pageErr.Diagnostics)
	}
}

func TestCollectEnforcesPageSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "64")
		_, _ = io.WriteString(w, "this response is intentionally larger than the configured limit")
	}))
	defer server.Close()

	_, err := newTestCollector(Config{MaxPageBytes: 16}).Collect(context.Background(), CollectRequest{
		URL: server.URL,
		OutputDir: t.TempDir(),
	})
	if !errors.Is(err, ErrPageTooLarge) {
		t.Fatalf("expected page size limit error, got %v", err)
	}
}

func TestCollectRejectsResourceDirectoryJunctionOutsideOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><body><img src="/outside.png"></body></html>`)
	}))
	defer server.Close()

	root := t.TempDir()
	outputDir := filepath.Join(root, "collection")
	outsideDir := filepath.Join(root, "outside")
	imageDir := filepath.Join(outputDir, "images")
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var linkErr error
	if runtime.GOOS == "windows" {
		linkErr = exec.Command("cmd.exe", "/c", "mklink", "/J", imageDir, outsideDir).Run()
	} else {
		linkErr = os.Symlink(outsideDir, imageDir)
	}
	if linkErr != nil {
		t.Skipf("cannot create directory link for this test: %v", linkErr)
	}

	_, err := newTestCollector(Config{}).Collect(context.Background(), CollectRequest{
		URL: server.URL, OutputDir: outputDir,
	})
	if !errors.Is(err, ErrUnsafeOutputPath) {
		t.Fatalf("expected redirected resource directory to be rejected, got %v", err)
	}
	entries, readErr := os.ReadDir(outsideDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("collection wrote files through the directory link: %#v", entries)
	}
}

func TestSecureCollectorRejectsPrivateNetworkTargets(t *testing.T) {
	for _, rawURL := range []string{
		"http://127.0.0.1/private",
		"http://10.0.0.1/",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/",
		"http://[fc00::1]/",
	} {
		_, err := New(Config{}).Collect(context.Background(), CollectRequest{
			URL: rawURL, OutputDir: filepath.Join(t.TempDir(), "output"),
		})
		var pageErr *PageCollectionError
		if !errors.As(err, &pageErr) || pageErr.Diagnostics.ErrorKind != "invalid_url" {
			t.Errorf("expected private target %q to be rejected as invalid URL, got %v", rawURL, err)
		}
	}
}

