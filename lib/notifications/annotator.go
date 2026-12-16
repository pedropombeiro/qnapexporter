// Package notifications posts annotations to Grafana, optionally matching them
// to regions and extracting tags from notification text.
package notifications

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/pedropombeiro/qnapexporter/lib/notifications/tagextractor"
)

// maxErrBodyDrain caps how much of an error response body is read, so the
// connection can be reused without unbounded memory use.
const maxErrBodyDrain = 64 << 10

// Annotator posts an annotation to a backend at the given time, returning the
// created annotation's identifier.
type Annotator interface {
	Post(annotation string, time time.Time) (int, error)
}

// APIError reports a non-2xx HTTP response from the Grafana API. RetryAfter
// holds the delay requested by the Retry-After response header, or 0 when the
// response did not include one.
type APIError struct {
	StatusCode int
	Status     string
	URL        string
	RetryAfter time.Duration
}

// Error implements the error interface.
func (e *APIError) Error() string {
	return fmt.Sprintf("call to %s failed with HTTP %d %q", e.URL, e.StatusCode, e.Status)
}

// IsRetryable reports whether err describes a response that may succeed on a
// later attempt: HTTP 429 (rate limited) and 5xx (server error) responses.
// Transport errors are not retryable, because the request may have been
// processed before the connection failed, and retrying could duplicate the
// annotation.
func IsRetryable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusTooManyRequests ||
			(apiErr.StatusCode >= 500 && apiErr.StatusCode <= 599)
	}
	return false
}

type grafanaAnnotation struct {
	ID      int      `json:"id,omitempty"`
	Tags    []string `json:"tags,omitempty"`
	Time    int64    `json:"time,omitempty"`
	TimeEnd int64    `json:"timeEnd,omitempty"`
	Text    string   `json:"text,omitempty"`
}

type httpClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// NewSimpleAnnotator returns an Annotator that posts each annotation to Grafana
// without region matching or tag extraction.
func NewSimpleAnnotator(
	grafanaURL, grafanaAuthToken string,
	tags []string,
	c httpClient,
	logger *log.Logger,
) Annotator {
	if len(tags) == 1 && tags[0] == "" {
		tags = nil
	}

	return &regionMatchingAnnotator{
		grafanaURL:       grafanaURL,
		grafanaAuthToken: grafanaAuthToken,
		tags:             tags,
		tagExtractor:     tagextractor.NewNoOpTagExtractor(),
		cache:            NewNoOpRegionMatcher(),
		client:           c,
		logger:           logger,
	}
}

type regionMatchingAnnotator struct {
	grafanaURL       string
	grafanaAuthToken string
	tags             []string
	tagExtractor     tagextractor.TagExtractor
	cache            RegionMatcher
	client           httpClient
	logger           *log.Logger
}

// NewRegionMatchingAnnotator returns an Annotator that extracts tags and matches
// annotations to regions, allowing related notifications to update a single
// Grafana region annotation.
func NewRegionMatchingAnnotator(
	grafanaURL, grafanaAuthToken string,
	tags []string,
	tagExtractor tagextractor.TagExtractor,
	cache RegionMatcher,
	c httpClient,
	logger *log.Logger,
) Annotator {
	if len(tags) == 1 && tags[0] == "" {
		tags = nil
	}

	return &regionMatchingAnnotator{
		grafanaURL:       grafanaURL,
		grafanaAuthToken: grafanaAuthToken,
		tags:             tags,
		tagExtractor:     tagExtractor,
		cache:            cache,
		client:           c,
		logger:           logger,
	}
}

func (a *regionMatchingAnnotator) Post(annotation string, time time.Time) (int, error) {
	url := fmt.Sprintf("%s/api/annotations", a.grafanaURL)
	trimmedAnnotation, annotationTags := a.tagExtractor.Extract(annotation)
	ga := grafanaAnnotation{
		Text: trimmedAnnotation,
		Tags: mergeTags(a.tags, annotationTags),
		Time: time.UnixNano() / 1000000,
	}
	id := a.cache.Match(annotation)

	reqType := "POST"
	if id != -1 {
		reqType = "PATCH"
		ga.Time = 0
		ga.TimeEnd = time.UnixNano() / 1000000
		url = fmt.Sprintf("%s/%d", url, id)
	}

	jsonBytes, err := json.Marshal(ga)
	if err != nil {
		a.logger.Printf("Error marshalling Grafana annotation: %v\n", err)
		return -1, err
	}
	bodyReader := bytes.NewReader(jsonBytes)
	req, err := http.NewRequest(reqType, url, bodyReader)
	if err != nil {
		a.logger.Printf("Error creating Grafana annotation request: %v\n", err)
		return -1, err
	}

	req.Header.Set("Content-Type", "application/json")
	if a.grafanaAuthToken != "" {
		req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", a.grafanaAuthToken))
	}

	resp, err := a.client.Do(req)
	if err != nil {
		a.logger.Printf("Error creating Grafana annotation at %s: %v\n", url, err)
		return -1, err
	}
	defer closeRespBody(resp)

	if resp.StatusCode < 300 {
		body, readErr := io.ReadAll(resp.Body)
		if readErr != nil {
			return -1, fmt.Errorf("reading response body: %w", readErr)
		}

		var response struct {
			ID      int    `json:"id"`
			Message string `json:"message"`
		}
		err = json.Unmarshal(body, &response)
		if err != nil {
			return -1, fmt.Errorf("unmarshaling response body: %w", err)
		}

		if id == -1 {
			a.cache.Add(response.ID, annotation)
		}

		a.logger.Printf("%s (status: %q), ID: %d\n", response.Message, resp.Status, response.ID)
		return response.ID, nil
	}

	apiErr := &APIError{
		StatusCode: resp.StatusCode,
		Status:     resp.Status,
		URL:        url,
		RetryAfter: parseRetryAfter(resp.Header),
	}
	// Drain the error response body so the connection can be reused by a
	// later retry.
	if resp.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrBodyDrain))
	}
	a.logger.Printf("Error creating Grafana annotation at %s: HTTP %d %q\n", url, resp.StatusCode, resp.Status)
	return -1, apiErr
}

// closeRespBody closes a response body when the client returned one. Mocked
// clients may return responses without a body.
func closeRespBody(resp *http.Response) {
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
}

// parseRetryAfter returns the delay requested by the Retry-After header. It
// accepts both delta-seconds and HTTP-date formats, and returns 0 when the
// header is missing, malformed, or already in the past.
func parseRetryAfter(header http.Header) time.Duration {
	value := header.Get("Retry-After")
	if value == "" {
		return 0
	}

	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}

	if date, err := http.ParseTime(value); err == nil {
		if delay := time.Until(date); delay > 0 {
			return delay
		}
	}

	return 0
}

func mergeTags(t1 []string, t2 []string) []string {
	keys := make(map[string]bool)
	list := make([]string, 0, len(t1)+len(t2))

	// If the key(values of the slice) is not equal
	// to the already present value in new slice (list)
	// then we append it. else we jump on another element.
	for _, entry := range append(t1, t2...) {
		if _, value := keys[entry]; !value {
			keys[entry] = true
			list = append(list, entry)
		}
	}
	return list
}
