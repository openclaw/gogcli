package cmd

import (
	"context"
	"errors"
	"strings"
	"time"

	gapi "google.golang.org/api/googleapi"
)

var imageInsertRetryDelays = []time.Duration{
	2 * time.Second,
	5 * time.Second,
	10 * time.Second,
	20 * time.Second,
}

func retryImageInsert(ctx context.Context, insert func() error) error {
	for attempt := 0; ; attempt++ {
		err := insert()
		if err == nil || attempt >= len(imageInsertRetryDelays) || !isRetryableImageInsertError(err) {
			return err
		}
		if err := waitImageInsertRetry(ctx, imageInsertRetryDelays[attempt]); err != nil {
			return err
		}
	}
}

func waitImageInsertRetry(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func isRetryableImageInsertError(err error) bool {
	var apiErr *gapi.Error
	if errors.As(err, &apiErr) {
		if apiErr.Code >= 500 {
			return false
		}
		if apiErr.Code == 400 && strings.Contains(apiErr.Message, "retrieving the image") {
			return true
		}
	}
	errStr := err.Error()
	return strings.Contains(errStr, "retrieving the image") ||
		strings.Contains(errStr, "provided image should be publicly accessible")
}
