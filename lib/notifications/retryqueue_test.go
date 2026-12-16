package notifications

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// syncBuffer is a bytes.Buffer that is safe for concurrent use, so tests can
// inspect log output while a retry queue goroutine writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// testRetryConfig returns a RetryConfig with delays small enough to keep the
// tests fast.
func testRetryConfig() RetryConfig {
	return RetryConfig{
		QueueSize:   4,
		MaxAttempts: 3,
		BaseDelay:   time.Millisecond,
		MaxDelay:    2 * time.Millisecond,
	}
}

func TestRetryQueueDeliversAnnotation(t *testing.T) {
	posted := make(chan time.Time, 1)
	annotatorMock := new(MockAnnotator)
	defer annotatorMock.AssertExpectations(t)
	annotatorMock.On("Post", "test notification", mock.Anything).
		Once().
		Run(func(args mock.Arguments) {
			posted <- args.Get(1).(time.Time)
		}).
		Return(1, nil)

	ts := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	queue := NewRetryQueue(annotatorMock, testRetryConfig(), log.New(io.Discard, "", 0))
	queue.Enqueue("test notification", ts)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go queue.Run(ctx)

	select {
	case got := <-posted:
		assert.Equal(t, ts, got)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for annotation delivery")
	}
}

func TestRetryQueueRetriesRetryableError(t *testing.T) {
	posted := make(chan struct{}, 1)
	annotatorMock := new(MockAnnotator)
	defer annotatorMock.AssertExpectations(t)
	annotatorMock.On("Post", "test notification", mock.Anything).
		Once().
		Return(-1, &APIError{
			StatusCode: http.StatusTooManyRequests,
			Status:     "Too Many Requests",
			URL:        "https://grafana.example.com/api/annotations",
		})
	annotatorMock.On("Post", "test notification", mock.Anything).
		Once().
		Run(func(mock.Arguments) {
			posted <- struct{}{}
		}).
		Return(1, nil)

	queue := NewRetryQueue(annotatorMock, testRetryConfig(), log.New(io.Discard, "", 0))
	queue.Enqueue("test notification", time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go queue.Run(ctx)

	select {
	case <-posted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for annotation delivery")
	}
}

func TestRetryQueueGivesUpAfterMaxAttempts(t *testing.T) {
	cfg := testRetryConfig()
	logBuf := new(syncBuffer)
	annotatorMock := new(MockAnnotator)
	defer annotatorMock.AssertExpectations(t)
	annotatorMock.On("Post", "test notification", mock.Anything).
		Times(cfg.MaxAttempts).
		Return(-1, &APIError{
			StatusCode: http.StatusServiceUnavailable,
			Status:     "Service Unavailable",
			URL:        "https://grafana.example.com/api/annotations",
		})

	queue := NewRetryQueue(annotatorMock, cfg, log.New(logBuf, "", 0))
	queue.Enqueue("test notification", time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go queue.Run(ctx)

	require.Eventually(t, func() bool {
		return strings.Contains(logBuf.String(), "Giving up")
	}, 5*time.Second, 10*time.Millisecond)
}

func TestRetryQueueDoesNotRetryNonRetryableError(t *testing.T) {
	cfg := testRetryConfig()
	logBuf := new(syncBuffer)
	annotatorMock := new(MockAnnotator)
	defer annotatorMock.AssertExpectations(t)
	annotatorMock.On("Post", "test notification", mock.Anything).
		Times(1).
		Return(-1, assert.AnError)

	queue := NewRetryQueue(annotatorMock, cfg, log.New(logBuf, "", 0))
	queue.Enqueue("test notification", time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go queue.Run(ctx)

	require.Eventually(t, func() bool {
		return strings.Contains(logBuf.String(), "Not retrying")
	}, 5*time.Second, 10*time.Millisecond)
}

func TestRetryQueueDropsAnnotationWhenFull(t *testing.T) {
	cfg := testRetryConfig()
	cfg.QueueSize = 2
	logBuf := new(syncBuffer)
	annotatorMock := new(MockAnnotator)

	queue := NewRetryQueue(annotatorMock, cfg, log.New(logBuf, "", 0))
	ts := time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC)
	queue.Enqueue("first", ts)
	queue.Enqueue("second", ts)
	queue.Enqueue("third", ts)

	assert.Contains(t, logBuf.String(), "dropping annotation third")
}

func TestRetryQueueRetryDelay(t *testing.T) {
	cfg := testRetryConfig()
	q := &RetryQueue{cfg: cfg}

	t.Run("backoff stays within the jitter range and the cap", func(t *testing.T) {
		for attempt := 1; attempt <= 10; attempt++ {
			delay := q.retryDelay(attempt, nil)
			assert.GreaterOrEqual(t, delay, cfg.BaseDelay/2)
			assert.LessOrEqual(t, delay, cfg.MaxDelay)
		}
	})

	t.Run("Retry-After longer than the backoff wins, capped", func(t *testing.T) {
		for _, retryAfter := range []time.Duration{cfg.MaxDelay, time.Hour} {
			delay := q.retryDelay(1, &APIError{StatusCode: http.StatusTooManyRequests, RetryAfter: retryAfter})
			assert.GreaterOrEqual(t, delay, cfg.MaxDelay/2)
			assert.LessOrEqual(t, delay, cfg.MaxDelay)
		}
	})

	t.Run("short Retry-After does not shorten the backoff", func(t *testing.T) {
		delay := q.retryDelay(3, &APIError{StatusCode: http.StatusTooManyRequests, RetryAfter: time.Nanosecond})
		assert.GreaterOrEqual(t, delay, cfg.MaxDelay/2)
		assert.LessOrEqual(t, delay, cfg.MaxDelay)
	})
}

func TestRetryQueueStopsOnContextCancel(t *testing.T) {
	annotatorMock := new(MockAnnotator)
	queue := NewRetryQueue(annotatorMock, testRetryConfig(), log.New(io.Discard, "", 0))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	done := make(chan struct{})
	go func() {
		queue.Run(ctx)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for retry queue to stop")
	}
	annotatorMock.AssertNotCalled(t, "Post", mock.Anything, mock.Anything)
}
