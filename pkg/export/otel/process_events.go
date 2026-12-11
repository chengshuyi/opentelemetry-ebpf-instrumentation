// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otel // import "go.opentelemetry.io/obi/pkg/export/otel"

import (
	"context"
	"syscall"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"

	"go.opentelemetry.io/obi/pkg/export/attributes"
	"go.opentelemetry.io/obi/pkg/export/otel/otelcfg"
	"go.opentelemetry.io/obi/pkg/pipe/global"
	"go.opentelemetry.io/obi/pkg/pipe/msg"
	"go.opentelemetry.io/obi/pkg/pipe/swarm"
	"go.opentelemetry.io/obi/pkg/processevents"
)

// ProcessEventsReceiver exports process lifecycle observations as structured OTel logs.
func ProcessEventsReceiver(info *global.ContextInfo, cfg otelcfg.LogsConfig, selection attributes.Selection, input *msg.Queue[[]processevents.Event]) swarm.InstanceFunc {
	return logsReceiver(cfg, input, "otel.ProcessEventsReceiver",
		func(emitter *exceptionLogEmitter, ctx context.Context, event *processevents.Event) {
			emitter.emitProcess(ctx, info, selection, event)
		})
}

func (e *exceptionLogEmitter) emitProcess(ctx context.Context, info *global.ContextInfo, selection attributes.Selection, event *processevents.Event) {
	if !event.Service.ExportModes.CanExportLogs() || (event.Name != processevents.Exec && event.Name != processevents.Exit) {
		return
	}
	logger := e.loggerForService(info, selection, &event.Service)
	var record otellog.Record
	record.SetEventName(event.Name)
	record.SetTimestamp(event.Timestamp)
	record.SetObservedTimestamp(event.ObservedTimestamp)
	record.SetSeverity(otellog.SeverityInfo)
	record.SetSeverityText("INFO")
	record.AddAttributes(
		attribute.Int64("process.pid", int64(event.PID)),
		attribute.Int64("obi.process.start_time", int64(event.StartTime)),
		attribute.String("process.command", event.Command),
		semconv.ProcessUserID(int(event.OwnerID)),
	)
	if event.ParentPID != 0 {
		record.AddAttributes(attribute.Int64("process.parent_pid", int64(event.ParentPID)))
	}
	if event.Executable != "" {
		record.AddAttributes(attribute.String("obi.process.executable.path", event.Executable))
	}
	if event.ExecutableTruncated {
		record.AddAttributes(attribute.Bool("obi.process.executable.truncated", true))
	}
	if len(event.Arguments) > 0 {
		record.AddAttributes(attribute.StringSlice("process.command_args", event.Arguments))
	}
	if event.ArgumentsTruncated {
		record.AddAttributes(attribute.Bool("obi.process.arguments.truncated", true))
	}
	if event.Name == processevents.Exit {
		status := syscall.WaitStatus(event.RawExitStatus)
		if status.Exited() {
			record.AddAttributes(attribute.Int("process.exit.code", status.ExitStatus()))
		}
		if status.Signaled() {
			record.AddAttributes(attribute.Int("obi.process.exit.signal", int(status.Signal())))
		}
	}
	logger.Emit(ctx, record)
}
