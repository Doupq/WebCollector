package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/fetcher"
)

func newTestCollectionService(config collector.Config) *CollectionService {
	config.HTTPClient = &http.Client{Timeout: config.PageTimeout}
	config.Download.HTTPClient = &http.Client{Timeout: config.Download.Timeout}
	return newCollectionService(config)
}

func TestCollectionServiceCollectCreatesPortableBundle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/lesson", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>日语课程</title></head><body><p>课程正文</p><img src="/image.png"><audio src="/audio.mp3"></audio></body></html>`)
	})
	mux.HandleFunc("/image.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nimage"))
	})
	mux.HandleFunc("/audio.mp3", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00\x00audio"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	outputRoot := filepath.Join(t.TempDir(), "exports")
	service := newTestCollectionService(collector.Config{
		Download: fetcher.Config{},
		Batch:    fetcher.BatchConfig{Retries: -1},
	})

	response, err := service.Collect(server.URL+"/lesson", outputRoot)
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if response.Page.Title != "日语课程" {
		t.Fatalf("unexpected collection result: %#v", response.Page)
	}
	if response.PageDiagnostics.Stage != "completed" ||
		response.PageDiagnostics.HTTPStatusCode != http.StatusOK ||
		response.PageDiagnostics.ContentType == "" ||
		response.PageDiagnostics.SizeBytes <= 0 {
		t.Errorf("successful response should include page diagnostics: %+v", response.PageDiagnostics)
	}
	if response.OutputDir == outputRoot || !strings.HasPrefix(response.OutputDir, outputRoot) {
		t.Fatalf("collection should have its own directory under output root: %q", response.OutputDir)
	}
	if strings.HasSuffix(response.OutputDir, ".partial") {
		t.Fatalf("completed collection was not published from its staging directory: %q", response.OutputDir)
	}

	for _, path := range []string{
		response.MarkdownPath,
		response.JSONPath,
		filepath.Join(response.OutputDir, "images", "image.png"),
		filepath.Join(response.OutputDir, "audio", "audio.mp3"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected output file %q: %v", path, err)
		}
	}

	markdown, err := os.ReadFile(response.MarkdownPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(markdown), "![图片](<images/image.png>)") ||
		!strings.Contains(string(markdown), "[播放音频](<audio/audio.mp3>)") {
		t.Errorf("Markdown bundle does not contain local media links: %s", markdown)
	}
}

func TestCollectionServiceCleansStagingDirectoryWhenExportFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>Export failure</title></head><body>body</body></html>")
	}))
	defer server.Close()

	service := newTestCollectionService(collector.Config{Download: fetcher.Config{}})
	service.saveBundle = func(*collector.CollectResult) error {
		return errors.New("simulated disk write failure")
	}
	outputRoot := filepath.Join(t.TempDir(), "exports")
	if _, err := service.Collect(server.URL, outputRoot); err == nil {
		t.Fatal("Collect() should report export failure")
	}
	entries, err := os.ReadDir(outputRoot)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed export left a partial collection directory: %#v", entries)
	}
}

func TestCollectionServiceDoesNotReplaceConcurrentDestination(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>Collision</title></head><body>body</body></html>")
	}))
	defer server.Close()

	service := newTestCollectionService(collector.Config{})
	outputRoot := filepath.Join(t.TempDir(), "exports")
	var reservedDestination string
	service.saveBundle = func(result *collector.CollectResult) error {
		reservedDestination = strings.TrimSuffix(result.OutputDir, ".partial")
		if err := os.Mkdir(reservedDestination, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(reservedDestination, "keep.txt"), []byte("keep"), 0o600)
	}

	_, err := service.Collect(server.URL, outputRoot)
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("Collect() error = %v, want os.ErrExist for concurrent destination", err)
	}
	data, readErr := os.ReadFile(filepath.Join(reservedDestination, "keep.txt"))
	if readErr != nil || string(data) != "keep" {
		t.Fatalf("concurrent destination was changed: %q, error = %v", data, readErr)
	}
	entries, readErr := os.ReadDir(outputRoot)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(reservedDestination) {
		t.Fatalf("failed publication should clean only its staging directory; entries = %#v", entries)
	}
}

