package notifications

import (
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pedropombeiro/qnapexporter/lib/notifications/tagextractor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestNewAnnotator(t *testing.T) {
	a := NewRegionMatchingAnnotator(
		"",
		"",
		strings.Split("", ","),
		new(tagextractor.MockTagExtractor),
		new(MockRegionMatcher),
		new(mockHttpClient),
		log.New(io.Discard, "", 0),
	)

	require.NotNil(t, a)
	require.IsType(t, &regionMatchingAnnotator{}, a)
	c := a.(*regionMatchingAnnotator)
	assert.Empty(t, c.tags)
}

//nolint:gocyclo // Table-driven mock callbacks are counted as part of the test's complexity.
func TestPostAnnotation(t *testing.T) {
	testCases := map[string]struct {
		testURL               string
		testAuthToken         string
		tags                  []string
		setupTagExtractorMock func(m *tagextractor.MockTagExtractor)
		setupCacheMock        func(m *MockRegionMatcher)
		setupClientMock       func(m *mockHttpClient)
		notification          string
		expectedID            int
		expectedErr           error
	}{
		"success": {
			testURL:       "http://grafana.example.com",
			testAuthToken: "token1",
			tags:          []string{"tag1", "tag2"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "test notification").
					Once().
					Return("test notification", nil)
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "test notification").
					Once().
					Return(-1, nil)
				m.On("Add", 1, "test notification").
					Once()
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.MatchedBy(func(req *http.Request) bool {
					return assert.Equal(t, "POST", req.Method) &&
						assert.Equal(t, "grafana.example.com", req.Host) &&
						assert.Equal(t, "application/json", req.Header.Get("Content-Type")) &&
						assert.Equal(t, "Bearer token1", req.Header.Get("Authorization")) &&
						assert.Equal(t, `{"tags":["tag1","tag2"],"time":1577880000000,"text":"test notification"}`, readBody(req))
				})).
					Once().
					Return(responseWithBody(`{"id": 1}`), nil)
			},
			notification: "test notification",
			expectedID:   1,
			expectedErr:  nil,
		},
		"patch existing annotation": {
			testURL:       "http://grafana.com",
			testAuthToken: "token2",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "patch notification").
					Once().
					Return("patch notification", nil)
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "patch notification").
					Once().
					Return(98, nil)
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.MatchedBy(func(req *http.Request) bool {
					body := readBody(req)
					return assert.Equal(t, "PATCH", req.Method) &&
						assert.Equal(t, "grafana.com", req.Host) &&
						assert.Equal(t, "/api/annotations/98", req.URL.Path) &&
						assert.Equal(t, "application/json", req.Header.Get("Content-Type")) &&
						assert.Equal(t, "Bearer token2", req.Header.Get("Authorization")) &&
						assert.Contains(t, body, `"tags":["tag1"],`) &&
						assert.Contains(t, body, `"timeEnd":`) &&
						assert.Contains(t, body, `text":"patch notification"}`)
				})).
					Once().
					Return(responseWithBody(`{"id": 98}`), nil)
			},
			notification: "patch notification",
			expectedID:   98,
			expectedErr:  nil,
		},
		"tags are extracted": {
			testURL:       "http://grafana.example.com",
			testAuthToken: "token1",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "[tag2] test notification").
					Once().
					Return("test notification", []string{"tag2"})
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "[tag2] test notification").
					Once().
					Return(-1, nil)
				m.On("Add", 1, "[tag2] test notification").
					Once()
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.MatchedBy(func(req *http.Request) bool {
					return assert.Equal(t, "POST", req.Method) &&
						assert.Equal(t, "grafana.example.com", req.Host) &&
						assert.Equal(t, "application/json", req.Header.Get("Content-Type")) &&
						assert.Equal(t, "Bearer token1", req.Header.Get("Authorization")) &&
						assert.Equal(t, `{"tags":["tag1","tag2"],"time":1577880000000,"text":"test notification"}`, readBody(req))
				})).
					Once().
					Return(responseWithBody(`{"id": 1}`), nil)
			},
			notification: "[tag2] test notification",
			expectedID:   1,
			expectedErr:  nil,
		},
		"tags are extracted and deduplicated": {
			testURL:       "http://grafana.example.com",
			testAuthToken: "token1",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "[tag1] [tag2] [tag3] test notification").
					Once().
					Return("test notification", []string{"tag1", "tag2", "tag3"})
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "[tag1] [tag2] [tag3] test notification").
					Once().
					Return(-1, nil)
				m.On("Add", 1, "[tag1] [tag2] [tag3] test notification").
					Once()
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.MatchedBy(func(req *http.Request) bool {
					return assert.Equal(t, "POST", req.Method) &&
						assert.Equal(t, "grafana.example.com", req.Host) &&
						assert.Equal(t, "application/json", req.Header.Get("Content-Type")) &&
						assert.Equal(t, "Bearer token1", req.Header.Get("Authorization")) &&
						assert.Equal(t, `{"tags":["tag1","tag2","tag3"],"time":1577880000000,"text":"test notification"}`, readBody(req))
				})).
					Once().
					Return(responseWithBody(`{"id": 1}`), nil)
			},
			notification: "[tag1] [tag2] [tag3] test notification",
			expectedID:   1,
			expectedErr:  nil,
		},
		"HTTP client returns error": {
			testURL:       "http://grafana.com",
			testAuthToken: "token2",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "test notification").
					Once().
					Return("test notification", nil)
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "test notification").
					Once().
					Return(-1, nil)
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.Anything).
					Once().
					Return(nil, assert.AnError)
			},
			notification: "test notification",
			expectedID:   -1,
			expectedErr:  assert.AnError,
		},
		"grafana returns error": {
			testURL:       "http://grafana.com",
			testAuthToken: "token2",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "test notification").
					Once().
					Return("test notification", nil)
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "test notification").
					Once().
					Return(-1, nil)
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.Anything).
					Once().
					Return(&http.Response{StatusCode: 404, Status: "Not found"}, nil)
			},
			notification: "test notification",
			expectedID:   -1,
			expectedErr:  &APIError{StatusCode: 404, Status: "Not found", URL: "http://grafana.com/api/annotations"},
		},
		"rate limited response": {
			testURL:       "http://grafana.com",
			testAuthToken: "token2",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "test notification").
					Once().
					Return("test notification", nil)
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "test notification").
					Once().
					Return(-1, nil)
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.Anything).
					Once().
					Return(&http.Response{
						StatusCode: 429,
						Status:     "Too Many Requests",
						Header:     http.Header{"Retry-After": []string{"3"}},
					}, nil)
			},
			notification: "test notification",
			expectedID:   -1,
			expectedErr: &APIError{
				StatusCode: 429,
				Status:     "Too Many Requests",
				URL:        "http://grafana.com/api/annotations",
				RetryAfter: 3 * time.Second,
			},
		},
		"server error response": {
			testURL:       "http://grafana.com",
			testAuthToken: "token2",
			tags:          []string{"tag1"},
			setupTagExtractorMock: func(m *tagextractor.MockTagExtractor) {
				m.On("Extract", "test notification").
					Once().
					Return("test notification", nil)
			},
			setupCacheMock: func(m *MockRegionMatcher) {
				m.On("Match", "test notification").
					Once().
					Return(-1, nil)
			},
			setupClientMock: func(m *mockHttpClient) {
				m.On("Do", mock.Anything).
					Once().
					Return(&http.Response{StatusCode: 503, Status: "Service Unavailable"}, nil)
			},
			notification: "test notification",
			expectedID:   -1,
			expectedErr:  &APIError{StatusCode: 503, Status: "Service Unavailable", URL: "http://grafana.com/api/annotations"},
		},
	}

	for tn, tc := range testCases {
		t.Run(tn, func(t *testing.T) {
			tagExtractorMock := new(tagextractor.MockTagExtractor)
			cacheMock := new(MockRegionMatcher)
			clientMock := new(mockHttpClient)
			defer func() {
				tagExtractorMock.AssertExpectations(t)
				cacheMock.AssertExpectations(t)
				clientMock.AssertExpectations(t)
			}()
			tc.setupTagExtractorMock(tagExtractorMock)
			tc.setupCacheMock(cacheMock)
			tc.setupClientMock(clientMock)

			a := NewRegionMatchingAnnotator(
				tc.testURL,
				tc.testAuthToken,
				tc.tags,
				tagExtractorMock,
				cacheMock,
				clientMock,
				log.New(io.Discard, "", 0),
			)

			id, err := a.Post(tc.notification, time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC))

			if tc.expectedErr == nil {
				assert.NoError(t, err)
				assert.Equal(t, tc.expectedID, id)
			} else {
				assert.Equal(t, tc.expectedErr, err)
			}
		})
	}
}

