package fetcher

import (
	"errors"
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
	"unicode/utf8"
)

func newTestDownloader(config Config) *Downloader {
	config.HTTPClient = &http.Client{Timeout: config.Timeout}
	return New(config)
}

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
	downloader := newTestDownloader(Config{})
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
	if first.HTTPStatusCode != http.StatusOK {
		t.Fatalf("HTTP 状态码未记录: got=%d", first.HTTPStatusCode)
	}
	if first.DurationMs < 0 {
		t.Fatalf("下载耗时不能为负数: %d", first.DurationMs)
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
	downloader := newTestDownloader(Config{})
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

	_, err := newTestDownloader(Config{}).Download(context.Background(), server.URL, t.TempDir())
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
	downloader := newTestDownloader(Config{MaxBytes: 4})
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

	result, err := newTestDownloader(Config{}).Download(context.Background(), server.URL, t.TempDir())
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

	result, err := newTestDownloader(Config{}).Download(context.Background(), server.URL+"/download", t.TempDir())
	if err != nil {
		t.Fatalf("下载失败: %v", err)
	}
	if result.FileName != "download.png" {
		t.Fatalf("未根据 Content-Type 补充扩展名: got=%q", result.FileName)
	}
}


func TestValidateDownloadedContentRecognizesCommonFormats(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		expected    ResourceType
		data        []byte
	}{
		{"PNG", "image/png", ResourceImage, []byte("\x89PNG\r\n\x1a\n")},
		{"JPEG", "image/jpeg", ResourceImage, []byte{0xff, 0xd8, 0xff, 0xe0}},
		{"GIF", "image/gif", ResourceImage, []byte("GIF89a")},
		{"WebP", "image/webp", ResourceImage, []byte("RIFFxxxxWEBP")},
		{"BMP", "image/bmp", ResourceImage, []byte("BMxxxx")},
		{"AVIF", "image/avif", ResourceImage, []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f', 0, 0, 0, 0, 'm', 'i', 'f', '1', 'a', 'v', 'i', 'f'}},
		{"SVG", "image/svg+xml", ResourceImage, []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")},
		{"MP3 ID3", "audio/mpeg", ResourceAudio, []byte("ID3\x04\x00\x00")},
		{"MP3 frame", "audio/mpeg", ResourceAudio, []byte{0xff, 0xfb, 0x90, 0x64}},
		{"WAV", "audio/wav", ResourceAudio, []byte("RIFFxxxxWAVE")},
		{"Ogg", "audio/ogg", ResourceAudio, []byte("OggSxxxx")},
		{"FLAC", "audio/flac", ResourceAudio, []byte("fLaCxxxx")},
		{"M4A", "audio/mp4", ResourceAudio, []byte("xxxxftypM4A ")},
		{"generic MIME with PNG signature", "application/octet-stream", ResourceImage, []byte("\x89PNG\r\n\x1a\n")},
		{"missing MIME with MP3 signature", "", ResourceAudio, []byte("ID3\x04\x00\x00")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			filePath := filepath.Join(t.TempDir(), "resource.bin")
			if err := os.WriteFile(filePath, test.data, 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			if err := validateDownloadedContent(filePath, test.contentType, test.expected); err != nil {
				t.Fatalf("valid resource rejected: %v", err)
			}
		})
	}
}

func TestValidateDownloadedContentRejectsInvalidContent(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		expected    ResourceType
		data        []byte
	}{
		{"HTML returned as image", "text/html", ResourceImage, []byte("<html><body>not an image</body></html>")},
		{"HTML returned as audio", "text/html", ResourceAudio, []byte("<!doctype html><html></html>")},
		{"image MIME with HTML body", "image/png", ResourceImage, []byte("<html>proxy error</html>")},
		{"audio MIME with image body", "audio/mpeg", ResourceAudio, []byte("\x89PNG\r\n\x1a\n")},
		{"video MP4 returned as audio", "audio/mp4", ResourceAudio, []byte("xxxxftypmp42")},
		{"audio MIME with plain text", "audio/mpeg", ResourceAudio, []byte("this is not audio")},
		{"image MIME with audio body", "image/jpeg", ResourceImage, []byte("ID3\x04\x00\x00")},
		{"empty image", "image/png", ResourceImage, nil},
		{"empty audio", "audio/mpeg", ResourceAudio, nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			filePath := filepath.Join(t.TempDir(), "resource.bin")
			if err := os.WriteFile(filePath, test.data, 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			err := validateDownloadedContent(filePath, test.contentType, test.expected)
			if !strings.Contains(fmt.Sprint(err), ErrInvalidResourceContent.Error()) {
				t.Fatalf("expected invalid resource content error, got: %v", err)
			}
		})
	}
}