func TestCollectionServiceUsesDefaultOutputDirectory(t *testing.T) {
	service := NewCollectionService()
	outputDir, err := service.GetDefaultOutputDir()
	if err != nil {
		t.Fatalf("GetDefaultOutputDir() error = %v", err)
	}
	if !strings.HasSuffix(filepath.ToSlash(outputDir), "Downloads/WebCollector_Output") {
		t.Errorf("unexpected default output directory: %q", outputDir)
	}
}

func TestCollectionFolderPrefix(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{input: "https://example.com/path", want: "example.com"},
		{input: "https://sub.example.com:8443/path", want: "sub.example.com"},
		{input: "not a url", want: "webpage"},
	}
	for _, test := range tests {
		if got := collectionFolderPrefix(test.input); got != test.want {
			t.Errorf("collectionFolderPrefix(%q) = %q, want %q", test.input, got, test.want)
		}
	}

	longHost := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." +
		strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	if got := collectionFolderPrefix("https://" + longHost + "/"); len(got) > 80 {
		t.Errorf("long hostname produced an oversized directory prefix: %d bytes", len(got))
	}
}

func TestCollectionTaskEmitsLiveProgressEvents(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/lesson", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>Progress</title></head><body><img src="/image.png"><audio src="/audio.mp3"></audio></body></html>`)
	})
	mux.HandleFunc("/image.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nimage"))
	})
	mux.HandleFunc("/audio.mp3", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3\x04\x00\x00audio"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	service := newTestCollectionService(collector.Config{
		Download: fetcher.Config{},
		Batch:    fetcher.BatchConfig{Retries: -1},
	})
	events := make(chan CollectionProgressEvent, 64)
	service.setProgressEmitter(func(event CollectionProgressEvent) {
		events <- event
	})

	started, err := service.StartCollection(server.URL+"/lesson", t.TempDir())
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	completed := waitForTaskStatus(t, service, started.ID, CollectionTaskCompleted)
	if completed.Result == nil {
		t.Fatal("completed task has no result")
	}

	var sawQueued, sawRunning, sawCompleted bool
	var sawFetch, sawParse, sawImage, sawAudio, sawFinalDownload bool
	processEvent := func(event CollectionProgressEvent) {
		if event.TaskID != started.ID {
			t.Errorf("event task ID = %q, want %q", event.TaskID, started.ID)
		}
		switch {
		case event.Stage == "task" && event.TaskStatus == string(CollectionTaskQueued):
			sawQueued = true
		case event.Stage == "task" && event.TaskStatus == string(CollectionTaskRunning):
			sawRunning = true
		case event.Stage == "task" && event.TaskStatus == string(CollectionTaskCompleted):
			sawCompleted = true
		case event.Stage == "page_fetch" && event.Completed == 1:
			sawFetch = true
		case event.Stage == "page_parse" && event.Completed == 1:
			sawParse = true
		case event.Stage == "resource_download" && event.ResourceType == string(fetcher.ResourceImage) && event.ResourceStatus == string(fetcher.BatchSucceeded):
			sawImage = true
		case event.Stage == "resource_download" && event.ResourceType == string(fetcher.ResourceAudio) && event.ResourceStatus == string(fetcher.BatchSucceeded):
			sawAudio = true
		case event.Stage == "resource_download" && event.Message == "资源下载处理完成" && event.Completed == 2 && event.Succeeded == 2:
			sawFinalDownload = true
		}
	}
	for !sawCompleted {
		select {
		case event := <-events:
			processEvent(event)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for completed task progress event")
		}
	}
	for {
		select {
		case event := <-events:
			processEvent(event)
		default:
			goto drained
		}
	}

drained:
	for name, seen := range map[string]bool{
		"queued task event": sawQueued,
		"running task event": sawRunning,
		"completed task event": sawCompleted,
		"page fetch event": sawFetch,
		"page parse event": sawParse,
		"image download event": sawImage,
		"audio download event": sawAudio,
		"final download summary": sawFinalDownload,
	} {
		if !seen {
			t.Errorf("missing %s", name)
		}
	}
}
