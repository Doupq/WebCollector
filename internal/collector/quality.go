package collector

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Doupq/WebCollector/internal/fetcher"
)

// QualityReport summarizes post-download checks for saved resource files.
type QualityReport struct {
	Status   string         `json:"status"`
	Checked  int            `json:"checked"`
	Passed   int            `json:"passed"`
	Warnings int            `json:"warnings"`
	Issues   []QualityIssue `json:"issues,omitempty"`
}

// QualityIssue describes one resource that did not pass a local-file check.
type QualityIssue struct {
	ResourceURL string `json:"resourceUrl"`
	ResourceType string `json:"resourceType"`
	Path        string `json:"path,omitempty"`
	Kind        string `json:"kind"`
	Message     string `json:"message"`
}

// CheckResourceQuality verifies that every successful download exists locally
// and matches its recorded size and SHA256 digest.
func CheckResourceQuality(outputDir string, downloads *fetcher.BatchResult) QualityReport {
	report := QualityReport{Status: "passed", Issues: []QualityIssue{}}
	if downloads == nil {
		return report
	}

	root, rootErr := filepath.Abs(filepath.Clean(outputDir))
	resolvedRoot := root
	if rootErr == nil {
		resolvedRoot, rootErr = filepath.EvalSymlinks(root)
	}
	for _, item := range downloads.Items {
		if item.Status != fetcher.BatchSucceeded {
			continue
		}
		report.Checked++
		addIssue := func(kind, message, path string) {
			report.Warnings++
			report.Issues = append(report.Issues, QualityIssue{
				ResourceURL: item.Resource.URL,
				ResourceType: string(item.Resource.Type),
				Path: path,
				Kind: kind,
				Message: message,
			})
		}

		if item.Download == nil {
			addIssue("missing_metadata", "下载结果缺少本地文件信息", "")
			continue
		}
		filePath := strings.TrimSpace(item.Download.Path)
		if filePath == "" {
			addIssue("missing_path", "下载结果未记录文件路径", "")
			continue
		}
		if rootErr != nil {
			addIssue("invalid_output_dir", fmt.Sprintf("无法解析资料包目录：%v", rootErr), filePath)
			continue
		}

		absolutePath, err := filepath.Abs(filepath.Clean(filePath))
		if err != nil {
			addIssue("invalid_path", fmt.Sprintf("无法解析文件路径：%v", err), filePath)
			continue
		}
		relative, err := filepath.Rel(root, absolutePath)
		if err != nil || relative == "." || relative == ".." ||
			strings.HasPrefix(relative, ".."+string(filepath.Separator)) ||
			filepath.IsAbs(relative) {
			addIssue("outside_output_dir", "资源文件不在本次资料包目录内", filePath)
			continue
		}

		resolvedPath, err := filepath.EvalSymlinks(absolutePath)
		if err != nil {
			if os.IsNotExist(err) {
				addIssue("missing_file", "下载记录对应的文件不存在", filePath)
			} else {
				addIssue("file_access_error", fmt.Sprintf("无法解析资源路径：%v", err), filePath)
			}
			continue
		}
		resolvedRelative, err := filepath.Rel(resolvedRoot, resolvedPath)
		if err != nil || resolvedRelative == "." || resolvedRelative == ".." ||
			strings.HasPrefix(resolvedRelative, ".."+string(filepath.Separator)) ||
			filepath.IsAbs(resolvedRelative) {
			addIssue("outside_output_dir", "资源文件通过符号链接指向资料包目录之外", filePath)
			continue
		}

		info, err := os.Stat(resolvedPath)
		if err != nil {
			if os.IsNotExist(err) {
				addIssue("missing_file", "下载记录对应的文件不存在", filePath)
			} else {
				addIssue("file_access_error", fmt.Sprintf("无法读取文件信息：%v", err), filePath)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			addIssue("not_regular_file", "资源路径不是普通文件", filePath)
			continue
		}
		if info.Size() <= 0 {
			addIssue("empty_file", "资源文件为空", filePath)
			continue
		}
		if item.Download.Size <= 0 {
			addIssue("invalid_recorded_size", "下载记录中的文件大小无效", filePath)
			continue
		}
		if info.Size() != item.Download.Size {
			addIssue("size_mismatch", fmt.Sprintf("文件大小不一致：记录 %d bytes，实际 %d bytes", item.Download.Size, info.Size()), filePath)
			continue
		}
		if strings.TrimSpace(item.Download.SHA256) == "" {
			addIssue("missing_checksum", "下载记录缺少 SHA256 校验值", filePath)
			continue
		}

		file, err := os.Open(resolvedPath)
		if err != nil {
			addIssue("file_access_error", fmt.Sprintf("无法打开资源文件：%v", err), filePath)
			continue
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, file)
		closeErr := file.Close()
		if copyErr != nil {
			addIssue("file_read_error", fmt.Sprintf("读取资源文件失败：%v", copyErr), filePath)
			continue
		}
		if closeErr != nil {
			addIssue("file_read_error", fmt.Sprintf("关闭资源文件失败：%v", closeErr), filePath)
			continue
		}
		actualHash := hex.EncodeToString(hash.Sum(nil))
		if !strings.EqualFold(actualHash, item.Download.SHA256) {
			addIssue("hash_mismatch", "文件 SHA256 与下载记录不一致", filePath)
			continue
		}
		report.Passed++
	}
	if report.Warnings > 0 {
		report.Status = "warning"
	}
	return report
}
