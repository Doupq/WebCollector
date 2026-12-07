package main

import (
	"context"
	"sync"
	"time"

	"github.com/Doupq/WebCollector/internal/collector"
)

const CollectionProgressEventName = "collection:progress"

// CollectionProgressEvent is sent to the frontend whenever the collection
// pipeline or an individual resource changes state.
type CollectionProgressEvent struct {
	TaskID         string    `json:"taskId"`
	URL            string    `json:"url"`
	TaskStatus     string    `json:"taskStatus,omitempty"`
	Stage          string    `json:"stage"`
	Message        string    `json:"message"`
	ResourceType   string    `json:"resourceType,omitempty"`
	ResourceURL    string    `json:"resourceUrl,omitempty"`
	ResourceStatus string    `json:"resourceStatus,omitempty"`
	Total          int       `json:"total"`
	Completed      int       `json:"completed"`
	Succeeded      int       `json:"succeeded"`
	Failed         int       `json:"failed"`
	Canceled       int       `json:"canceled"`
	Skipped        int       `json:"skipped"`
	Timestamp      time.Time `json:"timestamp"`
}

type collectionTaskContextKey struct{}

func (s *CollectionService) setProgressEmitter(emitter func(CollectionProgressEvent)) {
	if s == nil {
		return
	}
	s.progressMu.Lock()
	s.progressEmitter = emitter
	s.progressMu.Unlock()
}

func (s *CollectionService) emitProgress(ctx context.Context, pageURL string, progress collector.ProgressEvent) {
	if s == nil {
		return
	}
	taskID, _ := ctx.Value(collectionTaskContextKey{}).(string)
	event := CollectionProgressEvent{
		TaskID:         taskID,
		URL:            pageURL,
		Stage:          progress.Stage,
		Message:        progress.Message,
		ResourceType:   progress.ResourceType,
		ResourceURL:    progress.ResourceURL,
		ResourceStatus: progress.ResourceStatus,
		Total:          progress.Total,
		Completed:      progress.Completed,
		Succeeded:      progress.Succeeded,
		Failed:         progress.Failed,
		Canceled:       progress.Canceled,
		Skipped:        progress.Skipped,
		Timestamp:      time.Now(),
	}
	s.emitProgressEvent(event)
}

func (s *CollectionService) emitTaskStatus(info CollectionTaskInfo) {
	s.emitProgressEvent(CollectionProgressEvent{
		TaskID:     info.ID,
		URL:        info.URL,
		TaskStatus: string(info.Status),
		Stage:      "task",
		Message:    string(info.Status),
		Timestamp:  time.Now(),
	})
}

func (s *CollectionService) emitProgressEvent(event CollectionProgressEvent) {
	s.progressMu.RLock()
	emitter := s.progressEmitter
	s.progressMu.RUnlock()
	if emitter != nil {
		emitter(event)
	}
}
