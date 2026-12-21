package exporter

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/fetcher"
	"github.com/Doupq/WebCollector/internal/parser"
	"github.com/Doupq/WebCollector/internal/publish"
)

var ErrInvalidResult = errors.New("invalid collection result")

// ResourceManifest is a portable, normalized index of every discovered resource.
type ResourceManifest struct {
	Total     int                     `json:"total"`
	Succeeded int                     `json:"succeeded"`
	Failed    int                     `json:"failed"`
	Canceled  int                     `json:"canceled"`
	Skipped   int                     `json:"skipped"`
	Items     []ResourceManifestItem  `json:"items"`
}

// ResourceManifestItem describes one discovered resource and its local result.
type ResourceManifestItem struct {
	Type           fetcher.ResourceType `json:"type"`
	URL            string               `json:"url"`
	Status         fetcher.BatchStatus  `json:"status"`
	LocalPath      string               `json:"localPath,omitempty"`
	FileName       string               `json:"fileName,omitempty"`
	ContentType         string               `json:"contentType,omitempty"`
	DetectedContentType string               `json:"detectedContentType,omitempty"`
	Format              string               `json:"format,omitempty"`
	ExtensionCorrected  bool                 `json:"extensionCorrected"`
	Size                int64                `json:"size,omitempty"`
	SHA256         string               `json:"sha256,omitempty"`
	Attempts       int                  `json:"attempts"`
	HTTPStatusCode int                  `json:"httpStatusCode,omitempty"`
	DurationMs     int64                `json:"durationMs"`
	ErrorKind      string               `json:"errorKind,omitempty"`
	Error          string               `json:"error,omitempty"`
	DuplicateOf    *int                 `json:"duplicateOf,omitempty"`
	Name           string               `json:"name,omitempty"`
	Description    string               `json:"description,omitempty"`
	Alt            string               `json:"alt,omitempty"`
	Title          string               `json:"title,omitempty"`
	Caption        string               `json:"caption,omitempty"`
	Context        string               `json:"context,omitempty"`
	Area           string               `json:"area,omitempty"`
	Section        string               `json:"section,omitempty"`
	Element        string               `json:"element,omitempty"`
	Position       int                  `json:"position,omitempty"`
}

// BuildResourceManifest creates a stable, portable resource list in input order.
func BuildResourceManifest(result *collector.CollectResult) ResourceManifest {
	manifest := ResourceManifest{Items: []ResourceManifestItem{}}
	if result == nil || result.Downloads == nil {
		return manifest
	}
	downloads := result.Downloads
	manifest.Total = downloads.Total
	manifest.Succeeded = downloads.Succeeded
	manifest.Failed = downloads.Failed
	manifest.Canceled = downloads.Canceled
	manifest.Skipped = downloads.Skipped
	for _, item := range downloads.Items {
		entry := ResourceManifestItem{
			Type: item.Resource.Type, URL: item.Resource.URL, Status: item.Status,
			Attempts: item.Attempts, HTTPStatusCode: item.HTTPStatusCode,
			DurationMs: item.DurationMs, ErrorKind: item.ErrorKind, Error: item.Error,
			DuplicateOf: item.DuplicateOf,
		}
		context := resourceContextFor(result.Page, item.Resource.Type, item.Resource.URL)
		entry.Name = context.Name
		entry.Description = context.Description
		entry.Alt = context.Alt
		entry.Title = context.Title
		entry.Caption = context.Caption
		entry.Context = context.Context
		entry.Area = context.Area
		entry.Section = context.Section
		entry.Element = context.Element
		entry.Position = context.Position
		if item.Download != nil {
			entry.LocalPath = relativeResourcePath(result.OutputDir, item.Download.Path)
			entry.FileName = item.Download.FileName
			entry.ContentType = item.Download.ContentType
			entry.DetectedContentType = item.Download.DetectedContentType
			entry.Format = item.Download.Format
			entry.ExtensionCorrected = item.Download.ExtensionCorrected
			entry.Size = item.Download.Size
			entry.SHA256 = item.Download.SHA256
		}
		manifest.Items = append(manifest.Items, entry)
	}
	return manifest
}

