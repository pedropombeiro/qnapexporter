package notifications

import (
	"context"
	"errors"
	"log"
	"math/rand/v2"
	"time"
)

// PostRequest is an annotation waiting to be delivered to an Annotator.
type PostRequest struct {
	Annotation string
	Time       time.Time
}

// RetryConfig bounds how a RetryQueue retries failed annotation deliveries.
type RetryConfig struct {
	// QueueSize is the maximum number of annotations waiting to be delivered.
	// Enqueue drops an annotation when the queue is full.
	QueueSize int
	// MaxAttempts is the maximum number of delivery attempts per annotation,
	// including the first one.
	MaxAttempts int
	// BaseDelay is the delay before the second attempt. Each failed attempt
	// doubles the delay, up to MaxDelay.
	BaseDelay time.Duration
	// MaxDelay caps the delay between attempts, including delays requested
	// through the Retry-After response header.
	MaxDelay time.Duration
}

// DefaultRetryConfig returns the retry configuration used by qnapexporter.
func DefaultRetryConfig() RetryConfig {
	return RetryConfig{
		QueueSize:   128,
		MaxAttempts: 6,
		BaseDelay:   500 * time.Millisecond,
		MaxDelay:    4 * time.Second,
	}
}

// RetryQueue delivers annotations to an Annotator in the background. It keeps
// the callers fast, and retries rate-limited (HTTP 429) and server-error (5xx)
// responses with exponential backoff, so a transient Grafana outage or rate
// limit does not silently drop annotations. The queue is in memory:
// annotations waiting or retrying are lost when the process exits.
type RetryQueue struct {
	annotator Annotator
	cfg       RetryConfig
	items     chan PostRequest
	logger    *log.Logger
}

// NewRetryQueue returns a RetryQueue that delivers annotations to annotator,
// retrying retryable failures as configured by cfg.
func NewRetryQueue(annotator Annotator, cfg RetryConfig, logger *log.Logger) *RetryQueue {
	if cfg.QueueSize < 1 {
		cfg.QueueSize = 1
	}
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 1
	}

	return &RetryQueue{
		annotator: annotator,
		cfg:       cfg,
		items:     make(chan PostRequest, cfg.QueueSize),
		logger:    logger,
	}
}

// Enqueue queues an annotation for delivery. It never blocks. When the queue
// is full, Enqueue drops the annotation and logs it.
func (q *RetryQueue) Enqueue(annotation string, t time.Time) {
	select {
	case q.items <- PostRequest{Annotation: annotation, Time: t}:
	default:
		q.logger.Printf("Retry queue is full (%d annotations), dropping annotation %.64s\n", q.cfg.QueueSize, annotation)
	}
}

// Run delivers queued annotations in order until ctx is cancelled. Annotations
// still waiting when ctx is cancelled are dropped.
func (q *RetryQueue) Run(ctx context.Context) {
	for {
		select {
		case item := <-q.items:
			q.deliver(ctx, item)
		case <-ctx.Done():
			if pending := len(q.items); pending > 0 {
				q.logger.Printf("Stopping retry queue, dropping %d annotation(s) still waiting\n", pending)
			}
			return
		}
	}
}

// deliver posts the annotation, retrying retryable failures with backoff.
func (q *RetryQueue) deliver(ctx context.Context, item PostRequest) {
	for attempt := 1; attempt <= q.cfg.MaxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}

		_, err := q.annotator.Post(item.Annotation, item.Time)
		if err == nil {
			return
		}

		if !IsRetryable(err) {
			q.logger.Printf("Not retrying Grafana annotation: %v\n", err)
			return
		}

		if attempt == q.cfg.MaxAttempts {
			q.logger.Printf("Giving up on Grafana annotation %.64s after %d attempts: %v\n", item.Annotation, attempt, err)
			return
		}

		delay := q.retryDelay(attempt, err)
		q.logger.Printf("Retrying Grafana annotation %.64s in %s (attempt %d of %d): %v\n", item.Annotation, delay, attempt+1, q.cfg.MaxAttempts, err)
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return
		}
	}
}

// retryDelay returns how long to wait before the attempt following the failed
// attempt: the exponential backoff delay, or the Retry-After delay when it is
// longer, capped at MaxDelay. The result includes jitter, and lands in the
// range [delay/2, delay].
func (q *RetryQueue) retryDelay(attempt int, err error) time.Duration {
	delay := q.cfg.BaseDelay
	for i := 1; i < attempt && delay < q.cfg.MaxDelay; i++ {
		delay *= 2
	}
	delay = min(delay, q.cfg.MaxDelay)

	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.RetryAfter > delay {
		delay = apiErr.RetryAfter
	}
	if delay > q.cfg.MaxDelay {
		delay = q.cfg.MaxDelay
	}

	half := delay / 2
	return half + time.Duration(rand.Int64N(int64(half)+1))
}
