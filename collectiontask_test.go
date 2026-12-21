package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
	"github.com/Doupq/WebCollector/internal/exporter"
	"github.com/Doupq/WebCollector/internal/fetcher"
)

func newTaskTestService() *CollectionService {
	return newTestCollectionService(collector.Config{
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


func assertNoPublishedCollectionOutput(t *testing.T, outputRoot string) {
	t.Helper()
	entries, err := os.ReadDir(outputRoot)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadDir(outputRoot) error = %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != collectionTempDirectoryName || !entry.IsDir() {
			t.Fatalf("unexpected output after canceled collection: %v", entries)
		}
		tempEntries, readErr := os.ReadDir(filepath.Join(outputRoot, collectionTempDirectoryName))
		if readErr != nil {
			t.Fatalf("ReadDir(collection temp directory) error = %v", readErr)
		}
		if len(tempEntries) != 0 {
			t.Fatalf("canceled collection left staging data behind: %v", tempEntries)
		}
	}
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
	assertNoPublishedCollectionOutput(t, outputRoot)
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

	service := newTestCollectionService(collector.Config{
		PageTimeout: 25 * time.Millisecond,
		Download:    fetcher.Config{},
		Batch:       fetcher.BatchConfig{Retries: -1},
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

func TestCollectionTaskHistoryPersistsAndRestores(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>历史记录</title></head><body>正文</body></html>")
	}))
	defer server.Close()

	historyPath := filepath.Join(t.TempDir(), "WebCollector", "history.json")
	service := newTaskTestService()
	service.tasks = make(map[string]*collectionTask)
	service.historyPath = historyPath

	started, err := service.StartCollection(server.URL, t.TempDir())
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	completed := waitForTaskStatus(t, service, started.ID, CollectionTaskCompleted)
	if _, err := os.Stat(historyPath); err != nil {
		t.Fatalf("history file was not created: %v", err)
	}

	restarted := newTaskTestService()
	restarted.tasks = make(map[string]*collectionTask)
	restarted.historyPath = historyPath
	restarted.loadTaskHistory()
	entries, err := restarted.ListCollectionTasks()
	if err != nil {
		t.Fatalf("ListCollectionTasks() error = %v", err)
	}
	if len(entries) != 1 || entries[0].ID != completed.ID || entries[0].Status != CollectionTaskCompleted {
		t.Fatalf("restored history = %#v", entries)
	}
	if entries[0].Result == nil || entries[0].Result.Page.Title != "历史记录" {
		t.Fatalf("restored result was not preserved: %#v", entries[0].Result)
	}
}

func TestCollectionTaskHistoryCorruptionIsPreserved(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "history.json")
	corruptData := []byte("{invalid json")
	if err := os.WriteFile(historyPath, corruptData, 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTaskTestService()
	service.tasks = make(map[string]*collectionTask)
	service.historyPath = historyPath
	service.loadTaskHistory()

	backups, err := filepath.Glob(historyPath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("expected damaged history backup, found %d", len(backups))
	}
	backupData, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backupData) != string(corruptData) {
		t.Fatalf("damaged history backup changed: %q", backupData)
	}

	service.tasks["new-task"] = &collectionTask{info: CollectionTaskInfo{
		ID: "new-task", URL: "https://example.com", Status: CollectionTaskCompleted, CreatedAt: time.Now(),
	}}
	service.tasksMu.Lock()
	err = service.persistTaskHistoryLocked()
	service.tasksMu.Unlock()
	if err != nil {
		t.Fatalf("persistTaskHistoryLocked() error = %v", err)
	}
	persisted, err := os.ReadFile(historyPath)
	if err != nil {
		t.Fatal(err)
	}
	var entries []CollectionTaskInfo
	if err := json.Unmarshal(persisted, &entries); err != nil {
		t.Fatalf("new history is invalid JSON: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != "new-task" {
		t.Fatalf("unexpected replacement history: %#v", entries)
	}
	backupData, err = os.ReadFile(backups[0])
	if err != nil || string(backupData) != string(corruptData) {
		t.Fatalf("original damaged history backup was not preserved: data=%q err=%v", backupData, err)
	}
}

func TestCollectionTaskHistoryMarksInterruptedTasksFailed(t *testing.T) {
	historyPath := filepath.Join(t.TempDir(), "history.json")
	created := time.Now().Add(-time.Minute)
	data := []byte(`[{
		"id":"interrupted","url":"https://example.com",
		"status":"running","createdAt":"` + created.Format(time.RFC3339Nano) + `"
	}]`)
	if err := os.WriteFile(historyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	service := newTaskTestService()
	service.tasks = make(map[string]*collectionTask)
	service.historyPath = historyPath
	service.loadTaskHistory()
	info, err := service.GetCollectionTask("interrupted")
	if err != nil {
		t.Fatalf("GetCollectionTask() error = %v", err)
	}
	if info.Status != CollectionTaskFailed || !strings.Contains(info.Error, "应用关闭") || info.FinishedAt.IsZero() {
		t.Fatalf("interrupted task was not normalized: %#v", info)
	}
}

func TestDeleteAndClearCollectionHistory(t *testing.T) {
	service := newTaskTestService()
	service.tasks = make(map[string]*collectionTask)
	service.historyPath = filepath.Join(t.TempDir(), "history.json")
	service.tasks["done-1"] = &collectionTask{info: CollectionTaskInfo{ID: "done-1", URL: "https://one.example", Status: CollectionTaskCompleted}}
	service.tasks["done-2"] = &collectionTask{info: CollectionTaskInfo{ID: "done-2", URL: "https://two.example", Status: CollectionTaskFailed}}
	service.tasks["active"] = &collectionTask{info: CollectionTaskInfo{ID: "active", URL: "https://active.example", Status: CollectionTaskRunning}}

	if err := service.DeleteCollectionTask("active"); err == nil {
		t.Fatal("DeleteCollectionTask() should reject active tasks")
	}
	if err := service.DeleteCollectionTask("done-1"); err != nil {
		t.Fatalf("DeleteCollectionTask() error = %v", err)
	}
	if err := service.ClearCollectionHistory(); err != nil {
		t.Fatalf("ClearCollectionHistory() error = %v", err)
	}
	entries, err := service.ListCollectionTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "active" {
		t.Fatalf("clear should preserve active tasks only, got %#v", entries)
	}
}

func TestCancelCollectionDuringBundleExportRemovesPublishedFiles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><head><title>导出取消</title></head><body>正文</body></html>")
	}))
	defer server.Close()

	service := newTaskTestService()
	bundleSaved := make(chan struct{})
	allowReturn := make(chan struct{})
	service.saveBundle = func(result *collector.CollectResult) error {
		if err := exporter.SaveBundle(result); err != nil {
			return err
		}
		close(bundleSaved)
		<-allowReturn
		return nil
	}

	outputRoot := filepath.Join(t.TempDir(), "output")
	started, err := service.StartCollection(server.URL, outputRoot)
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	select {
	case <-bundleSaved:
	case <-time.After(5 * time.Second):
		t.Fatal("bundle export did not start")
	}

	if _, err := service.CancelCollectionTask(started.ID); err != nil {
		t.Fatalf("CancelCollectionTask() error = %v", err)
	}
	close(allowReturn)

	canceled := waitForTaskStatus(t, service, started.ID, CollectionTaskCanceled)
	if canceled.Result != nil {
		t.Fatalf("canceled task unexpectedly retained a result: %#v", canceled.Result)
	}
	assertNoPublishedCollectionOutput(t, outputRoot)
}



