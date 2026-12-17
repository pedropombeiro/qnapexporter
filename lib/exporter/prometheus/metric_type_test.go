package prometheus

import (
	"io"
	"log"
	"testing"

	"github.com/pedropombeiro/qnapexporter/lib/exporter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// untypedMetricNames returns the names of the metrics that have no metricType.
func untypedMetricNames(metrics []metric) []string {
	var untyped []string
	for _, m := range metrics {
		if m.metricType == "" {
			untyped = append(untyped, m.name)
		}
	}
	return untyped
}

// TestUntypedMetricDetection proves the guard's red branch: an intentionally
// untyped metric from a mocked collector gets flagged.
func TestUntypedMetricDetection(t *testing.T) {
	mockFn := new(mockFetchMetricFn)
	mockFn.On("Execute").Return([]metric{
		{name: "node_intentionally_untyped", value: 1},
		{name: "node_typed", value: 2, metricType: "gauge"},
	}, nil)

	metrics, err := mockFn.Execute()
	require.NoError(t, err)
	assert.Equal(t, []string{"node_intentionally_untyped"}, untypedMetricNames(metrics))
}

// TestAllCollectorsDeclareMetricTypes loads every collector and fails on any
// metric with an empty metricType. Collectors that need the QNAP environment
// and error out on the test machine get skipped.
func TestAllCollectorsDeclareMetricTypes(t *testing.T) {
	e, ok := NewExporter(ExporterConfig{Logger: log.New(io.Discard, "", 0)}, &exporter.Status{}).(*promExporter)
	require.True(t, ok)

	for name, fn := range e.fns {
		metrics, err := fn()
		if err != nil {
			t.Logf("collector %q skipped: %v", name, err)
			continue
		}
		assert.Emptyf(t, untypedMetricNames(metrics), "collector %q emits metrics without a metricType", name)
	}
}
