package fetcher

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDownloadSuccessAndCollision(t *testing.T) {
	body := "audio-data"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("请求方法错误: got=%s", r.Method)
		}
		if r.UserAgent() != defaultAgent {
			t.Errorf("User-Agent 错误: got=%q", r.UserAgent())
		}
		w.Header().Set("Content-Type", "audio/mpeg; charset=binary")
		w.Header().Set("Content-Disposition", `attachment; filename="lesson.mp3"`)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	dir := t.TempDir()
	downloader := New(Config{})
	first, err := downloader.Download(context.Background(), server.URL+"/audio", dir)
	if err != nil {
		t.Fatalf("首次下载失败: %v", err)
	}

	if first.FileName != "lesson.mp3" {
		t.Fatalf("文件名错误: got=%q", first.FileName)
	}
	if first.ContentType != "audio/mpeg" {
		t.Fatalf("Content-Type 错误: got=%q", first.ContentType)
	}
	if first.Size != int64(len(body)) {
		t.Fatalf("文件大小错误: got=%d", first.Size)
	}
	expectedHash := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	if first.SHA256 != expectedHash {
		t.Fatalf("SHA256 错误: got=%q want=%q", first.SHA256, expectedHash)
	}
	if data, err := os.ReadFile(first.Path); err != nil || string(data) != body {
		t.Fatalf("下载文件内容错误: data=%q err=%v", data, err)
	}

	second, err := downloader.Download(context.Background(), server.URL+"/audio", dir)
	if err != nil {
		t.Fatalf("重复下载失败: %v", err)
	}
	if second.FileName != "lesson (1).mp3" {
		t.Fatalf("重复文件名错误: got=%q", second.FileName)
	}
	if first.Path == second.Path {
		t.Fatal("重复下载覆盖了原文件")
	}
}

func TestDownloadRejectsInvalidURL(t *testing.T) {
	downloader := New(Config{})
	invalidURLs := []string{
		"",
		"javascript:alert(1)",
		"file:///tmp/audio.mp3",
		"//example.com/audio.mp3",
		"https:///missing-host.mp3",
	}

	for _, rawURL := range invalidURLs {
		t.Run(rawURL, func(t *testing.T) {
			_, err := downloader.Download(context.Background(), rawURL, t.TempDir())
			if err == nil {
				t.Fatal("预期拒绝无效 URL，但下载成功")
			}
			if !strings.Contains(err.Error(), ErrInvalidURL.Error()) {
				t.Fatalf("错误类型不正确: %v", err)
			}
		})
	}
}

func TestDownloadRejectsHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer server.Close()

	_, err := New(Config{}).Download(context.Background(), server.URL, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("预期返回 HTTP 404 错误，实际: %v", err)
	}
}

func TestDownloadEnforcesStreamingSizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "123456789")
	}))
	defer server.Close()

	dir := t.TempDir()
	downloader := New(Config{MaxBytes: 4})
	_, err := downloader.Download(context.Background(), server.URL+"/large.bin", dir)
	if err == nil || !strings.Contains(err.Error(), ErrTooLarge.Error()) {
		t.Fatalf("预期返回文件过大错误，实际: %v", err)
	}

	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatalf("读取下载目录失败: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("超限下载留下了临时文件: %#v", entries)
	}
}

func TestDownloadSanitizesFileName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="../../evil?.mp3"`)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = io.WriteString(w, "audio")
	}))
	defer server.Close()

	result, err := New(Config{}).Download(context.Background(), server.URL, t.TempDir())
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if result.FileName != "evil_.mp3" {
		t.Fatalf("文件名未正确清理: got=%q", result.FileName)
	}
	if filepath.Dir(result.Path) == ".." {
		t.Fatalf("文件被写入目标目录之外: %q", result.Path)
	}
}

func TestDownloadInfersExtensionFromContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "png-data")
	}))
	defer server.Close()

	result, err := New(Config{}).Download(context.Background(), server.URL+"/download", t.TempDir())
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if result.FileName != "download.png" {
		t.Fatalf("未根据 Content-Type 补充扩展名: got=%q", result.FileName)
	}
}