func TestStartCollectionDoesNotLaunchWhenInitialHistoryPersistenceFails(t *testing.T) {
	service := newTaskTestService()
	// Isolate this test from task history belonging to the user's real app.
	service.tasks = make(map[string]*collectionTask)
	historyDirectory := filepath.Join(t.TempDir(), "history.json")
	if err := os.Mkdir(historyDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	service.historyPath = historyDirectory

	if _, err := service.StartCollection("https://example.com/", t.TempDir()); err == nil {
		t.Fatal("StartCollection() should report initial history persistence failure")
	}
	service.tasksMu.RLock()
	taskCount := len(service.tasks)
	service.tasksMu.RUnlock()
	if taskCount != 0 {
		t.Fatalf("failed start should not retain an unpersisted task, got %d tasks", taskCount)
	}
}


func TestRepeatedCancelRequestsRemainIdempotent(t *testing.T) {
	requestStarted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requestStarted <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()

	service := newTaskTestService()
	started, err := service.StartCollection(server.URL, filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatalf("StartCollection() error = %v", err)
	}
	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("page request did not start")
	}

	for attempt := 0; attempt < 2; attempt++ {
		if _, err := service.CancelCollectionTask(started.ID); err != nil {
			t.Fatalf("CancelCollectionTask() attempt %d error = %v", attempt+1, err)
		}
	}
	canceled := waitForTaskStatus(t, service, started.ID, CollectionTaskCanceled)
	if canceled.Result != nil {
		t.Fatalf("repeated cancellation unexpectedly retained a result: %#v", canceled.Result)
	}
}