func readBody(req *http.Request) string {
	body, err := req.GetBody()
	if err != nil {
		return err.Error()
	}

	b, err := io.ReadAll(body)
	if err != nil {
		return err.Error()
	}

	return string(b)
}

func responseWithBody(body string) *http.Response {
	return &http.Response{Body: io.NopCloser(strings.NewReader(body))}
}

func TestMergeTags(t *testing.T) {
	tags := mergeTags(nil, []string{"nas", "SecurityCounselor"})
	assert.Equal(t, []string{"nas", "SecurityCounselor"}, tags)

	tags = mergeTags([]string{"nas", "SecurityCounselor"}, nil)
	assert.Equal(t, []string{"nas", "SecurityCounselor"}, tags)

	tags = mergeTags([]string{"tag1", "tag2"}, []string{"tag2", "tag3"})
	assert.Equal(t, []string{"tag1", "tag2", "tag3"}, tags)
}

func TestIsRetryable(t *testing.T) {
	testCases := map[string]struct {
		err      error
		expected bool
	}{
		"too many requests":     {&APIError{StatusCode: 429}, true},
		"internal server error": {&APIError{StatusCode: 500}, true},
		"service unavailable":   {&APIError{StatusCode: 503}, true},
		"gateway timeout":       {&APIError{StatusCode: 504}, true},
		"bad request":           {&APIError{StatusCode: 400}, false},
		"unauthorized":          {&APIError{StatusCode: 401}, false},
		"not found":             {&APIError{StatusCode: 404}, false},
		"transport error":       {assert.AnError, false},
		"nil":                   {nil, false},
	}

	for tn, tc := range testCases {
		t.Run(tn, func(t *testing.T) {
			assert.Equal(t, tc.expected, IsRetryable(tc.err))
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	testCases := map[string]struct {
		header   http.Header
		expected time.Duration
	}{
		"missing header": {
			header:   http.Header{},
			expected: 0,
		},
		"nil header": {
			header:   nil,
			expected: 0,
		},
		"delta seconds": {
			header:   http.Header{"Retry-After": []string{"7"}},
			expected: 7 * time.Second,
		},
		"zero seconds": {
			header:   http.Header{"Retry-After": []string{"0"}},
			expected: 0,
		},
		"negative seconds": {
			header:   http.Header{"Retry-After": []string{"-5"}},
			expected: 0,
		},
		"malformed value": {
			header:   http.Header{"Retry-After": []string{"soon"}},
			expected: 0,
		},
		"HTTP date in the past": {
			header:   http.Header{"Retry-After": []string{time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat)}},
			expected: 0,
		},
	}

	for tn, tc := range testCases {
		t.Run(tn, func(t *testing.T) {
			assert.Equal(t, tc.expected, parseRetryAfter(tc.header))
		})
	}

	t.Run("HTTP date in the future", func(t *testing.T) {
		header := http.Header{"Retry-After": []string{time.Now().Add(2 * time.Hour).UTC().Format(http.TimeFormat)}}
		delay := parseRetryAfter(header)
		assert.Greater(t, delay, time.Hour)
		assert.LessOrEqual(t, delay, 2*time.Hour)
	})
}
