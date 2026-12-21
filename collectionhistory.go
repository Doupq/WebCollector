package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const maxCollectionHistoryEntries = 100

// defaultCollectionHistoryPath keeps task history outside the application
// installation directory so upgrades and uninstalling do not erase it.
func defaultCollectionHistoryPath() string {
	configDir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(configDir) == "" {
		return ""
	}
	return filepath.Join(configDir, "WebCollector", "collection-history.json")
}

// loadTaskHistory restores completed tasks from the previous application run.
// Tasks that were active when the app exited are marked failed because their
// in-memory contexts and workers cannot survive a process restart.
func (s *CollectionService) loadTaskHistory() {
	if s == nil || strings.TrimSpace(s.historyPath) == "" {
		return
	}
	if s.tasks == nil {
		s.tasks = make(map[string]*collectionTask)
	}
	data, err := os.ReadFile(s.historyPath)
	if err != nil {
		return
	}
	var entries []CollectionTaskInfo
	if err := json.Unmarshal(data, &entries); err != nil {
		// Preserve a damaged history file before any later task save can replace it.
		backupPath := s.historyPath + ".corrupt-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		if renameErr := os.Rename(s.historyPath, backupPath); renameErr != nil {
			// If preservation fails, disable persistence rather than overwrite the only copy.
			s.historyPath = ""
		}
		return
	}

	now := time.Now()
	for _, info := range entries {
		if strings.TrimSpace(info.ID) == "" || strings.TrimSpace(info.URL) == "" {
			continue
		}
		if info.Status == CollectionTaskQueued || info.Status == CollectionTaskRunning {
			info.Status = CollectionTaskFailed
			info.Error = "任务因应用关闭而中断；请重新采集。"
			info.FinishedAt = now
		}
		s.tasks[info.ID] = &collectionTask{info: info, cancel: func() {}}
	}

	s.tasksMu.Lock()
	s.trimTaskHistoryLocked()
	if err := s.persistTaskHistoryLocked(); err != nil {
		log.Printf("WebCollector: persist recovered collection history: %v", err)
	}
	s.tasksMu.Unlock()
}

// ListCollectionTasks returns task history ordered newest first.
func (s *CollectionService) ListCollectionTasks() ([]CollectionTaskInfo, error) {
	if s == nil {
		return nil, errors.New("collection service is not initialized")
	}
	s.tasksMu.RLock()
	entries := make([]CollectionTaskInfo, 0, len(s.tasks))
	for _, task := range s.tasks {
		entries = append(entries, task.info)
	}
	s.tasksMu.RUnlock()
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].CreatedAt.After(entries[j].CreatedAt)
	})
	return entries, nil
}

// DeleteCollectionTask removes one terminal task from history. Active tasks
// cannot be deleted, avoiding orphaned workers and confusing task state.
func (s *CollectionService) DeleteCollectionTask(taskID string) error {
	if s == nil {
		return errors.New("collection service is not initialized")
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return errors.New("task ID is empty")
	}

	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()
	task, exists := s.tasks[taskID]
	if !exists {
		return fmt.Errorf("collection task %q not found", taskID)
	}
	if task.info.Status == CollectionTaskQueued || task.info.Status == CollectionTaskRunning {
		return errors.New("cannot delete an active collection task")
	}
	delete(s.tasks, taskID)
	if err := s.persistTaskHistoryLocked(); err != nil {
		s.tasks[taskID] = task
		return fmt.Errorf("save collection history: %w", err)
	}
	return nil
}

// ClearCollectionHistory removes all terminal tasks while preserving active
// work. The operation is persisted before it reports success.
func (s *CollectionService) ClearCollectionHistory() error {
	if s == nil {
		return errors.New("collection service is not initialized")
	}
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()
	previous := s.tasks
	s.tasks = make(map[string]*collectionTask)
	for id, task := range previous {
		if task.info.Status == CollectionTaskQueued || task.info.Status == CollectionTaskRunning {
			s.tasks[id] = task
		}
	}
	if err := s.persistTaskHistoryLocked(); err != nil {
		s.tasks = previous
		return fmt.Errorf("save collection history: %w", err)
	}
	return nil
}

// persistTaskHistoryLocked writes a bounded, newest-first snapshot. Caller must
// hold tasksMu for writing so concurrent task transitions cannot reorder saves.
func (s *CollectionService) persistTaskHistoryLocked() error {
	if strings.TrimSpace(s.historyPath) == "" {
		return nil
	}
	entries := make([]CollectionTaskInfo, 0, len(s.tasks))
	active := make([]CollectionTaskInfo, 0)
	completed := make([]CollectionTaskInfo, 0, len(s.tasks))
	for _, task := range s.tasks {
		info := task.info
		if info.Status == CollectionTaskQueued || info.Status == CollectionTaskRunning {
			active = append(active, info)
		} else {
			completed = append(completed, info)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].CreatedAt.After(active[j].CreatedAt) })
	sort.Slice(completed, func(i, j int) bool { return completed[i].CreatedAt.After(completed[j].CreatedAt) })
	entries = append(entries, active...)
	remaining := maxCollectionHistoryEntries - len(entries)
	if remaining > 0 && len(completed) > remaining {
		completed = completed[:remaining]
	}
	entries = append(entries, completed...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].CreatedAt.After(entries[j].CreatedAt) })
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return fmt.Errorf("encode collection history: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.historyPath), 0o700); err != nil {
		return fmt.Errorf("create collection history directory: %w", err)
	}
	temp, err := os.CreateTemp(filepath.Dir(s.historyPath), ".collection-history-*.tmp")
	if err != nil {
		return fmt.Errorf("create collection history file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return fmt.Errorf("secure collection history file: %w", err)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return fmt.Errorf("write collection history: %w", err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return fmt.Errorf("flush collection history: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close collection history: %w", err)
	}
	if err := os.Rename(tempPath, s.historyPath); err != nil {
		return fmt.Errorf("replace collection history: %w", err)
	}
	return nil
}

func (s *CollectionService) trimTaskHistoryLocked() {
	if len(s.tasks) <= maxCollectionHistoryEntries {
		return
	}
	entries := make([]CollectionTaskInfo, 0, len(s.tasks))
	for _, task := range s.tasks {
		entries = append(entries, task.info)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].CreatedAt.Before(entries[j].CreatedAt)
	})
	for _, info := range entries {
		if len(s.tasks) <= maxCollectionHistoryEntries {
			break
		}
		if info.Status != CollectionTaskQueued && info.Status != CollectionTaskRunning {
			delete(s.tasks, info.ID)
		}
	}
}
