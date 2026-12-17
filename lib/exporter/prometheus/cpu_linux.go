package prometheus

import (
	"fmt"

	"github.com/shirou/gopsutil/v4/cpu"
)

func (e *promExporter) getCPURatioMetrics() ([]metric, error) {
	counts, err := cpu.Counts(true)
	if err != nil {
		return nil, err
	}

	a, err := cpu.Times(e.PerCPUMetrics)
	if err != nil {
		return nil, err
	}

	var metrics []metric
	if e.PerCPUMetrics {
		// cpu.Times(true) returns one entry per CPU. Sum them to keep the
		// aggregated series alongside the per-CPU ones.
		var total cpu.TimesStat
		for _, s := range a {
			total.User += s.User
			total.Nice += s.Nice
			total.System += s.System
			total.Idle += s.Idle
			total.Iowait += s.Iowait
			total.Irq += s.Irq
			total.Softirq += s.Softirq
		}
		metrics = append(metrics, cpuTimeMetrics("", total)...)
		for i, s := range a {
			metrics = append(metrics, cpuTimeMetrics(fmt.Sprintf(`cpu="%d"`, i), s)...)
		}
	} else {
		metrics = append(metrics, cpuTimeMetrics("", a[0])...)
	}

	metrics = append(metrics, metric{
		name:       "node_cpu_count",
		value:      float64(counts),
		metricType: "gauge",
	})

	return metrics, nil
}

// cpuTimeMetrics returns the node_cpu_seconds_total series for one CPU. When
// cpuLabel is empty the series carry no cpu label and aggregate all CPUs.
func cpuTimeMetrics(cpuLabel string, s cpu.TimesStat) []metric {
	attr := func(mode string) string {
		if cpuLabel == "" {
			return fmt.Sprintf(`mode=%q`, mode)
		}
		return fmt.Sprintf(`%s,mode=%q`, cpuLabel, mode)
	}

	metrics := make([]metric, 0, 7)
	for _, mode := range []struct {
		name  string
		value float64
	}{
		{"user", float64(s.User)},
		{"nice", float64(s.Nice)},
		{"system", float64(s.System)},
		{"idle", float64(s.Idle)},
		{"iowait", float64(s.Iowait)},
		{"irq", float64(s.Irq)},
		{"softirq", float64(s.Softirq)},
	} {
		metrics = append(metrics, metric{
			name:       "node_cpu_seconds_total",
			attr:       attr(mode.name),
			metricType: "counter",
			value:      mode.value,
		})
	}

	return metrics
}
