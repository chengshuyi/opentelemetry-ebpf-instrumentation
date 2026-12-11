// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package schema

// ProcessEvents 控制已有 capture.rules 选中的工作负载的进程事件采集。
type ProcessEvents struct {
	Enabled          bool `yaml:"enabled"`
	IncludeArguments bool `yaml:"include_arguments"`
}
