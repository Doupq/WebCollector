package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/fetcher"
)

func newTaskTestService() *CollectionService {
	return newCollectionService(collector.Config{
		Download: fetcher.Config{},
		Batch:    fetcher.BatchConfig{Retries: -1},
	})
}

func waitForTaskStatus(t *testing.T, service *CollectionService, taskID string, want CollectionTaskStatus) *CollectionTaskInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		info, err := service.GetCollectionTask(taskID)
		if err != nil {
			t.Fatalf("GetCollectionTask() error = %v", err)
		}
		if info.Status == want {
			return info
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, err := service.GetCollectionTask(taskID)
	if err != nil {
		t.Fatalf("GetCollectionTask() error = %v", err)
	}
	t.Fatalf("task status = %q, want %q", info.Status, want)
	return nil
}

func TestStartCollectionCompletesAndReturnsBundle(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>异步采集</title></head><body>正文</body></html>")
	}))
	defer server.Close()

	service := newTaskTestService()
	outputRoot := filepath.Join(t.TempDir(), "output")
	started, err := service.StartCollection(server.URL, outputRoot)
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	if started.ID == "" || started.Status != CollectionTaskQueued {
		t.Fatalf("unexpected initial task: %#v", started)
	}

	completed := waitForTaskStatus(t, service, started.ID, CollectionTaskCompleted)
	if completed.Result == nil {
		t.Fatal("completed task has no result")
	}
	if completed.Result.Page.Title != "异步采集" {
		t.Errorf("result title = %q", completed.Result.Page.Title)
	}
	if completed.PageDiagnostics == nil ||
		completed.PageDiagnostics.Stage != "completed" ||
		completed.PageDiagnostics.HTTPStatusCode != http.StatusOK {
		t.Errorf("completed task should expose page diagnostics: %#v", completed.PageDiagnostics)
	}
	for _, path := range []string{completed.Result.MarkdownPath, completed.Result.JSONPath} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected exported file %q: %v", path, err)
		}
	}
	if completed.FinishedAt.IsZero() || completed.StartedAt.IsZero() {
		t.Errorf("task timestamps were not populated: %#v", completed)
	}

	afterCancel, err := service.CancelCollectionTask(started.ID)
	if err != nil {
		t.Fatalf("CancelCollectionTask(completed) error = %v", err)
	}
	if afterCancel.Status != CollectionTaskCompleted {
		t.Errorf("cancel changed completed task status to %q", afterCancel.Status)
	}
}

func TestCancelCollectionStopsInFlightRequestAndCleansOutput(t *testing.T) {
	requestStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requestStarted <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()

	service := newTaskTestService()
	outputRoot := filepath.Join(t.TempDir(), "output")
	started, err := service.StartCollection(server.URL, outputRoot)
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("collection request did not start")
	}

	if _, err := service.CancelCollectionTask(started.ID); err != nil {
		t.Fatalf("CancelCollectionTask() error = %v", err)
	}
	if _, err := service.CancelCollectionTask(started.ID); err != nil {
		t.Fatalf("repeated CancelCollectionTask() error = %v", err)
	}

	canceled := waitForTaskStatus(t, service, started.ID, CollectionTaskCanceled)
	if canceled.Result != nil {
		t.Errorf("canceled task unexpectedly has result: %#v", canceled.Result)
	}
	if canceled.FinishedAt.IsZero() {
		t.Error("canceled task has no finish time")
	}
	if canceled.PageDiagnostics == nil ||
		canceled.PageDiagnostics.ErrorKind != "canceled" ||
		canceled.PageDiagnostics.Stage != "page_fetch" {
		t.Errorf("canceled task should retain page diagnostics: %#v", canceled.PageDiagnostics)
	}
	entries, err := os.ReadDir(outputRoot)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDir(outputRoot) error = %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("canceled collection left output behind: %v", entries)
	}
}

func TestCollectionTaskReportsFailureAndUnknownTask(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "server error", http.StatusInternalServerError)
	}))
	defer server.Close()

	service := newTaskTestService()
	started, err := service.StartCollection(server.URL, t.TempDir())
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	failed := waitForTaskStatus(t, service, started.ID, CollectionTaskFailed)
	if failed.Error == "" {
		t.Error("failed task should include an error message")
	}
	if failed.PageDiagnostics == nil ||
		failed.PageDiagnostics.HTTPStatusCode != http.StatusInternalServerError ||
		failed.PageDiagnostics.ErrorKind != "http_error" {
		t.Errorf("failed task should expose page diagnostics: %#v", failed.PageDiagnostics)
	}
	if _, err := service.GetCollectionTask("missing-task"); err == nil {
		t.Error("GetCollectionTask() expected error for unknown task")
	}
	if _, err := service.CancelCollectionTask("missing-task"); err == nil {
		t.Error("CancelCollectionTask() expected error for unknown task")
	}
}

func TestCollectionTaskReportsPageTimeoutDiagnostics(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	service := newCollectionService(collector.Config{
		PageTimeout: 25 * time.Millisecond,
		Download: fetcher.Config{},
		Batch: fetcher.BatchConfig{Retries: -1},
	})
	started, err := service.StartCollection(server.URL, t.TempDir())
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	failed := waitForTaskStatus(t, service, started.ID, CollectionTaskFailed)
	if failed.PageDiagnostics == nil ||
		failed.PageDiagnostics.ErrorKind != "timeout" ||
		failed.PageDiagnostics.Stage != "page_fetch" {
		t.Errorf("timed out task should expose page diagnostics: %#v", failed.PageDiagnostics)
	}
}

func TestStartCollectionRejectsEmptyURL(t *testing.T) {
	service := newTaskTestService()
	if _, err := service.StartCollection("  ", t.TempDir()); err == nil {
		t.Error("StartCollection() expected error for empty URL")
	}
}
