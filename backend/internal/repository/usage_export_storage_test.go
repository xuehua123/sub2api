//go:build unit

package repository

import (
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestLocalUsageExportFileStore_SaveOpenDeleteAndTraversalGuard(t *testing.T) {
	dir := t.TempDir()
	store := &localUsageExportFileStore{
		baseDir:  dir,
		maxBytes: 1024 * 1024,
	}

	require.Equal(t, service.UsageExportStorageLocal, store.Driver())
	require.NoError(t, store.CheckQuota(context.Background()))

	tmp, err := store.CreateTempFile("unit")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(tmp, []byte("hello,export\n"), 0o640))

	// 拒绝路径穿越 key
	_, err = store.SaveFromTempFile(context.Background(), "../../escape.csv", tmp, "text/csv")
	require.Error(t, err)
	_, _, err = store.Open(context.Background(), "../escape.csv")
	require.ErrorIs(t, err, service.ErrUsageExportNotFound)

	// 正常落盘、读取、删除
	size, err := store.SaveFromTempFile(context.Background(), "user/u1416/task_1.csv", tmp, "text/csv")
	require.NoError(t, err)
	require.Equal(t, int64(len("hello,export\n")), size)

	// 临时文件应已被移走
	_, statErr := os.Stat(tmp)
	require.True(t, os.IsNotExist(statErr))

	rc, openSize, err := store.Open(context.Background(), "user/u1416/task_1.csv")
	require.NoError(t, err)
	require.Equal(t, size, openSize)
	data, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	require.Equal(t, "hello,export\n", string(data))

	// 水位超限拦截
	store.maxBytes = 5
	require.ErrorIs(t, store.CheckQuota(context.Background()), service.ErrUsageExportDiskQuotaExceeded)

	// 删除后再打开返回已过期，配额恢复
	require.NoError(t, store.Delete(context.Background(), "user/u1416/task_1.csv"))
	_, _, err = store.Open(context.Background(), "user/u1416/task_1.csv")
	require.ErrorIs(t, err, service.ErrUsageExportExpired)
	require.NoError(t, store.CheckQuota(context.Background()))

	// 残留 .tmp 文件按修改时间自动清理，进行中的新鲜临时文件保留
	staleTmp, err := store.CreateTempFile("stale")
	require.NoError(t, err)
	oldTime := time.Now().Add(-3 * time.Hour)
	require.NoError(t, os.Chtimes(staleTmp, oldTime, oldTime))

	freshTmp, err := store.CreateTempFile("fresh")
	require.NoError(t, err)

	require.NoError(t, store.CleanupStaleTempFiles(context.Background(), 2*time.Hour))
	_, err = os.Stat(staleTmp)
	require.True(t, os.IsNotExist(err))
	_, err = os.Stat(freshTmp)
	require.NoError(t, err)
}
