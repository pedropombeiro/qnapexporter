//go:build !linux
// +build !linux

package prometheus

import (
	"github.com/shirou/gopsutil/v4/mem"
)

func getMemInfoMetrics() ([]metric, error) {
	s, err := mem.VirtualMemory()
	if err != nil {
		return nil, err
	}

	// SwapCached, SReclaimable, and PageTables are only populated by Linux.
	metrics := []metric{
		{name: "node_memory_MemTotal_bytes", value: float64(s.Total), metricType: "gauge"},
		{name: "node_memory_MemFree_bytes", value: float64(s.Free), metricType: "gauge"},
		{name: "node_memory_Cached_bytes", value: float64(s.Cached), metricType: "gauge"},
		{name: "node_memory_Active_bytes", value: float64(s.Active), metricType: "gauge"},
		{name: "node_memory_Inactive_bytes", value: float64(s.Inactive), metricType: "gauge"},
		{name: "node_memory_SwapTotal_bytes", value: float64(s.SwapTotal), metricType: "gauge"},
		{name: "node_memory_SwapFree_bytes", value: float64(s.SwapFree), metricType: "gauge"},
		{name: "node_memory_MemAvailable_bytes", value: float64(s.Available), metricType: "gauge"},
	}

	return metrics, nil
}
