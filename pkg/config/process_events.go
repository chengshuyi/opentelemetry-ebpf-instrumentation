// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package config

// ProcessEventsConfig 配置 Config v2 的进程事件采集。
type ProcessEventsConfig struct {
	Enabled          bool
	IncludeArguments bool
}
