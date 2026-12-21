package collector

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Doupq/WebCollector/internal/fetcher"
)

func qualityDownload(path string, data []byte) *fetcher.DownloadResult {
	sum := sha256.Sum256(data)
	return &fetcher.DownloadResult{
		Path: path, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sum[:]),
	}
}

func TestCheckResourceQualityPassesValidFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "images", "cover.png")
	data := []byte("valid-image-content")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { t.Fatal(err) }
	if err := os.WriteFile(path, data, 0o644); err != nil { t.Fatal(err) }

	report := CheckResourceQuality(root, &fetcher.BatchResult{
		Items: []fetcher.BatchItemResult{{
			Resource: fetcher.Resource{URL: "https://example.com/cover.png", Type: fetcher.ResourceImage},
			Status: fetcher.BatchSucceeded, Download: qualityDownload(path, data),
		}},
	})
	if report.Status != "passed" || report.Checked != 1 || report.Passed != 1 || report.Warnings != 0 {
		t.Fatalf("unexpected quality report: %+v", report)
	}
}

func TestCheckResourceQualityReportsMissingEmptySizeAndHashIssues(t *testing.T) {
	root := t.TempDir()
	emptyPath := filepath.Join(root, "empty.mp3")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil { t.Fatal(err) }
	sizePath := filepath.Join(root, "size.mp3")
	if err := os.WriteFile(sizePath, []byte("actual"), 0o644); err != nil { t.Fatal(err) }
	hashPath := filepath.Join(root, "hash.mp3")
	if err := os.WriteFile(hashPath, []byte("modified"), 0o644); err != nil { t.Fatal(err) }

	items := []fetcher.BatchItemResult{
		{Resource: fetcher.Resource{URL: "https://example.com/missing.mp3", Type: fetcher.ResourceAudio}, Status: fetcher.BatchSucceeded, Download: qualityDownload(filepath.Join(root, "missing.mp3"), []byte("missing"))},
		{Resource: fetcher.Resource{URL: "https://example.com/empty.mp3", Type: fetcher.ResourceAudio}, Status: fetcher.BatchSucceeded, Download: qualityDownload(emptyPath, []byte("x"))},
		{Resource: fetcher.Resource{URL: "https://example.com/size.mp3", Type: fetcher.ResourceAudio}, Status: fetcher.BatchSucceeded, Download: qualityDownload(sizePath, []byte("different-size"))},
		{Resource: fetcher.Resource{URL: "https://example.com/hash.mp3", Type: fetcher.ResourceAudio}, Status: fetcher.BatchSucceeded, Download: qualityDownload(hashPath, []byte("original"))},
	}
	report := CheckResourceQuality(root, &fetcher.BatchResult{Items: items})
	if report.Status != "warning" || report.Checked != 4 || report.Warnings != 4 || report.Passed != 0 {
		t.Fatalf("unexpected quality report: %+v", report)
	}
	want := map[string]bool{"missing_file": false, "empty_file": false, "size_mismatch": false, "hash_mismatch": false}
	for _, issue := range report.Issues { if _, ok := want[issue.Kind]; ok { want[issue.Kind] = true } }
	for kind, found := range want { if !found { t.Errorf("missing issue kind %q in %+v", kind, report.Issues) } }
}

func TestCheckResourceQualityRejectsPathOutsideOutput(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, []byte("data"), 0o644); err != nil { t.Fatal(err) }
	data := []byte("data")
	report := CheckResourceQuality(root, &fetcher.BatchResult{Items: []fetcher.BatchItemResult{{
		Resource: fetcher.Resource{URL: "https://example.com/outside.png", Type: fetcher.ResourceImage},
		Status: fetcher.BatchSucceeded, Download: qualityDownload(outside, data),
	}}})
	if report.Status != "warning" || report.Warnings != 1 || report.Issues[0].Kind != "outside_output_dir" {
		t.Fatalf("expected outside-output warning, got %+v", report)
	}
}

func TestCheckResourceQualityRejectsSymlinkOutsideOutput(t *testing.T) {
	root := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.png")
	data := []byte("outside-resource")
	if err := os.WriteFile(outside, data, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "images", "linked.png")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symbolic links are unavailable in this environment: %v", err)
	}

	report := CheckResourceQuality(root, &fetcher.BatchResult{Items: []fetcher.BatchItemResult{{
		Resource: fetcher.Resource{URL: "https://example.com/linked.png", Type: fetcher.ResourceImage},
		Status: fetcher.BatchSucceeded, Download: qualityDownload(link, data),
	}}})
	if report.Status != "warning" || report.Warnings != 1 || len(report.Issues) != 1 ||
		report.Issues[0].Kind != "outside_output_dir" {
		t.Fatalf("expected outside-output warning for symlink target, got %+v", report)
	}
}

func TestCheckResourceQualityAllowsSymlinkInsideOutput(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "images", "actual.png")
	data := []byte("inside-resource")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "images", "linked.png")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symbolic links are unavailable in this environment: %v", err)
	}

	report := CheckResourceQuality(root, &fetcher.BatchResult{Items: []fetcher.BatchItemResult{{
		Resource: fetcher.Resource{URL: "https://example.com/linked.png", Type: fetcher.ResourceImage},
		Status: fetcher.BatchSucceeded, Download: qualityDownload(link, data),
	}}})
	if report.Status != "passed" || report.Passed != 1 || report.Warnings != 0 {
		t.Fatalf("expected in-bundle symlink to pass, got %+v", report)
	}
}

