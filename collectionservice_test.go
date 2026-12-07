package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/fetcher"
)

func TestCollectionServiceCollectCreatesPortableBundle(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/lesson", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><html><head><title>日语课程</title></head><body><p>课程正文</p><img src="/image.png"><audio src="/audio.mp3"></audio></body></html>`)
	})
	mux.HandleFunc("/image.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "image")
	})
	mux.HandleFunc("/audio.mp3", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "audio")
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	outputRoot := filepath.Join(t.TempDir(), "exports")
	service := newCollectionService(collector.Config{
		Download: fetcher.Config{},
		Batch:    fetcher.BatchConfig{Retries: -1},
	})

	response, err := service.Collect(server.URL+"/lesson", outputRoot)
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if response.Result == nil || response.Result.Page.Title != "日语课程" {
		t.Fatalf("unexpected collection result: %#v", response.Result)
	}
	if response.OutputDir == outputRoot || !strings.HasPrefix(response.OutputDir, outputRoot) {
		t.Fatalf("collection should have its own directory under output root: %q", response.OutputDir)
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
}
