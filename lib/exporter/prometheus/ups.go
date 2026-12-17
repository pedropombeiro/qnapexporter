package prometheus

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	nut "github.com/robbiet480/go.nut"
)

type upsState struct {
	upsLock   sync.Mutex
	upsClient nut.Client

	upsConnErr          error
	upsConnErrTimestamp time.Time
	upsConnAttempts     int
	upsList             *[]nut.UPS
}

func (e *promExporter) getUpsStatsMetricsWithRetry() ([]metric, error) {
	metrics, err := e.getUpsStatsMetrics()
	var syscallErr *os.SyscallError
	if errors.As(err, &syscallErr) {
		switch syscallErr.Err {
		case syscall.ECONNRESET, syscall.EPIPE:
			metrics, err = e.getUpsStatsMetrics()
		}
	}
	return metrics, err
}

func (e *promExporter) getUpsStatsMetrics() (metrics []metric, err error) {
	e.upsState.upsLock.Lock()
	defer e.upsState.upsLock.Unlock()
	defer func() { e.disconnectUpsOnConnectionError(err) }()

	if e.upsState.upsClient.ProtocolVersion == "" {
		if err := e.connectUps(); err != nil {
			return nil, err
		}
	}

	if e.upsState.upsList == nil {
		upsList, err := e.upsState.upsClient.GetUPSList()
		if err != nil {
			return nil, err
		}
		e.upsState.upsList = &upsList
	}

	if len(*e.upsState.upsList) == 0 {
		return nil, nil
	}

	e.status.Ups = []string{}
	for _, ups := range *e.upsState.upsList {
		e.status.Ups = append(e.status.Ups, ups.Name)

		vars, err := ups.GetVariables()
		if err != nil {
			return nil, err
		}

		if metrics == nil {
			metrics = make([]metric, 0, len(vars)*len(*e.upsState.upsList)+1)
		}

		attr := fmt.Sprintf("ups=%q", ups.Name)

		var status, statusHelp, firmware string
		for _, v := range vars {
			switch v.Name {
			case "ups.status":
				status = v.Value.(string)
				statusHelp = v.Description
				continue
			case "ups.firmware":
				switch val := v.Value.(type) {
				case string:
					firmware = val
				default:
					firmware = fmt.Sprintf("%v", val)
				}
				continue
			}

			value, ok := upsVariableValue(v)
			if !ok {
				continue
			}

			metrics = append(metrics, metric{
				name:       "ups_" + strings.ReplaceAll(v.Name, ".", "_"),
				attr:       attr,
				value:      value,
				help:       v.Description,
				metricType: "gauge",
			})
		}
		metrics = append(metrics, metric{
			name:       "ups_ups_status",
			attr:       fmt.Sprintf(`status=%q,firmware=%q,%s`, status, firmware, attr),
			value:      getUpsStatus(status),
			help:       statusHelp,
			metricType: "gauge",
		})
	}

	return metrics, nil
}

func (e *promExporter) disconnectUpsOnConnectionError(err error) {
	var syscallErr *os.SyscallError
	if !errors.As(err, &syscallErr) {
		return
	}

	switch syscallErr.Err {
	case syscall.ECONNRESET, syscall.EPIPE:
		_, _ = e.upsState.upsClient.Disconnect()
		e.upsState.upsClient.ProtocolVersion = ""
	}
}

func (e *promExporter) connectUps() error {
	if e.upsState.upsConnAttempts >= 10 && time.Since(e.upsState.upsConnErrTimestamp) >= time.Hour {
		e.upsState.upsConnAttempts = 0
	}
	if e.upsState.upsConnAttempts < 10 {
		e.Logger.Println("Connecting to UPS daemon")

		e.upsState.upsConnAttempts++
		e.upsState.upsClient, e.upsState.upsConnErr = nut.Connect("127.0.0.1")
	}
	if e.upsState.upsConnErr != nil {
		e.upsState.upsConnErrTimestamp = time.Now()
		return fmt.Errorf("%w (attempt %d)", e.upsState.upsConnErr, e.upsState.upsConnAttempts)
	}

	return nil
}

func upsVariableValue(variable nut.Variable) (float64, bool) {
	switch variable.Type {
	case "INTEGER":
		return float64(variable.Value.(int64)), true
	case "FLOAT_64":
		return variable.Value.(float64), true
	default:
		return 0, false
	}
}

func getUpsStatus(status string) float64 {
	switch status {
	case "OL":
		return 0
	case "OL CHRG":
		return 1
	case "OB", "LB", "HB", "DISCHRG":
		return 2
	case "OFF":
		return 3
	case "RB":
		return 999
	default:
		return 99
	}
}