// JSON returns an indented JSON representation of a collection result.
func JSON(result *collector.CollectResult) ([]byte, error) {
	if err := validateResult(result); err != nil {
		return nil, err
	}

	exportResult := *result
	exportResult.OutputDir = "."
	if strings.TrimSpace(result.ImageDir) != "" {
		exportResult.ImageDir = relativeResourcePath(result.OutputDir, result.ImageDir)
	}
	if strings.TrimSpace(result.AudioDir) != "" {
		exportResult.AudioDir = relativeResourcePath(result.OutputDir, result.AudioDir)
	}
	quality := exportResult.Quality
	quality.Issues = append([]collector.QualityIssue(nil), result.Quality.Issues...)
	for i := range quality.Issues {
		if strings.TrimSpace(quality.Issues[i].Path) != "" {
			quality.Issues[i].Path = relativeResourcePath(result.OutputDir, quality.Issues[i].Path)
		}
	}
	exportResult.Quality = quality

	if result.Downloads != nil {
		downloads := *result.Downloads
		downloads.Items = append([]fetcher.BatchItemResult(nil), result.Downloads.Items...)
		for i := range downloads.Items {
			if downloads.Items[i].Download != nil {
				download := *downloads.Items[i].Download
				download.Path = relativeResourcePath(result.OutputDir, download.Path)
				downloads.Items[i].Download = &download
			}
		}
		exportResult.Downloads = &downloads
	}

	document := struct {
		*collector.CollectResult
		ResourceManifest ResourceManifest `json:"resourceManifest"`
	}{
		CollectResult: &exportResult,
		ResourceManifest: BuildResourceManifest(result),
	}
	data, err := json.MarshalIndent(&document, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode collection result as JSON: %w", err)
	}
	return append(data, '\n'), nil
}

