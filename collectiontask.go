package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
)

type CollectionTaskStatus string

const (
	CollectionTaskQueued    CollectionTaskStatus = "queued"
	CollectionTaskRunning   CollectionTaskStatus = "running"
	CollectionTaskCompleted CollectionTaskStatus = "completed"
	CollectionTaskFailed    CollectionTaskStatus = "failed"
	CollectionTaskCanceled  CollectionTaskStatus = "canceled"
)

// CollectionTaskInfo is a snapshot of an asynchronous collection task.
type CollectionTaskInfo struct {
	ID              string                     `json:"id"`
	URL             string                     `json:"url"`
	Status          CollectionTaskStatus       `json:"status"`
	CreatedAt       time.Time                  `json:"createdAt"`
	StartedAt       time.Time                  `json:"startedAt"`
	FinishedAt      time.Time                  `json:"finishedAt"`
	Result          *CollectionResponse        `json:"result,omitempty"`
	Error           string                     `json:"error,omitempty"`
	PageDiagnostics *collector.PageDiagnostics `json:"pageDiagnostics,omitempty"`
}

type collectionTask struct {
	info   CollectionTaskInfo
	cancel context.CancelFunc
}

// StartCollection starts a collection in the background and immediately
// returns its task ID and initial state.
func (s *CollectionService) StartCollection(pageURL, outputRoot string) (*CollectionTaskInfo, error) {
	if s == nil || s.collector == nil {
		return nil, errors.New("collection service is not initialized")
	}
	pageURL = strings.TrimSpace(pageURL)
	if pageURL == "" {
		return nil, errors.New("page URL is empty")
	}

	id, err := newCollectionTaskID()
	if err != nil {
		return nil, fmt.Errorf("create collection task ID: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	task := &collectionTask{
		info: CollectionTaskInfo{
			ID:        id,
			URL:       pageURL,
			Status:    CollectionTaskQueued,
			CreatedAt: time.Now(),
		},
		cancel: cancel,
	}

	s.tasksMu.Lock()
	if s.tasks == nil {
		s.tasks = make(map[string]*collectionTask)
	}
	previousTasks := make(map[string]*collectionTask, len(s.tasks))
	for existingID, existingTask := range s.tasks {
		previousTasks[existingID] = existingTask
	}
	s.tasks[id] = task
	s.trimTaskHistoryLocked()
	if err := s.persistTaskHistoryLocked(); err != nil {
		s.tasks = previousTasks
		s.tasksMu.Unlock()
		cancel()
		return nil, fmt.Errorf("save initial collection history: %w", err)
	}
	info := task.info
	s.tasksMu.Unlock()

	s.emitTaskStatus(info)
	go s.runCollectionTask(ctx, task, outputRoot)
	return &info, nil
}

// GetCollectionTask returns the latest snapshot for a task.
func (s *CollectionService) GetCollectionTask(taskID string) (*CollectionTaskInfo, error) {
	if s == nil {
		return nil, errors.New("collection service is not initialized")
	}
	s.tasksMu.RLock()
	task, exists := s.tasks[strings.TrimSpace(taskID)]
	if !exists {
		s.tasksMu.RUnlock()
		return nil, fmt.Errorf("collection task %q not found", taskID)
	}
	info := task.info
	s.tasksMu.RUnlock()
	return &info, nil
}

// CancelCollectionTask requests cancellation. Repeated cancellation is safe;
// completed or failed tasks are returned unchanged.
func (s *CollectionService) CancelCollectionTask(taskID string) (*CollectionTaskInfo, error) {
	if s == nil {
		return nil, errors.New("collection service is not initialized")
	}
	s.tasksMu.Lock()
	task, exists := s.tasks[strings.TrimSpace(taskID)]
	if !exists {
		s.tasksMu.Unlock()
		return nil, fmt.Errorf("collection task %q not found", taskID)
	}
	if task.info.Status == CollectionTaskQueued || task.info.Status == CollectionTaskRunning {
		task.cancel()
	}
	info := task.info
	s.tasksMu.Unlock()
	return &info, nil
}

func (s *CollectionService) runCollectionTask(parentCtx context.Context, task *collectionTask, outputRoot string) {
	ctx := context.WithValue(parentCtx, collectionTaskContextKey{}, task.info.ID)
	s.tasksMu.Lock()
	task.info.Status = CollectionTaskRunning
	task.info.StartedAt = time.Now()
	if persistErr := s.persistTaskHistoryLocked(); persistErr != nil {
		task.info.Error = fmt.Sprintf("保存任务开始状态失败：%v", persistErr)
	}
	info := task.info
	pageURL := task.info.URL
	s.tasksMu.Unlock()
	s.emitTaskStatus(info)

	result, err := s.collectContext(ctx, pageURL, outputRoot)
	var pageDiagnostics *collector.PageDiagnostics
	var pageErr *collector.PageCollectionError
	if errors.As(err, &pageErr) {
		diagnostics := pageErr.Diagnostics
		pageDiagnostics = &diagnostics
	}

	s.tasksMu.Lock()
	if pageDiagnostics != nil {
		task.info.PageDiagnostics = pageDiagnostics
	}
	if ctx.Err() != nil && result != nil {
		if cleanupErr := os.RemoveAll(result.OutputDir); cleanupErr != nil {
			err = fmt.Errorf("task canceled but collection output cleanup failed: %w", cleanupErr)
			task.info.Error = err.Error()
		}
		result = nil
	}
	switch {
	case ctx.Err() != nil:
		task.info.Status = CollectionTaskCanceled
		if errors.Is(err, errStagingCleanupFailed) {
			task.info.Error = err.Error()
		}
	case err != nil:
		task.info.Status = CollectionTaskFailed
		task.info.Error = err.Error()
	default:
		task.info.Status = CollectionTaskCompleted
		task.info.Result = result
		if result != nil {
			diagnostics := result.PageDiagnostics
			task.info.PageDiagnostics = &diagnostics
		}
	}
	task.info.FinishedAt = time.Now()
	info = task.info
	taskCancel := task.cancel
	if persistErr := s.persistTaskHistoryLocked(); persistErr != nil {
		// Keep the in-memory terminal state, but expose the persistence failure
		// instead of silently reporting a fully durable task record.
		if task.info.Error != "" {
			task.info.Error += "; "
		}
		task.info.Error += fmt.Sprintf("保存任务结束状态失败：%v", persistErr)
		info = task.info
	}
	s.tasksMu.Unlock()

	s.emitTaskStatus(info)
	taskCancel()
}

func newCollectionTaskID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}
