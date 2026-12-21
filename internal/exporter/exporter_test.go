package exporter

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/fetcher"
	"github.com/Doupq/WebCollector/internal/parser"
)

func testResult(t *testing.T) *collector.CollectResult {
	t.Helper()
	root := t.TempDir()
	imagePath := filepath.Join(root, "images", "cover image.jpg")
	audioPath := filepath.Join(root, "audio", "lesson.mp3")
	for _, path := range []string{imagePath, audioPath} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(imagePath, []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(audioPath, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}

	return &collector.CollectResult{
		SourceURL: "https://example.com/start",
		PageURL:   "https://example.com/article",
		OutputDir: root,
		ImageDir:  filepath.Join(root, "images"),
		AudioDir:  filepath.Join(root, "audio"),
		PageDiagnostics: collector.PageDiagnostics{
			URL: "https://example.com/start", FinalURL: "https://example.com/article",
			Stage: "completed", HTTPStatusCode: 200, ContentType: "text/html; charset=utf-8",
			SizeBytes: 4096, DurationMs: 125, ParseDurationMs: 16, RedirectCount: 2, 
		},
		Page: &parser.PageData{
			URL:         "https://example.com/article",
			Title:       "示例文章 [测试]",
			Description: "网页描述",
			Text:        "这是正文内容。",
			Links:       []string{"https://example.com/next"},
			Images:      []string{"https://cdn.example.com/cover.jpg", "https://cdn.example.com/missing.jpg"},
			Audios:      []string{"https://cdn.example.com/lesson.mp3"},
			ImageDetails: []parser.ResourceContext{{
				URL: "https://cdn.example.com/cover.jpg", Name: "封面图", Description: "课程封面说明",
				Alt: "课程封面替代文本", Title: "课程封面标题", Caption: "第一课封面",
				Context: "第一课介绍与封面图片", Area: "figure", Section: "第一课", Element: "img", Position: 1,
			}},
			AudioDetails: []parser.ResourceContext{{
				URL: "https://cdn.example.com/lesson.mp3", Name: "第一课听力", Description: "日语听力练习",
				Title: "播放第一课", Context: "请先阅读课文，再播放听力。", Area: "audio-player", Section: "第一课", Element: "audio", Position: 1,
			}},
		},
		Downloads: &fetcher.BatchResult{
			Total:     4,
			Succeeded: 2,
			Failed:    1,
			Skipped:   1,
			Items: []fetcher.BatchItemResult{
				{
					Resource: fetcher.Resource{URL: "https://cdn.example.com/cover.jpg", Type: fetcher.ResourceImage},
					Status:         fetcher.BatchSucceeded,
					Attempts:       1,
					HTTPStatusCode: 200,
					DurationMs:     18,
					Download: &fetcher.DownloadResult{URL: "https://cdn.example.com/cover.jpg", Path: imagePath, FileName: "cover image.jpg", ContentType: "image/jpeg", DetectedContentType: "image/jpeg", Format: "jpeg", Size: 5, SHA256: "abc123cover", HTTPStatusCode: 200, DurationMs: 18},
				},
				{
					Resource: fetcher.Resource{URL: "https://cdn.example.com/missing.jpg", Type: fetcher.ResourceImage},
					Status:         fetcher.BatchFailed,
					Attempts:       1,
					HTTPStatusCode: 404,
					DurationMs:     12,
					Error:          "HTTP 404",
					ErrorKind:      "http_error",
				},
				{
					Resource: fetcher.Resource{URL: "https://cdn.example.com/lesson.mp3", Type: fetcher.ResourceAudio},
					Status:   fetcher.BatchSucceeded,
					Download: &fetcher.DownloadResult{URL: "https://cdn.example.com/lesson.mp3", Path: audioPath, FileName: "lesson.mp3", ContentType: "audio/mpeg", DetectedContentType: "audio/mpeg", Format: "mp3", Size: 5, SHA256: "abc123audio"},
				},
				{
					Resource: fetcher.Resource{URL: "https://cdn.example.com/cover-copy.jpg", Type: fetcher.ResourceImage},
					Status: fetcher.BatchSkipped,
					DuplicateOf: func() *int { value := 0; return &value }(),
				},
			},
		},
		StartedAt:  time.Date(2026, 12, 7, 10, 0, 0, 0, time.Local),
		FinishedAt: time.Date(2026, 12, 7, 10, 0, 5, 0, time.Local),
		Quality: collector.QualityReport{Status: "warning", Checked: 2, Passed: 1, Warnings: 1, Issues: []collector.QualityIssue{{
			ResourceURL: "https://cdn.example.com/missing.jpg", ResourceType: "image",
			Kind: "missing_file", Message: "下载记录对应的文件不存在",
			Path: filepath.Join(root, "images", "missing.jpg"),
		}}},
	}
}

func TestMarkdownIncludesPageAndResourceResults(t *testing.T) {
	result := testResult(t)
	data, err := Markdown(result)
	if err != nil {
		t.Fatalf("Markdown() error = %v", err)
	}
	content := string(data)

	for _, expected := range []string{
		"# 示例文章 \\[测试\\]",
		"## 页面采集诊断",
		"HTTP 状态码：200",
		"Content-Type：text/html; charset=utf-8",
		"响应大小：4096 bytes",
		"页面请求耗时：125 ms",
		"页面解析耗时：16 ms",
		"重定向次数：2",
		"## 正文",
		"这是正文内容。",
		"## 网页链接",
		"https://example.com/next",
		"![图片](<images/cover image.jpg>)",
		"[播放音频](<audio/lesson.mp3>)",
		"下载失败：HTTP 404",
		"尝试 1 次，耗时 18 ms，HTTP 200",
		"尝试 1 次，耗时 12 ms，HTTP 404，错误类型：http_error",
		"## 下载统计",
		"- 成功：2",
		"## 资料包完整性检查",
		"检查状态：warning",
		"已检查：2",
		"正常：1",
		"警告：1",
		"## 资源清单摘要",
		"资源总数：4",
		"成功：2",
		"失败：1",
		"已跳过：1",
		"| image | success | 封面图 | 课程封面说明 | figure | cover image.jpg | jpeg | image/jpeg | 否 | 5 bytes | abc123cover |",
		"- 名称：封面图",
		"- Alt：课程封面替代文本",
		"- Title：课程封面标题",
		"- 图片/音频标题：第一课封面",
		"- 所属章节：第一课",
		"- 名称：第一课听力",
		"- 所属区域：audio-player（元素：audio）",
		"| image | skipped | — | — | — |",
		"[missing\\_file] https://cdn.example.com/missing.jpg",
	} {
		if !strings.Contains(content, expected) {
			t.Errorf("Markdown() does not contain %q\n%s", expected, content)
		}
	}
	if strings.Contains(content, result.OutputDir) {
		t.Errorf("Markdown() contains absolute output directory: %s", content)
	}
}

func TestResourceManifestPreservesCorrectedExtensionFlag(t *testing.T) {
	result := testResult(t)
	download := result.Downloads.Items[0].Download
	download.FileName = "cover.png"
	download.Path = filepath.Join(result.ImageDir, "cover.png")
	download.ExtensionCorrected = true

	manifest := BuildResourceManifest(result)
	if len(manifest.Items) == 0 || !manifest.Items[0].ExtensionCorrected || manifest.Items[0].FileName != "cover.png" {
		t.Fatalf("resource manifest lost extension correction metadata: %+v", manifest.Items)
	}

	markdown, err := Markdown(result)
	if err != nil {
		t.Fatalf("Markdown() error = %v", err)
	}
	if !strings.Contains(string(markdown), "| image | success | 封面图 | 课程封面说明 | figure | cover.png | jpeg | image/jpeg | 是 |") {
		t.Errorf("Markdown should mark corrected extensions: %s", markdown)
	}

	data, err := JSON(result)
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	manifestJSON := decoded["resourceManifest"].(map[string]any)
	items := manifestJSON["items"].([]any)
	first := items[0].(map[string]any)
	if first["extensionCorrected"] != true || first["fileName"] != "cover.png" {
		t.Errorf("JSON manifest should preserve corrected filename metadata: %#v", first)
	}
}

func TestJSONProducesValidCollectionDocument(t *testing.T) {
	result := testResult(t)
	data, err := JSON(result)
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("JSON output is invalid: %v", err)
	}
	if decoded["sourceUrl"] != "https://example.com/start" {
		t.Errorf("sourceUrl = %v", decoded["sourceUrl"])
	}
	if decoded["outputDir"] != "." || decoded["imageDir"] != "images" || decoded["audioDir"] != "audio" {
		t.Errorf("JSON directory paths should be relative: output=%v images=%v audio=%v", decoded["outputDir"], decoded["imageDir"], decoded["audioDir"])
	}
	manifest, ok := decoded["resourceManifest"].(map[string]any)
	if !ok || manifest["total"] != float64(4) || manifest["succeeded"] != float64(2) ||
		manifest["failed"] != float64(1) || manifest["skipped"] != float64(1) {
		t.Fatalf("resource manifest summary was not preserved: %#v", decoded["resourceManifest"])
	}
	manifestItems, ok := manifest["items"].([]any)
	if !ok || len(manifestItems) != 4 {
		t.Fatalf("resource manifest items were not preserved: %#v", manifest["items"])
	}
	manifestImage, ok := manifestItems[0].(map[string]any)
	if !ok || manifestImage["type"] != "image" || manifestImage["status"] != "success" ||
		manifestImage["localPath"] != "images/cover image.jpg" || manifestImage["size"] != float64(5) ||
		manifestImage["sha256"] != "abc123cover" || manifestImage["contentType"] != "image/jpeg" || manifestImage["detectedContentType"] != "image/jpeg" || manifestImage["format"] != "jpeg" || manifestImage["extensionCorrected"] != false ||
		manifestImage["name"] != "封面图" || manifestImage["alt"] != "课程封面替代文本" ||
		manifestImage["caption"] != "第一课封面" || manifestImage["area"] != "figure" || manifestImage["position"] != float64(1) {
		t.Errorf("successful resource manifest entry is incorrect: %#v", manifestItems[0])
	}
	manifestSkipped, ok := manifestItems[3].(map[string]any)
	if !ok || manifestSkipped["status"] != "skipped" || manifestSkipped["duplicateOf"] != float64(0) {
		t.Errorf("skipped duplicate manifest entry is incorrect: %#v", manifestItems[3])
	}
	if strings.Contains(string(data), result.OutputDir) {
		t.Errorf("JSON resource manifest contains an absolute output directory")
	}
	quality, ok := decoded["quality"].(map[string]any)
	if !ok || quality["status"] != "warning" || quality["checked"] != float64(2) || quality["passed"] != float64(1) || quality["warnings"] != float64(1) {
		t.Errorf("quality report was not preserved: %#v", decoded["quality"])
	}
	pageDiagnostics, ok := decoded["pageDiagnostics"].(map[string]any)
	if !ok || pageDiagnostics["httpStatusCode"] != float64(200) || pageDiagnostics["durationMs"] != float64(125) || pageDiagnostics["parseDurationMs"] != float64(16) || pageDiagnostics["redirectCount"] != float64(2) || pageDiagnostics["finalUrl"] != "https://example.com/article" {
		t.Errorf("page diagnostics were not preserved: %#v", decoded["pageDiagnostics"])
	}
	page, ok := decoded["page"].(map[string]any)
	if !ok || page["title"] != "示例文章 [测试]" {
		t.Errorf("page title was not preserved: %#v", decoded["page"])
	}
	pageImageDetails, ok := page["imageDetails"].([]any)
	if !ok || len(pageImageDetails) != 1 || pageImageDetails[0].(map[string]any)["name"] != "封面图" {
		t.Errorf("page image context was not exported: %#v", page["imageDetails"])
	}
	pageAudioDetails, ok := page["audioDetails"].([]any)
	if !ok || len(pageAudioDetails) != 1 || pageAudioDetails[0].(map[string]any)["name"] != "第一课听力" {
		t.Errorf("page audio context was not exported: %#v", page["audioDetails"])
	}
	downloads, ok := decoded["downloads"].(map[string]any)
	if !ok || downloads["succeeded"] != float64(2) {
		t.Errorf("download summary was not preserved: %#v", decoded["downloads"])
	}
	items, ok := downloads["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("download items were not preserved: %#v", downloads["items"])
	}
	firstItem, ok := items[0].(map[string]any)
	if !ok {
		t.Fatalf("first download item has unexpected type: %#v", items[0])
	}
	download, ok := firstItem["download"].(map[string]any)
	if !ok || download["path"] != "images/cover image.jpg" {
		t.Errorf("JSON download path should be relative: %#v", firstItem["download"])
	}
	if _, exists := firstItem["duplicateOf"]; exists {
		t.Errorf("non-duplicate item should omit duplicateOf: %#v", firstItem)
	}
	if download["httpStatusCode"] != float64(200) || download["durationMs"] != float64(18) {
		t.Errorf("JSON download diagnostics were not preserved: %#v", download)
	}
	if firstItem["attempts"] != float64(1) || firstItem["durationMs"] != float64(18) {
		t.Errorf("JSON batch diagnostics were not preserved: %#v", firstItem)
	}
	failedItem, ok := items[1].(map[string]any)
	if !ok || failedItem["httpStatusCode"] != float64(404) || failedItem["errorKind"] != "http_error" {
		t.Errorf("JSON error diagnostics were not preserved: %#v", items[1])
	}
	quality, ok = decoded["quality"].(map[string]any)
	if !ok {
		t.Fatalf("quality report was not preserved: %#v", decoded["quality"])
	}
	issues, ok := quality["issues"].([]any)
	if !ok || len(issues) != 1 || issues[0].(map[string]any)["path"] != "images/missing.jpg" {
		t.Errorf("quality issue path should be portable and relative: %#v", quality["issues"])
	}
	if strings.Contains(string(data), result.OutputDir) {
		t.Errorf("JSON output contains an absolute collection directory")
	}
}