// Markdown returns a readable Markdown representation of a collection result.
// Downloaded resource paths are rendered relative to the collection directory.
func Markdown(result *collector.CollectResult) ([]byte, error) {
	if err := validateResult(result); err != nil {
		return nil, err
	}

	var output bytes.Buffer
	page := result.Page

	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = result.PageURL
	}
	fmt.Fprintf(&output, "# %s\n\n", escapeMarkdown(title))
	fmt.Fprintf(&output, "- 原始网址：%s\n", escapeMarkdown(result.SourceURL))
	fmt.Fprintf(&output, "- 最终网址：%s\n", escapeMarkdown(result.PageURL))
	fmt.Fprintf(&output, "- 采集开始：%s\n", result.StartedAt.Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&output, "- 采集完成：%s\n", result.FinishedAt.Format("2006-01-02 15:04:05"))
	if strings.TrimSpace(page.Description) != "" {
		fmt.Fprintf(&output, "- 网页描述：%s\n", escapeMarkdown(page.Description))
	}

	diagnostics := result.PageDiagnostics
	output.WriteString("\n## 页面采集诊断\n\n")
	fmt.Fprintf(&output, "- 请求网址：%s\n", escapeMarkdown(diagnostics.URL))
	if diagnostics.FinalURL != "" {
		fmt.Fprintf(&output, "- 最终网址：%s\n", escapeMarkdown(diagnostics.FinalURL))
	}
	fmt.Fprintf(&output, "- 阶段：%s\n", diagnostics.Stage)
	if diagnostics.HTTPStatusCode > 0 {
		fmt.Fprintf(&output, "- HTTP 状态码：%d\n", diagnostics.HTTPStatusCode)
	}
	if diagnostics.ContentType != "" {
		fmt.Fprintf(&output, "- Content-Type：%s\n", escapeMarkdown(diagnostics.ContentType))
	}
	fmt.Fprintf(&output, "- 响应大小：%d bytes\n", diagnostics.SizeBytes)
	fmt.Fprintf(&output, "- 页面请求耗时：%d ms\n", diagnostics.DurationMs)
	fmt.Fprintf(&output, "- 页面解析耗时：%d ms\n", diagnostics.ParseDurationMs)
	fmt.Fprintf(&output, "- 重定向次数：%d\n", diagnostics.RedirectCount)
	if diagnostics.Error != "" {
		fmt.Fprintf(&output, "- 错误：%s\n", escapeMarkdown(diagnostics.Error))
	}
	if diagnostics.ErrorKind != "" {
		fmt.Fprintf(&output, "- 错误类型：%s\n", diagnostics.ErrorKind)
	}

	output.WriteString("\n## 正文\n\n")
	if strings.TrimSpace(page.Text) == "" {
		output.WriteString("（未提取到正文内容）\n")
	} else {
		output.WriteString(strings.TrimSpace(page.Text))
		output.WriteString("\n")
	}

	output.WriteString("\n## 网页链接\n\n")
	if len(page.Links) == 0 {
		output.WriteString("（无）\n")
	} else {
		for _, link := range page.Links {
			fmt.Fprintf(&output, "- %s\n", escapeMarkdown(link))
		}
	}

	writeResources(&output, result, fetcher.ResourceImage, page.Images, "图片资源")
	writeResources(&output, result, fetcher.ResourceAudio, page.Audios, "音频资源")

	output.WriteString("\n## 资料包完整性检查\n\n")
	qualityStatus := result.Quality.Status
	if qualityStatus == "" {
		qualityStatus = "未检查"
	}
	fmt.Fprintf(&output, "- 检查状态：%s\n", qualityStatus)
	fmt.Fprintf(&output, "- 已检查：%d\n", result.Quality.Checked)
	fmt.Fprintf(&output, "- 正常：%d\n", result.Quality.Passed)
	fmt.Fprintf(&output, "- 警告：%d\n", result.Quality.Warnings)
	for _, issue := range result.Quality.Issues {
		fmt.Fprintf(&output, "- [%s] %s：%s\n", escapeMarkdown(issue.Kind), escapeMarkdown(issue.ResourceURL), escapeMarkdown(issue.Message))
	}

	manifest := BuildResourceManifest(result)
	output.WriteString("\n## 资源清单摘要\n\n")
	fmt.Fprintf(&output, "- 资源总数：%d\n", manifest.Total)
	fmt.Fprintf(&output, "- 成功：%d\n", manifest.Succeeded)
	fmt.Fprintf(&output, "- 失败：%d\n", manifest.Failed)
	fmt.Fprintf(&output, "- 已取消：%d\n", manifest.Canceled)
	fmt.Fprintf(&output, "- 已跳过：%d\n", manifest.Skipped)
	if len(manifest.Items) > 0 {
		output.WriteString("\n| 类型 | 状态 | 名称 | 说明 | 区域 | 文件名 | 格式 | 检测 MIME | 扩展名修正 | 大小 | SHA256 |\n|---|---|---|---|---|---|---|---|---|---:|---|\n")
		for _, item := range manifest.Items {
			name := item.FileName
			if name == "" { name = "—" }
			resourceName := item.Name
			if resourceName == "" { resourceName = "—" }
			description := item.Description
			if description == "" { description = item.Caption }
			if description == "" { description = "—" }
			area := item.Area
			if area == "" { area = "—" }
			size := "—"
			if item.Size > 0 { size = fmt.Sprintf("%d bytes", item.Size) }
			format := item.Format
			if format == "" { format = "—" }
			detectedType := item.DetectedContentType
			if detectedType == "" { detectedType = "—" }
			corrected := "否"
			if item.ExtensionCorrected { corrected = "是" }
			checksum := item.SHA256
			if checksum == "" { checksum = "—" } else if len(checksum) > 12 { checksum = checksum[:12] + "…" }
			fmt.Fprintf(&output, "| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
				item.Type, item.Status, escapeMarkdownCell(resourceName), escapeMarkdownCell(description),
				escapeMarkdownCell(area), escapeMarkdownCell(name), format, detectedType, corrected, size, checksum)
		}
	}

	if result.Downloads != nil {
		fmt.Fprintf(&output, "\n## 下载统计\n\n")
		fmt.Fprintf(&output, "- 总数：%d\n", result.Downloads.Total)
		fmt.Fprintf(&output, "- 成功：%d\n", result.Downloads.Succeeded)
		fmt.Fprintf(&output, "- 失败：%d\n", result.Downloads.Failed)
		fmt.Fprintf(&output, "- 已取消：%d\n", result.Downloads.Canceled)
		fmt.Fprintf(&output, "- 已跳过：%d\n", result.Downloads.Skipped)
	}

	return []byte(output.String()), nil
}

