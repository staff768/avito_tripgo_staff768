package push

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/staff768/avito_tripgo_staff768/internal/infra/retry"
)

type retryAfter struct {
	error
	delay time.Duration
}

func (e retryAfter) Unwrap() error { return e.error }

func transient(err error) bool {
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted, codes.Internal:
		return true
	default:
		return errors.Is(err, context.DeadlineExceeded)
	}
}

func classify(err error) (time.Duration, bool) {
	if errors.Is(err, errOpen) || !transient(err) {
		return 0, false
	}
	var after retryAfter
	if errors.As(err, &after) {
		return after.delay, true
	}
	return retry.Backoff, true
}

func withRetryAfter(err error, headers, trailers metadata.MD) error {
	if status.Code(err) != codes.ResourceExhausted {
		return err
	}
	for _, md := range []metadata.MD{headers, trailers} {
		for _, raw := range md.Get("retry-after") {
			value := strings.TrimSpace(raw)
			if seconds, parseErr := strconv.ParseUint(value, 10, 32); parseErr == nil {
				return retryAfter{err, time.Duration(seconds) * time.Second}
			}
			if date, parseErr := http.ParseTime(value); parseErr == nil {
				return retryAfter{err, max(0, time.Until(date))}
			}
		}
	}
	return err
}