func TestDownloadResourceRemovesInvalidTemporaryFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "<html>upstream error</html>")
	}))
	defer server.Close()

	dir := t.TempDir()
	_, err := newTestDownloader(Config{}).DownloadResource(context.Background(), server.URL+"/image.png", dir, ResourceImage)
	if err == nil || !strings.Contains(err.Error(), ErrInvalidResourceContent.Error()) {
		t.Fatalf("expected content validation error, got: %v", err)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatalf("read destination directory: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid download left a temporary or final file: %#v", entries)
	}
}

func TestDownloadResourceDetectsFormatAndCorrectsExtension(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// The URL and HTTP header claim JPEG, but the downloaded bytes are PNG.
		w.Header().Set("Content-Type", "image/jpeg; charset=binary")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nvalid-png"))
	}))
	defer server.Close()

	dir := t.TempDir()
	result, err := newTestDownloader(Config{}).DownloadResource(context.Background(), server.URL+"/cover.jpg", dir, ResourceImage)
	if err != nil {
		t.Fatalf("DownloadResource() error = %v", err)
	}
	if result.FileName != "cover.png" {
		t.Fatalf("filename should follow detected bytes, got %q", result.FileName)
	}
	if result.ContentType != "image/jpeg" {
		t.Fatalf("declared Content-Type should be preserved, got %q", result.ContentType)
	}
	if result.DetectedContentType != "image/png" || result.Format != "png" {
		t.Fatalf("detected media metadata mismatch: %+v", result)
	}
	if !result.ExtensionCorrected {
		t.Fatal("extension correction should be recorded")
	}
	if _, err := os.Stat(filepath.Join(dir, "cover.png")); err != nil {
		t.Fatalf("corrected file was not saved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cover.jpg")); !os.IsNotExist(err) {
		t.Fatalf("misleading extension should not remain: err=%v", err)
	}
}

func TestDownloadResourceUsesSignatureWhenContentTypeIsIncorrectAndAddsExtension(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nvalid-png"))
	}))
	defer server.Close()

	dir := t.TempDir()
	result, err := newTestDownloader(Config{}).DownloadResource(context.Background(), server.URL+"/asset", dir, ResourceImage)
	if err != nil {
		t.Fatalf("DownloadResource() should trust a valid image signature: %v", err)
	}
	if result.ContentType != "audio/mpeg" {
		t.Fatalf("server Content-Type should be preserved for diagnostics, got %q", result.ContentType)
	}
	if result.DetectedContentType != "image/png" || result.Format != "png" {
		t.Fatalf("detected format should follow file bytes, got %+v", result)
	}
	if result.FileName != "asset.png" || !result.ExtensionCorrected {
		t.Fatalf("extensionless URL should receive the detected extension, got filename=%q corrected=%v", result.FileName, result.ExtensionCorrected)
	}
	if _, err := os.Stat(filepath.Join(dir, "asset.png")); err != nil {
		t.Fatalf("detected-format file was not saved: %v", err)
	}
}

func TestDownloadResourceRejectsUnknownSignatureDespiteMediaContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "not-a-real-image")
	}))
	defer server.Close()

	dir := t.TempDir()
	_, err := newTestDownloader(Config{}).DownloadResource(context.Background(), server.URL+"/asset.png", dir, ResourceImage)
	if err == nil || !strings.Contains(err.Error(), ErrInvalidResourceContent.Error()) {
		t.Fatalf("unknown file signature should be rejected, got %v", err)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatalf("read destination directory: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected resource left files behind: %#v", entries)
	}
}

func TestDetectMediaMetadataRecognizesSupportedFormats(t *testing.T) {
	tests := []struct {
		name, contentType, format, extension string
		data                                []byte
	}{
		{"PNG", "image/png", "png", ".png", []byte("\x89PNG\r\n\x1a\n")},
		{"JPEG", "image/jpeg", "jpeg", ".jpg", []byte{0xff, 0xd8, 0xff, 0xe0}},
		{"GIF", "image/gif", "gif", ".gif", []byte("GIF89a")},
		{"WebP", "image/webp", "webp", ".webp", []byte("RIFFxxxxWEBP")},
		{"BMP", "image/bmp", "bmp", ".bmp", []byte("BMxxxx")},
		{"AVIF", "image/avif", "avif", ".avif", []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f', 0, 0, 0, 0, 'm', 'i', 'f', '1', 'a', 'v', 'i', 'f'}},
		{"AVIF compatible brand", "image/avif", "avif", ".avif", []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'm', 'i', 'f', '1', 0, 0, 0, 0, 'm', 'i', 'f', '1', 'a', 'v', 'i', 'f'}},
		{"SVG", "image/svg+xml", "svg", ".svg", []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")},
		{"MP3", "audio/mpeg", "mp3", ".mp3", []byte("ID3\x04\x00\x00")},
		{"WAV", "audio/wav", "wav", ".wav", []byte("RIFFxxxxWAVE")},
		{"Ogg", "audio/ogg", "ogg", ".ogg", []byte("OggSxxxx")},
		{"FLAC", "audio/flac", "flac", ".flac", []byte("fLaCxxxx")},
		{"M4A", "audio/mp4", "m4a", ".m4a", []byte("xxxxftypM4A ")},
		{"M4B audiobook", "audio/mp4", "m4b", ".m4b", []byte("xxxxftypM4B ")},
		{"M4P protected audio", "audio/mp4", "m4p", ".m4p", []byte("xxxxftypM4P ")},
		{"Generic MP4", "video/mp4", "mp4", ".mp4", []byte("xxxxftypmp42")},
		{"M4V video", "video/mp4", "mp4", ".mp4", []byte("xxxxftypM4V ")},
		{"AAC", "audio/aac", "aac", ".aac", []byte{0xff, 0xf1, 0x50, 0x80}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			filePath := filepath.Join(t.TempDir(), "resource.bin")
			if err := os.WriteFile(filePath, test.data, 0o600); err != nil {
				t.Fatal(err)
			}
			contentType, format, extension, err := detectMediaMetadata(filePath)
			if err != nil {
				t.Fatal(err)
			}
			if contentType != test.contentType || format != test.format || extension != test.extension {
				t.Fatalf("metadata = (%q, %q, %q), want (%q, %q, %q)", contentType, format, extension, test.contentType, test.format, test.extension)
			}
		})
	}
}

