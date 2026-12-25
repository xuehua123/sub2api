//go:build unit

package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUsageExportReadDBConfig_DSN(t *testing.T) {
	cfg := &UsageExportReadDBConfig{
		Host:                    "10.77.0.3",
		Port:                    5432,
		User:                    "sub2api_export_ro",
		Password:                "p@ss 'with' \\space",
		DBName:                  "sub2api",
		SSLMode:                 "disable",
		StatementTimeoutSeconds: 15,
	}
	require.True(t, cfg.IsConfigured())

	dsn := cfg.DSN()
	require.Contains(t, dsn, "host='10.77.0.3'")
	require.Contains(t, dsn, "port=5432")
	require.Contains(t, dsn, "user='sub2api_export_ro'")
	require.Contains(t, dsn, `password='p@ss \'with\' \\space'`)
	require.Contains(t, dsn, "application_name=sub2api_usage_export")
	require.Contains(t, dsn, "default_transaction_read_only=on")
	require.Contains(t, dsn, "statement_timeout=15000")

	empty := &UsageExportReadDBConfig{}
	require.False(t, empty.IsConfigured())
}
