package llm

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"time"
)

// retryableError is implemented by provider errors that carry an HTTP status.
type retryableError interface {
	StatusCode() int
	RetryAfter() time.Duration // zero if no Retry-After header
}

const maxRetries = 5

// withRetry wraps an LLM.Complete call with exponential backoff + jitter.
// It retries on 429, 500, 502, 503, and 504 status codes.
//
// Architecture note: for streaming providers, fn() returns (ch, nil)
// immediately — the channel carries data asynchronously. This means withRetry
// only catches pre-stream errors (auth failure, connection refused, etc.).
// Mid-stream 429s arrive as Delta{Err: err} and are retried by the agent loop
// in agent.Run, NOT here. Both retry layers are necessary.
func withRetry(ctx context.Context, fn func() (<-chan Delta, error)) (<-chan Delta, error) {
	var lastErr error
	for attempt := range maxRetries {
		ch, err := fn()
		if err == nil {
			return ch, nil
		}

		if !isRetryable(err) {
			return nil, err
		}

		lastErr = err
		delay := retryDelay(err, attempt)

		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, lastErr
}

func isRetryable(err error) bool {
	var re retryableError
	if errors.As(err, &re) {
		code := re.StatusCode()
		return code == http.StatusTooManyRequests ||
			code == http.StatusInternalServerError ||
			code == http.StatusBadGateway ||
			code == http.StatusServiceUnavailable ||
			code == http.StatusGatewayTimeout
	}
	return false
}

func retryDelay(err error, attempt int) time.Duration {
	var re retryableError
	if errors.As(err, &re) && re.RetryAfter() > 0 {
		return re.RetryAfter()
	}
	// 100ms * 2^attempt + jitter up to 100ms, capped at 30s.
	base := time.Duration(100<<attempt) * time.Millisecond
	jitter := time.Duration(rand.Int64N(100)) * time.Millisecond
	d := base + jitter
	if d > 30*time.Second {
		d = 30 * time.Second
	}
	return d
}

