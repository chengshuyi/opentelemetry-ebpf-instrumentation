// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package instrumenter

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/obi/pkg/appolly/app"
	"go.opentelemetry.io/obi/pkg/appolly/app/request"
	"go.opentelemetry.io/obi/pkg/appolly/discover"
	"go.opentelemetry.io/obi/pkg/appolly/services"
	"go.opentelemetry.io/obi/pkg/export/otel/otelcfg"
	"go.opentelemetry.io/obi/pkg/kube/kubeflags"
	"go.opentelemetry.io/obi/pkg/metadata"
	"go.opentelemetry.io/obi/pkg/obi"
	"go.opentelemetry.io/obi/pkg/pipe/global"
	"go.opentelemetry.io/obi/pkg/pipe/msg"
	"go.opentelemetry.io/obi/pkg/transform"
)

func TestApplicationPipelineEnabled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		process  bool
		updater  bool
		dynamic  bool
		external bool
		traces   bool
		empty    bool
		want     bool
	}{
		{name: "process-only", process: true},
		{name: "process-only-updater", process: true, updater: true},
		{name: "process-with-traces-updater", process: true, updater: true, traces: true, want: true},
		{name: "process-with-external-consumer", process: true, updater: true, external: true, want: true},
		{name: "legacy-updater-empty-selection", updater: true, empty: true, want: true},
		{name: "legacy-selection", want: true},
		{name: "dynamic-empty-selection", process: true, dynamic: true, empty: true, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := obi.DefaultConfig
			cfg.ProcessEvents.Enabled = tc.process
			if !tc.empty {
				cfg.Discovery.Instrument = services.GlobDefinitionCriteria{{Path: services.NewGlob("/bin/worker")}}
			}
			if tc.traces {
				cfg.Traces.TracesEndpoint = "http://localhost:4317"
			}
			info := &global.ContextInfo{ExternalSpanExport: tc.external}
			if tc.updater {
				WithCriteriaUpdater(discover.NewCriteriaUpdater(&cfg))(info)
			}
			if tc.dynamic {
				WithDynamicSelector(discover.NewDynamicSelector())(info)
			}
			require.Equal(t, tc.want, applicationPipelineEnabled(&cfg, info))
		})
	}
}

func TestProcessOnlyUpdaterStopsWithoutRequestPipeline(t *testing.T) {
	cfg := obi.DefaultConfig
	cfg.ProcessEvents.Enabled = true
	cfg.Discovery.Instrument = services.GlobDefinitionCriteria{{Path: services.NewGlob("/bin/worker")}}
	updater := discover.NewCriteriaUpdater(&cfg)
	info := &global.ContextInfo{}
	// 缺少日志出口会提前返回，不加载进程探针；仍能验证请求管线未启动。
	err := RunWithContextInfo(t.Context(), &cfg, info, WithCriteriaUpdater(updater))
	require.ErrorContains(t, err, "process events require a logs exporter")
	require.Nil(t, info.AppO11y.EBPFEventContext)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	require.ErrorContains(t, updater.Update(ctx, &cfg), "criteria matcher stopped")
}

func TestServiceNameTemplate(t *testing.T) {
	cfg := &obi.Config{
		Attributes: obi.Attributes{
			Kubernetes: transform.KubernetesDecorator{
				ServiceNameTemplate: "{{asdf}}",
			},
		},
	}

	temp, err := buildServiceNameTemplate(cfg)
	assert.Nil(t, temp)
	if assert.Error(t, err) {
		assert.Equal(t, `unable to parse service name template: template: serviceNameTemplate:1: function "asdf" not defined`, err.Error())
	}

	cfg.Attributes.Kubernetes.ServiceNameTemplate = `{{- if eq .Meta.Pod nil }}{{.Meta.Name}}{{ else }}{{- .Meta.Namespace }}/{{ index .Meta.Labels "app.kubernetes.io/name" }}/{{ index .Meta.Labels "app.kubernetes.io/component" -}}{{ if .ContainerName }}/{{ .ContainerName -}}{{ end -}}{{ end -}}`
	temp, err = buildServiceNameTemplate(cfg)

	require.NoError(t, err)
	assert.NotNil(t, temp)

	cfg.Attributes.Kubernetes.ServiceNameTemplate = ""
	temp, err = buildServiceNameTemplate(cfg)
	require.NoError(t, err)
	assert.Nil(t, temp)
}

// TestRun_WithDynamicSelector verifies that when the caller passes a selector via
// WithDynamicSelector, Run uses it and the caller can add/remove PIDs on it directly—
// no callback or reference to the instrumenter is needed.
func TestRun_WithDynamicSelector(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sel := discover.NewDynamicSelector()
	cfg := &obi.Config{
		ChannelBufferLen: 1,
		Traces:           otelcfg.TracesConfig{TracesEndpoint: "http://localhost:0"},
		Discovery: services.DiscoveryConfig{
			Instrument: services.GlobDefinitionCriteria{
				services.GlobAttributes{Name: "test-svc", OpenPorts: services.IntEnum{Ranges: []services.IntRange{{Start: 8080}}}},
			},
		},
	}
	require.True(t, cfg.Enabled(obi.FeatureAppO11y), "test config must enable App O11y")

	opts := []Option{WithDynamicSelector(sel)}
	done := make(chan struct{})
	go func() {
		_ = Run(ctx, cfg, opts...)
		close(done)
	}()

	time.Sleep(2 * time.Second)
	sel.AddPIDs(42, 100)
	sel.AddPIDs(42, 200)
	sel.RemovePIDs(42)
	sel.RemovePIDs(999)
	pids, ok := sel.GetPIDs()
	require.True(t, ok)
	assert.Equal(t, []app.PID{100, 200}, pids)
	cancel()
	<-done
}

func TestRunWithContextInfo_ExternalSpanExport(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []Option
		want bool
	}{
		{name: "default export queue", want: false},
		{
			name: "overridden export queue",
			opts: []Option{OverrideAppExportQueue(msg.NewQueue[[]request.Span]())},
			want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// no features enabled: Run applies the options and returns without starting a pipeline
			cfg := &obi.Config{}
			require.False(t, cfg.Enabled(obi.FeatureAppO11y))
			ctxInfo := &global.ContextInfo{}

			require.NoError(t, RunWithContextInfo(t.Context(), cfg, ctxInfo, tc.opts...))

			assert.Equal(t, tc.want, ctxInfo.ExternalSpanExport)
		})
	}
}

func TestBuildCommonContextInfo_EBPFReverseDNS(t *testing.T) {
	cfg := obi.DefaultConfig
	cfg.Attributes.MetadataRetry = metadata.RetryConfig{Timeout: time.Millisecond}
	cfg.Attributes.Kubernetes.Enable = kubeflags.EnabledFalse

	ctxInfo, err := BuildCommonContextInfo(t.Context(), &cfg)
	require.NoError(t, err)
	assert.NotNil(t, ctxInfo.EBPFReverseDNS)
}
