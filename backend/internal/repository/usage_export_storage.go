package repository

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// localUsageExportFileStore 将导出文件持久化在蓝绿共享目录（默认 /app/data/exports）。
type localUsageExportFileStore struct {
	baseDir  string
	maxBytes int64
}

// NewUsageExportFileStore 依据配置创建导出文件存储实现：
// 默认使用本地共享卷（零外部依赖）；若显式开启 use_s3_if_configured 且已配完整 ImageStorage S3 凭证，则走 S3/R2 预签名直链。
func NewUsageExportFileStore(cfg *config.Config) service.UsageExportFileStore {
	baseDir := "/app/data/exports"
	maxGB := 20
	if cfg != nil {
		if d := strings.TrimSpace(cfg.UsageExport.StorageDir); d != "" {
			baseDir = d
		}
		if cfg.UsageExport.MaxLocalStorageGB > 0 {
			maxGB = cfg.UsageExport.MaxLocalStorageGB
		}
		if cfg.UsageExport.UseS3IfConfigured && cfg.ImageStorage.Active() {
			client, err := newS3Client(context.Background(), s3ClientParams{
				Endpoint:        cfg.ImageStorage.Endpoint,
				Region:          cfg.ImageStorage.Region,
				AccessKeyID:     cfg.ImageStorage.AccessKeyID,
				SecretAccessKey: cfg.ImageStorage.SecretAccessKey,
				ForcePathStyle:  cfg.ImageStorage.ForcePathStyle,
			})
			if err == nil {
				prefix := strings.Trim(strings.TrimSpace(cfg.UsageExport.S3Prefix), "/")
				if prefix == "" {
					prefix = "usage-exports"
				}
				return &s3UsageExportFileStore{
					client: client,
					bucket: cfg.ImageStorage.Bucket,
					prefix: prefix,
					tmpDir: filepath.Join(os.TempDir(), "sub2api-usage-exports"),
				}
			}
		}
	}
	return &localUsageExportFileStore{
		baseDir:  baseDir,
		maxBytes: int64(maxGB) * 1024 * 1024 * 1024,
	}
}

func (s *localUsageExportFileStore) Driver() string {
	return service.UsageExportStorageLocal
}

func (s *localUsageExportFileStore) ensureDirs() error {
	if err := os.MkdirAll(s.baseDir, 0o750); err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(s.baseDir, ".tmp"), 0o750)
}