// SaveJSON writes a JSON export without overwriting an existing file.
func SaveJSON(result *collector.CollectResult, outputPath string) error {
	data, err := JSON(result)
	if err != nil {
		return err
	}
	return writeNewFile(outputPath, data)
}

// SaveMarkdown writes a Markdown export without overwriting an existing file.
func SaveMarkdown(result *collector.CollectResult, outputPath string) error {
	data, err := Markdown(result)
	if err != nil {
		return err
	}
	return writeNewFile(outputPath, data)
}

// SaveBundle writes result.json first and index.md last as the bundle completion marker.
// It refuses to overwrite either file and removes result.json if Markdown publication fails.
func SaveBundle(result *collector.CollectResult) error {
	if err := validateResult(result); err != nil {
		return err
	}
	if err := os.MkdirAll(result.OutputDir, 0o755); err != nil {
		return fmt.Errorf("create collection output directory: %w", err)
	}
	for _, dir := range []string{result.ImageDir, result.AudioDir} {
		if strings.TrimSpace(dir) != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return fmt.Errorf("create resource directory %q: %w", dir, err)
			}
		}
	}

	markdownPath := filepath.Join(result.OutputDir, "index.md")
	jsonPath := filepath.Join(result.OutputDir, "result.json")
	if _, err := os.Lstat(markdownPath); err == nil {
		return fmt.Errorf("create export file %q: %w", markdownPath, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check export file %q: %w", markdownPath, err)
	}
	if _, err := os.Lstat(jsonPath); err == nil {
		return fmt.Errorf("create export file %q: %w", jsonPath, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("check export file %q: %w", jsonPath, err)
	}

	if err := SaveJSON(result, jsonPath); err != nil {
		return err
	}
	if err := SaveMarkdown(result, markdownPath); err != nil {
		if cleanupErr := os.Remove(jsonPath); cleanupErr != nil && !errors.Is(cleanupErr, os.ErrNotExist) {
			return fmt.Errorf("%w; remove incomplete JSON export %q: %v", err, jsonPath, cleanupErr)
		}
		return err
	}
	return nil
}

func validateResult(result *collector.CollectResult) error {
	if result == nil || result.Page == nil {
		return ErrInvalidResult
	}
	if strings.TrimSpace(result.OutputDir) == "" {
		return fmt.Errorf("%w: output directory is empty", ErrInvalidResult)
	}
	for label, path := range map[string]string{"image directory": result.ImageDir, "audio directory": result.AudioDir} {
		if strings.TrimSpace(path) == "" {
			continue
		}
		if err := validateContainedPath(result.OutputDir, path); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrInvalidResult, label, err)
		}
	}
	if result.Downloads != nil {
		for index, item := range result.Downloads.Items {
			if item.Download == nil || strings.TrimSpace(item.Download.Path) == "" {
				continue
			}
			if err := validateContainedPath(result.OutputDir, item.Download.Path); err != nil {
				return fmt.Errorf("%w: download item %d path: %v", ErrInvalidResult, index, err)
			}
		}
	}
	for index, issue := range result.Quality.Issues {
		if strings.TrimSpace(issue.Path) == "" {
			continue
		}
		if err := validateContainedPath(result.OutputDir, issue.Path); err != nil {
			return fmt.Errorf("%w: quality issue %d path: %v", ErrInvalidResult, index, err)
		}
	}
	return nil
}

