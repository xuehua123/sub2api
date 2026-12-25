package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const usageExportDownloadTokenTTL = 2 * time.Minute

func (s *UsageExportService) downloadSigningKey() []byte {
	secret := "sub2api-dev-export-fallback-secret"
	if s != nil && s.cfg != nil && strings.TrimSpace(s.cfg.JWT.Secret) != "" {
		secret = s.cfg.JWT.Secret
	}
	sum := sha256.Sum256([]byte("sub2api-usage-export-download-v1\x00" + secret))
	return sum[:]
}

// SignDownloadToken 为指定任务与请求者签发短时（2 分钟）HMAC-SHA256 下载能力凭证。
func (s *UsageExportService) SignDownloadToken(taskID int64, scope string, requesterUserID int64) string {
	exp := s.now().Add(usageExportDownloadTokenTTL).Unix()
	payload := fmt.Sprintf("%d:%s:%d:%d", taskID, scope, requesterUserID, exp)
	mac := hmac.New(sha256.New, s.downloadSigningKey())
	_, _ = mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	encodedPayload := base64.RawURLEncoding.EncodeToString([]byte(payload))
	return encodedPayload + "." + sig
}

// VerifyDownloadToken 校验短时下载凭证并返回绑定的 scope 与 userID。
func (s *UsageExportService) VerifyDownloadToken(taskID int64, token string) (scope string, requesterUserID int64, ok bool) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 2 {
		return "", 0, false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", 0, false
	}
	gotSig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", 0, false
	}
	mac := hmac.New(sha256.New, s.downloadSigningKey())
	_, _ = mac.Write(payloadBytes)
	expectedSig := mac.Sum(nil)
	if !hmac.Equal(gotSig, expectedSig) {
		return "", 0, false
	}

	fields := strings.Split(string(payloadBytes), ":")
	if len(fields) != 4 {
		return "", 0, false
	}
	tid, err1 := strconv.ParseInt(fields[0], 10, 64)
	uid, err2 := strconv.ParseInt(fields[2], 10, 64)
	exp, err3 := strconv.ParseInt(fields[3], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return "", 0, false
	}
	if tid != taskID || s.now().Unix() > exp {
		return "", 0, false
	}
	sc := fields[1]
	if sc != UsageExportScopeUser && sc != UsageExportScopeAdmin {
		return "", 0, false
	}
	return sc, uid, true
}

// CreateDownloadTicket 为已完成任务签发浏览器原生直连下载 URL：
//   - S3/R2 存储时返回 10 分钟预签名直链；
//   - 本地共享卷时返回带 2 分钟 HMAC 能力凭证的站内流式下载 URL（0 浏览器 JS 内存占用）。
func (s *UsageExportService) CreateDownloadTicket(ctx context.Context, taskID int64, scope string, requesterUserID int64) (downloadURL string, fileName string, err error) {
	if s.repo == nil || s.store == nil {
		return "", "", ErrUsageExportDisabled
	}
	task, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return "", "", err
	}
	if task.Scope != scope {
		return "", "", ErrUsageExportNotFound
	}
	if scope == UsageExportScopeUser && task.CreatedBy != requesterUserID {
		return "", "", ErrUsageExportNotFound
	}
	switch task.Status {
	case UsageExportStatusExpired:
		return "", "", ErrUsageExportExpired
	case UsageExportStatusSucceeded:
	default:
		return "", "", ErrUsageExportNotReady
	}
	if task.ExpiresAt != nil && s.now().After(*task.ExpiresAt) {
		return "", "", ErrUsageExportExpired
	}
	if task.FileKey == nil || strings.TrimSpace(*task.FileKey) == "" {
		return "", "", ErrUsageExportExpired
	}

	fileName = "usage_export.csv"
	if task.FileName != nil && strings.TrimSpace(*task.FileName) != "" {
		fileName = *task.FileName
	}

	if url, ok, err := s.store.PresignDownloadURL(ctx, *task.FileKey, fileName, 10*time.Minute); err != nil {
		return "", "", err
	} else if ok {
		return url, fileName, nil
	}

	token := s.SignDownloadToken(task.ID, scope, requesterUserID)
	return fmt.Sprintf("/api/v1/usage-export-files/%d?token=%s", task.ID, token), fileName, nil
}