func TestReconcileFileExtension(t *testing.T) {
	tests := []struct {
		name, extension, want string
		corrected             bool
	}{
		{"cover.jpg", ".png", "cover.png", true},
		{"cover.png", ".png", "cover.png", false},
		{"cover", ".webp", "cover.webp", true},
	}
	for _, test := range tests {
		got, corrected := reconcileFileExtension(test.name, test.extension)
		if got != test.want || corrected != test.corrected {
			t.Errorf("reconcileFileExtension(%q, %q) = (%q, %v), want (%q, %v)", test.name, test.extension, got, corrected, test.want, test.corrected)
		}
	}
}

func TestSanitizeFileNameLimitsLengthAndPreservesExtension(t *testing.T) {
	longASCII := strings.Repeat("a", 500) + ".jpg"
	got := sanitizeFileName(longASCII)
	if len(got) > 180 || filepath.Ext(got) != ".jpg" {
		t.Fatalf("long filename was not safely limited: bytes=%d name=%q", len(got), got)
	}

	longUnicode := strings.Repeat("日", 100) + ".png"
	got = sanitizeFileName(longUnicode)
	if len(got) > 180 || filepath.Ext(got) != ".png" || !utf8.ValidString(got) {
		t.Fatalf("Unicode filename was truncated unsafely: bytes=%d name=%q", len(got), got)
	}

	withoutExtension := sanitizeFileName(strings.Repeat("b", 180))
	got = addExtension(withoutExtension, "image/png")
	if len(got) > 180 || filepath.Ext(got) != ".png" {
		t.Fatalf("extension addition exceeded filename limit: bytes=%d name=%q", len(got), got)
	}
}

func TestSaveWithoutOverwriteKeepsCollisionSuffixWithinFilenameLimit(t *testing.T) {
	dir := t.TempDir()
	fileName := strings.Repeat("a", 176) + ".png"
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	tempPath := filepath.Join(t.TempDir(), "download.part")
	if err := os.WriteFile(tempPath, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}

	savedPath, err := saveWithoutOverwrite(tempPath, dir, fileName)
	if err != nil {
		t.Fatalf("saveWithoutOverwrite() error = %v", err)
	}
	if got := filepath.Base(savedPath); len(got) > 180 || filepath.Ext(got) != ".png" {
		t.Fatalf("collision filename exceeded limit or lost extension: %d bytes, %q", len(got), got)
	}
}

func TestSaveWithoutOverwriteAtomicallyMovesTemporaryFile(t *testing.T) {
	destDir := t.TempDir()
	tempDir := t.TempDir()
	tempPath := filepath.Join(tempDir, "download.part")
	want := []byte("complete downloaded content")
	if err := os.WriteFile(tempPath, want, 0o600); err != nil {
		t.Fatal(err)
	}

	savedPath, err := saveWithoutOverwrite(tempPath, destDir, "resource.bin")
	if err != nil {
		t.Fatalf("saveWithoutOverwrite() error = %v", err)
	}
	got, err := os.ReadFile(savedPath)
	if err != nil || string(got) != string(want) {
		t.Fatalf("published file = %q, error = %v", got, err)
	}
	if _, err := os.Stat(tempPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary source should be moved, stat error = %v", err)
	}
	entries, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "resource.bin" {
		t.Fatalf("unexpected destination entries after publication: %#v", entries)
	}
}

func TestSecureDownloaderRejectsPrivateAndMetadataAddresses(t *testing.T) {
	for _, rawURL := range []string{
		"http://127.0.0.1/private",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/",
	} {
		_, err := New(Config{}).Download(context.Background(), rawURL, t.TempDir())
		if err == nil {
			t.Errorf("expected private target %q to be rejected", rawURL)
		}
	}
}

