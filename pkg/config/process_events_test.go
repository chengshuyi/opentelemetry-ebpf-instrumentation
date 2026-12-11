// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProcessEventsConfigDefaults(t *testing.T) {
	cfg := ProcessEventsConfig{}
	require.False(t, cfg.Enabled)
	require.False(t, cfg.IncludeArguments)
}
