//go:build linux

package prometheus

import (
	"io"
	"log"
	"strings"
	"testing"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testCPURatioExporter(perCPUMetrics bool) *promExporter {
	return &promExporter{ExporterConfig: ExporterConfig{
		Logger:        log.New(io.Discard, "", 0),
		PerCPUMetrics: perCPUMetrics,
	}}
}

func filterMetricsByName(metrics []metric, name string) []metric {
	var filtered []metric
	for _, m := range metrics {
		if m.name == name {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

func TestGetCPURatioMetricsAggregated(t *testing.T) {
	e := testCPURatioExporter(false)

	metrics, err := e.getCPURatioMetrics()
	require.NoError(t, err)

	seconds := filterMetricsByName(metrics, "node_cpu_seconds_total")
	assert.Len(t, seconds, 7)
	for _, m := range seconds {
		assert.NotContains(t, m.attr, "cpu=")
		assert.Equal(t, "counter", m.metricType)
	}

	assert.Len(t, filterMetricsByName(metrics, "node_cpu_count"), 1)
}

func TestGetCPURatioMetricsPerCPU(t *testing.T) {
	e := testCPURatioExporter(true)

	metrics, err := e.getCPURatioMetrics()
	require.NoError(t, err)

	counts, err := cpu.Counts(true)
	require.NoError(t, err)

	seconds := filterMetricsByName(metrics, "node_cpu_seconds_total")
	// The aggregated series plus one series per mode and CPU.
	assert.Len(t, seconds, 7*(counts+1))

	perCPUCount := 0
	for _, m := range seconds {
		if strings.Contains(m.attr, `cpu="`) {
			perCPUCount++
			assert.Equal(t, "counter", m.metricType)
		}
	}
	assert.Equal(t, 7*counts, perCPUCount)

	assert.Len(t, filterMetricsByName(metrics, "node_cpu_count"), 1)
}