func (s *localUsageExportFileStore) safePath(key string) (string, error) {
	cleaned := filepath.Clean(strings.TrimLeft(strings.TrimSpace(key), `/\`))
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") || filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("invalid export file key: %q", key)
	}
	full := filepath.Join(s.baseDir, cleaned)
	absBase, err := filepath.Abs(s.baseDir)
	if err != nil {
		return "", err
	}
	absFull, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if absFull != absBase && !strings.HasPrefix(absFull, absBase+string(os.PathSeparator)) {
		return "", fmt.Errorf("export file key escapes base directory: %q", key)
	}
	return absFull, nil
}

func (s *localUsageExportFileStore) CheckQuota(_ context.Context) error {
	if s.maxBytes <= 0 {
		return nil
	}
	if err := s.ensureDirs(); err != nil {
		return err
	}
	var total int64
	_ = filepath.WalkDir(s.baseDir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, statErr := d.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	if total >= s.maxBytes {
		return service.ErrUsageExportDiskQuotaExceeded
	}
	return nil
}

func (s *localUsageExportFileStore) CreateTempFile(prefix string) (string, error) {
	if err := s.ensureDirs(); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Join(s.baseDir, ".tmp"), prefix+"-*.tmp")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func (s *localUsageExportFileStore) SaveFromTempFile(_ context.Context, key, tempPath, _ string) (int64, error) {
	if err := s.ensureDirs(); err != nil {
		return 0, err
	}
	dst, err := s.safePath(key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return 0, err
	}
	info, err := os.Stat(tempPath)
	if err != nil {
		return 0, err
	}
	if err := os.Rename(tempPath, dst); err != nil {
		// 跨挂载点兜底复制再删临时文件
		if copyErr := copyFileAtomic(tempPath, dst); copyErr != nil {
			return 0, copyErr
		}
		_ = os.Remove(tempPath)
	}
	return info.Size(), nil
}

func copyFileAtomic(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(dstPath)
		return err
	}
	return dst.Close()
}

func (s *localUsageExportFileStore) Open(_ context.Context, key string) (io.ReadCloser, int64, error) {
	dst, err := s.safePath(key)
	if err != nil {
		return nil, 0, service.ErrUsageExportNotFound
	}
	f, err := os.Open(dst)
	if err != nil {
		if errorsIsNotExist(err) {
			return nil, 0, service.ErrUsageExportExpired
		}
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

func (s *localUsageExportFileStore) PresignDownloadURL(_ context.Context, _, _ string, _ time.Duration) (string, bool, error) {
	return "", false, nil
}

func (s *localUsageExportFileStore) Delete(_ context.Context, key string) error {
	dst, err := s.safePath(key)
	if err != nil {
		return nil
	}
	if err := os.Remove(dst); err != nil && !errorsIsNotExist(err) {
		return err
	}
	return nil
}

func (s *localUsageExportFileStore) CleanupStaleTempFiles(_ context.Context, olderThan time.Duration) error {
	return cleanupStaleTempDir(filepath.Join(s.baseDir, ".tmp"), olderThan)
}

func cleanupStaleTempDir(tmpDir string, olderThan time.Duration) error {
	if olderThan <= 0 {
		olderThan = 2 * time.Hour
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if errorsIsNotExist(err) {
			return nil
		}
		return err
	}
	cutoff := time.Now().Add(-olderThan)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(tmpDir, entry.Name()))
		}
	}
	return nil
}

func errorsIsNotExist(err error) bool {
	return os.IsNotExist(err)
}

// s3UsageExportFileStore 复用 S3/R2 客户端存储导出文件并签发短时下载直链。
type s3UsageExportFileStore struct {
	client *s3.Client
	bucket string
	prefix string
	tmpDir string
}

func (s *s3UsageExportFileStore) Driver() string {
	return service.UsageExportStorageS3
}

func (s *s3UsageExportFileStore) CheckQuota(_ context.Context) error {
	return nil
}

func (s *s3UsageExportFileStore) CreateTempFile(prefix string) (string, error) {
	if err := os.MkdirAll(s.tmpDir, 0o750); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(s.tmpDir, prefix+"-*.tmp")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func (s *s3UsageExportFileStore) fullKey(key string) string {
	cleaned := strings.TrimLeft(path.Clean("/"+strings.TrimSpace(key)), "/")
	return s.prefix + "/" + cleaned
}

func (s *s3UsageExportFileStore) SaveFromTempFile(ctx context.Context, key, tempPath, contentType string) (int64, error) {
	defer func() { _ = os.Remove(tempPath) }()
	f, err := os.Open(tempPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	sizeBytes := info.Size()
	objectKey := s.fullKey(key)
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &s.bucket,
		Key:           &objectKey,
		Body:          f,
		ContentLength: &sizeBytes,
		ContentType:   &contentType,
	})
	if err != nil {
		return 0, fmt.Errorf("upload usage export to S3: %w", err)
	}
	return sizeBytes, nil
}

func (s *s3UsageExportFileStore) Open(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	objectKey := s.fullKey(key)
	res, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    &objectKey,
	})
	if err != nil {
		return nil, 0, err
	}
	var size int64
	if res.ContentLength != nil {
		size = *res.ContentLength
	}
	return res.Body, size, nil
}

func (s *s3UsageExportFileStore) PresignDownloadURL(ctx context.Context, key, fileName string, expiry time.Duration) (string, bool, error) {
	objectKey := s.fullKey(key)
	if expiry <= 0 {
		expiry = 10 * time.Minute
	}
	if fileName == "" {
		fileName = path.Base(objectKey)
	}
	disposition := fmt.Sprintf("attachment; filename=%q", path.Base(fileName))
	presignClient := s3.NewPresignClient(s.client)
	res, err := presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket:                     &s.bucket,
		Key:                        &objectKey,
		ResponseContentDisposition: &disposition,
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", false, err
	}
	return res.URL, true, nil
}

func (s *s3UsageExportFileStore) Delete(ctx context.Context, key string) error {
	objectKey := s.fullKey(key)
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: &s.bucket,
		Key:    &objectKey,
	})
	return err
}

func (s *s3UsageExportFileStore) CleanupStaleTempFiles(_ context.Context, olderThan time.Duration) error {
	return cleanupStaleTempDir(s.tmpDir, olderThan)
}