func TestSaveExportsAndDoesNotOverwrite(t *testing.T) {
	result := testResult(t)
	root := result.OutputDir

	markdownPath := filepath.Join(root, "result.md")
	if err := SaveMarkdown(result, markdownPath); err != nil {
		t.Fatalf("SaveMarkdown() error = %v", err)
	}
	markdown, err := os.ReadFile(markdownPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(markdown), "示例文章") {
		t.Fatalf("saved Markdown is incomplete: %s", markdown)
	}
	if err := SaveMarkdown(result, markdownPath); !errors.Is(err, os.ErrExist) {
		t.Errorf("SaveMarkdown() overwrite error = %v, want os.ErrExist", err)
	}

	jsonPath := filepath.Join(root, "result.json")
	if err := SaveJSON(result, jsonPath); err != nil {
		t.Fatalf("SaveJSON() error = %v", err)
	}
	jsonData, err := os.ReadFile(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(jsonData) {
		t.Fatalf("saved JSON is invalid: %s", jsonData)
	}
}

func TestSaveBundleCreatesPortableCollectionDirectory(t *testing.T) {
	result := testResult(t)
	root := result.OutputDir

	if err := SaveBundle(result); err != nil {
		t.Fatalf("SaveBundle() error = %v", err)
	}

	for _, relative := range []string{
		"index.md",
		"result.json",
		"images",
		"audio",
	} {
		info, err := os.Stat(filepath.Join(root, relative))
		if err != nil {
			t.Errorf("expected collection entry %q: %v", relative, err)
			continue
		}
		if relative == "images" || relative == "audio" {
			if !info.IsDir() {
				t.Errorf("%q should be a directory", relative)
			}
		} else if info.IsDir() {
			t.Errorf("%q should be a file", relative)
		}
	}

	markdown, err := os.ReadFile(filepath.Join(root, "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(markdown), "![图片](<images/cover image.jpg>)") {
		t.Errorf("bundle Markdown does not embed local image: %s", markdown)
	}
	if !strings.Contains(string(markdown), "[播放音频](<audio/lesson.mp3>)") {
		t.Errorf("bundle Markdown does not link local audio: %s", markdown)
	}

	if err := SaveBundle(result); !errors.Is(err, os.ErrExist) {
		t.Errorf("SaveBundle() should refuse to overwrite existing exports, got %v", err)
	}
}

func TestSaveBundleDoesNotCreatePartialMarkdownWhenJSONExists(t *testing.T) {
	result := testResult(t)
	jsonPath := filepath.Join(result.OutputDir, "result.json")
	if err := os.WriteFile(jsonPath, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := SaveBundle(result); !errors.Is(err, os.ErrExist) {
		t.Fatalf("SaveBundle() error = %v, want os.ErrExist", err)
	}
	if _, err := os.Stat(filepath.Join(result.OutputDir, "index.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("index.md should not be created after pre-existing JSON: %v", err)
	}
}

func TestWriteNewFileDoesNotExposePartialOrOverwriteExistingFiles(t *testing.T) {
	root := t.TempDir()
	outputPath := filepath.Join(root, "export.json")
	if err := os.WriteFile(outputPath, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeNewFile(outputPath, []byte("replacement")); !errors.Is(err, os.ErrExist) {
		t.Fatalf("writeNewFile() error = %v, want os.ErrExist", err)
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "existing" {
		t.Fatalf("existing export was changed: %q", data)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "export.json" {
		t.Fatalf("temporary export file was not cleaned up: %#v", entries)
	}
}

func TestExportRejectsInvalidInput(t *testing.T) {
	if _, err := Markdown(nil); !errors.Is(err, ErrInvalidResult) {
		t.Errorf("Markdown(nil) error = %v", err)
	}
	if _, err := JSON(&collector.CollectResult{}); !errors.Is(err, ErrInvalidResult) {
		t.Errorf("JSON(empty result) error = %v", err)
	}
	if err := SaveJSON(testResult(t), " "); err == nil {
		t.Error("SaveJSON() with empty path should fail")
	}
}


func TestMarkdownEscapesUntrustedMetadataAndKeepsItSingleLine(t *testing.T) {
	result := testResult(t)
	result.Page.Title = "标题\n\n## injected heading **bold**"
	result.Page.Description = "描述\r\n- injected list"
	result.Page.ImageDetails[0].Name = "封面\n\n### injected resource heading"
	result.Page.ImageDetails[0].Area = "<script>alert(1)</script>"

	data, err := Markdown(result)
	if err != nil {
		t.Fatalf("Markdown() error = %v", err)
	}
	content := string(data)

	for _, unsafe := range []string{
		"\n## injected heading",
		"\n- injected list",
		"\n### injected resource heading",
		"<script>",
		"**bold**",
	} {
		if strings.Contains(content, unsafe) {
			t.Errorf("untrusted metadata was not safely escaped (%q):\n%s", unsafe, content)
		}
	}
	for _, safe := range []string{
		"标题  \\#\\# injected heading \\*\\*bold\\*\\*",
		"描述  - injected list",
		"封面  \\#\\#\\# injected resource heading",
		"&lt;script&gt;alert(1)&lt;/script&gt;",
	} {
		if !strings.Contains(content, safe) {
			t.Errorf("escaped metadata should contain %q:\n%s", safe, content)
		}
	}
}



func TestExportRejectsResourcePathsOutsideCollectionDirectory(t *testing.T) {
	result := testResult(t)
	result.Downloads.Items[0].Download.Path = filepath.Join(filepath.Dir(result.OutputDir), "outside.jpg")
	if _, err := JSON(result); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("JSON() error = %v, want ErrInvalidResult for an escaping download path", err)
	}

	result = testResult(t)
	result.Quality.Issues[0].Path = filepath.Join(filepath.Dir(result.OutputDir), "outside.jpg")
	if _, err := Markdown(result); !errors.Is(err, ErrInvalidResult) {
		t.Fatalf("Markdown() error = %v, want ErrInvalidResult for an escaping quality path", err)
	}
}