// validateContainedPath rejects absolute or relative resource paths that escape
// the collection directory. Exported links must never silently degrade to a
// basename when their source path is outside the bundle.
func validateContainedPath(outputDir, resourcePath string) error {
	root, err := filepath.Abs(filepath.Clean(outputDir))
	if err != nil {
		return fmt.Errorf("resolve collection directory: %w", err)
	}
	candidate, err := filepath.Abs(filepath.Clean(resourcePath))
	if err != nil {
		return fmt.Errorf("resolve resource path: %w", err)
	}
	relative, err := filepath.Rel(root, candidate)
	if err != nil {
		return fmt.Errorf("compare resource path: %w", err)
	}
	if relative == "." || relative == ".." || filepath.IsAbs(relative) || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("resource path %q is outside collection directory", resourcePath)
	}
	return nil
}

func writeResources(output *bytes.Buffer, result *collector.CollectResult, resourceType fetcher.ResourceType, urls []string, heading string) {
	fmt.Fprintf(output, "\n## %s\n\n", heading)
	if len(urls) == 0 {
		output.WriteString("（无）\n")
		return
	}

	downloads := make(map[string]fetcher.BatchItemResult, len(urls))
	if result.Downloads != nil {
		for _, item := range result.Downloads.Items {
			if item.Resource.Type == resourceType {
				downloads[item.Resource.URL] = item
			}
		}
	}

	for _, resourceURL := range urls {
		context := resourceContextFor(result.Page, resourceType, resourceURL)
		item, exists := downloads[resourceURL]
		if !exists {
			fmt.Fprintf(output, "- %s（未下载）\n", escapeMarkdown(resourceURL))
			writeResourceContext(output, context)
			continue
		}

		switch item.Status {
		case fetcher.BatchSucceeded:
			if item.Download == nil {
				fmt.Fprintf(output, "- %s（下载成功，但缺少文件信息）\n", escapeMarkdown(resourceURL))
				writeResourceContext(output, context)
				continue
			}
			relativePath := relativeResourcePath(result.OutputDir, item.Download.Path)
			switch resourceType {
			case fetcher.ResourceImage:
				fmt.Fprintf(output, "- ![图片](<%s>)（下载成功）\n", relativePath)
			case fetcher.ResourceAudio:
				fmt.Fprintf(output, "- [播放音频](<%s>)（下载成功）\n", relativePath)
			default:
				fmt.Fprintf(output, "- %s（下载成功）\n", relativePath)
			}
			fmt.Fprintf(output, "  - 来源：%s\n", escapeMarkdown(resourceURL))
		case fetcher.BatchSkipped:
			if item.DuplicateOf != nil {
				fmt.Fprintf(output, "- %s（重复资源，已跳过；首次索引：%d）\n", escapeMarkdown(resourceURL), *item.DuplicateOf)
			} else {
				fmt.Fprintf(output, "- %s（已跳过）\n", escapeMarkdown(resourceURL))
			}
		case fetcher.BatchCanceled:
			fmt.Fprintf(output, "- %s（已取消）\n", escapeMarkdown(resourceURL))
		default:
			fmt.Fprintf(output, "- %s（下载失败：%s）\n", escapeMarkdown(resourceURL), escapeMarkdown(item.Error))
		}
		writeResourceContext(output, context)
		writeItemDiagnostics(output, item)
	}
}

func resourceContextFor(page *parser.PageData, resourceType fetcher.ResourceType, resourceURL string) parser.ResourceContext {
	if page == nil {
		return parser.ResourceContext{}
	}
	details := page.ImageDetails
	if resourceType == fetcher.ResourceAudio {
		details = page.AudioDetails
	}
	for _, detail := range details {
		if detail.URL == resourceURL {
			return detail
		}
	}
	return parser.ResourceContext{URL: resourceURL}
}

func writeResourceContext(output *bytes.Buffer, detail parser.ResourceContext) {
	if detail.Name != "" {
		fmt.Fprintf(output, "  - 名称：%s\n", escapeMarkdown(detail.Name))
	}
	if detail.Alt != "" {
		fmt.Fprintf(output, "  - Alt：%s\n", escapeMarkdown(detail.Alt))
	}
	if detail.Title != "" {
		fmt.Fprintf(output, "  - Title：%s\n", escapeMarkdown(detail.Title))
	}
	if detail.Description != "" {
		fmt.Fprintf(output, "  - 说明：%s\n", escapeMarkdown(detail.Description))
	}
	if detail.Caption != "" && detail.Caption != detail.Description {
		fmt.Fprintf(output, "  - 图片/音频标题：%s\n", escapeMarkdown(detail.Caption))
	}
	if detail.Section != "" {
		fmt.Fprintf(output, "  - 所属章节：%s\n", escapeMarkdown(detail.Section))
	}
	if detail.Area != "" || detail.Element != "" {
		fmt.Fprintf(output, "  - 所属区域：%s（元素：%s）\n", escapeMarkdown(detail.Area), escapeMarkdown(detail.Element))
	}
	if detail.Context != "" {
		fmt.Fprintf(output, "  - 周围内容：%s\n", escapeMarkdown(detail.Context))
	}
	if detail.Position > 0 {
		fmt.Fprintf(output, "  - 页面资源位置：第 %d 项\n", detail.Position)
	}
}

func escapeMarkdownCell(value string) string {
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return escapeMarkdown(value)
}

func writeItemDiagnostics(output *bytes.Buffer, item fetcher.BatchItemResult) {
	if item.Attempts == 0 && item.DurationMs == 0 && item.HTTPStatusCode == 0 && item.ErrorKind == "" {
		return
	}
	fmt.Fprintf(output, "  - 诊断：尝试 %d 次，耗时 %d ms", item.Attempts, item.DurationMs)
	if item.HTTPStatusCode > 0 {
		fmt.Fprintf(output, "，HTTP %d", item.HTTPStatusCode)
	}
	if item.ErrorKind != "" {
		fmt.Fprintf(output, "，错误类型：%s", item.ErrorKind)
	}
	output.WriteString("\n")
}

func relativeResourcePath(outputDir, resourcePath string) string {
	if strings.TrimSpace(resourcePath) == "" {
		return filepath.Base(resourcePath)
	}
	absoluteRoot, rootErr := filepath.Abs(outputDir)
	absoluteFile, fileErr := filepath.Abs(resourcePath)
	if rootErr != nil || fileErr != nil {
		return filepath.Base(resourcePath)
	}
	relative, err := filepath.Rel(absoluteRoot, absoluteFile)
	if err != nil || relative == "." || relative == ".." ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return filepath.Base(resourcePath)
	}
	return filepath.ToSlash(relative)
}

func escapeMarkdown(value string) string {
	value = strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(value)
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"\\", "\\\\",
		"[", "\\[",
		"]", "\\]",
		"|", "\\|",
		"*", "\\*",
		"_", "\\_",
		"`", "\\`",
		"~", "\\~",
		"#", "\\#",
	)
	return replacer.Replace(value)
}

func writeNewFile(outputPath string, data []byte) error {
	outputPath = strings.TrimSpace(outputPath)
	if outputPath == "" {
		return errors.New("export output path is empty")
	}

	temp, err := os.CreateTemp(filepath.Dir(outputPath), ".webcollector-export-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary export file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)

	if err := temp.Chmod(0o644); err != nil {
		_ = temp.Close()
		return fmt.Errorf("set export file permissions: %w", err)
	}
	written, writeErr := temp.Write(data)
	if writeErr == nil && written != len(data) {
		writeErr = fmt.Errorf("short write: wrote %d of %d bytes", written, len(data))
	}
	if writeErr != nil {
		_ = temp.Close()
		return fmt.Errorf("write temporary export file: %w", writeErr)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("flush temporary export file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close temporary export file: %w", err)
	}

	// A same-directory atomic no-replace rename publishes the complete file.
	// Unlike hard links, this also works on filesystems such as exFAT that do
	// not support hard-link creation.
	if err := publish.File(tempPath, outputPath); err != nil {
		return fmt.Errorf("publish export file %q: %w", outputPath, err)
	}
	return nil
}
