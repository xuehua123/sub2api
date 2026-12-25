package service

import (
	"archive/zip"
	"bufio"
	"compress/flate"
	"encoding/csv"
	"fmt"
	"io"
	"os"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// streamingExportWriter 实现恒定内存（< 1 MB）的流式导出写出器：
//   - 行数 <= autoZipThreshold 时，直接写入单个带 UTF-8 BOM 的 .csv 文件（Excel 双击直开）；
//   - 一旦行数超过 autoZipThreshold，无缝升级为流式 .zip（flate.BestSpeed 极低 CPU 压缩），
//     并每满 zipSplitRows（默认 50 万行）自动切分新子文件 part-01.csv、part-02.csv...，
//     彻底规避 Excel 104 万行单表上限。
type streamingExportWriter struct {
	store            UsageExportFileStore
	fileStem         string
	headers          []string
	autoZipThreshold int64 // <= 0 表示永不自动转 zip（例如汇总报表）
	zipSplitRows     int64

	totalRows int64
	partRows  int64
	partCount int
	inZip     bool
	finished  bool

	// 纯 CSV 模式句柄
	csvPath string
	csvFile *os.File
	csvBuf  *bufio.Writer
	csvW    *csv.Writer

	// 分卷 ZIP 模式句柄
	zipPath     string
	zipFile     *os.File
	zipBuf      *bufio.Writer
	zipW        *zip.Writer
	zipEntryCSV *csv.Writer
}

func newStreamingExportWriter(
	store UsageExportFileStore,
	fileStem string,
	headers []string,
	autoZipThreshold int64,
	zipSplitRows int64,
) (*streamingExportWriter, error) {
	if zipSplitRows <= 0 {
		zipSplitRows = 500000
	}
	tmpPath, err := store.CreateTempFile("export-csv")
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	if _, err := bw.Write(utf8BOM); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	cw := csv.NewWriter(bw)
	sanitizedHeaders := make([]string, len(headers))
	for i, h := range headers {
		sanitizedHeaders[i] = SanitizeCSVCell(h)
	}
	if err := cw.Write(sanitizedHeaders); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}
	return &streamingExportWriter{
		store:            store,
		fileStem:         fileStem,
		headers:          sanitizedHeaders,
		autoZipThreshold: autoZipThreshold,
		zipSplitRows:     zipSplitRows,
		partCount:        1,
		csvPath:          tmpPath,
		csvFile:          f,
		csvBuf:           bw,
		csvW:             cw,
	}, nil
}

func (w *streamingExportWriter) WriteRow(cells []string) error {
	if w.finished {
		return fmt.Errorf("writer already finished")
	}

	if !w.inZip && w.autoZipThreshold > 0 && w.totalRows >= w.autoZipThreshold {
		if err := w.upgradeToZip(); err != nil {
			return err
		}
	}

	if w.inZip && w.partRows >= w.zipSplitRows {
		if err := w.openNextZipPart(); err != nil {
			return err
		}
	}

	sanitized := make([]string, len(cells))
	for i, cell := range cells {
		sanitized[i] = SanitizeCSVCell(cell)
	}

	if w.inZip {
		if err := w.zipEntryCSV.Write(sanitized); err != nil {
			return err
		}
	} else {
		if err := w.csvW.Write(sanitized); err != nil {
			return err
		}
	}
	w.totalRows++
	w.partRows++
	return nil
}

func (w *streamingExportWriter) upgradeToZip() error {
	// 先落盘并关闭已写好的前 N 行临时 CSV
	w.csvW.Flush()
	if err := w.csvW.Error(); err != nil {
		return err
	}
	if err := w.csvBuf.Flush(); err != nil {
		return err
	}
	if err := w.csvFile.Close(); err != nil {
		return err
	}
	w.csvFile = nil
	w.csvBuf = nil
	w.csvW = nil

	zipPath, err := w.store.CreateTempFile("export-zip")
	if err != nil {
		return err
	}
	zf, err := os.OpenFile(zipPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		_ = os.Remove(zipPath)
		return err
	}
	zbuf := bufio.NewWriterSize(zf, 64*1024)
	zw := zip.NewWriter(zbuf)
	// 使用 flate.BestSpeed：压缩率仍有 5~6 倍，CPU 占用只有默认级别的约 1/4，保护主服务 CPU。
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})

	entryName := fmt.Sprintf("%s-part-01.csv", w.fileStem)
	entryW, err := zw.Create(entryName)
	if err != nil {
		_ = zw.Close()
		_ = zf.Close()
		_ = os.Remove(zipPath)
		return err
	}

	src, err := os.Open(w.csvPath)
	if err != nil {
		_ = zw.Close()
		_ = zf.Close()
		_ = os.Remove(zipPath)
		return err
	}
	_, copyErr := io.Copy(entryW, src)
	_ = src.Close()
	if copyErr != nil {
		_ = zw.Close()
		_ = zf.Close()
		_ = os.Remove(zipPath)
		return copyErr
	}
	_ = os.Remove(w.csvPath)
	w.csvPath = ""

	w.zipPath = zipPath
	w.zipFile = zf
	w.zipBuf = zbuf
	w.zipW = zw
	w.zipEntryCSV = csv.NewWriter(entryW)
	w.inZip = true
	w.partCount = 1
	return nil
}

func (w *streamingExportWriter) openNextZipPart() error {
	if w.zipEntryCSV != nil {
		w.zipEntryCSV.Flush()
		if err := w.zipEntryCSV.Error(); err != nil {
			return err
		}
	}
	w.partCount++
	entryName := fmt.Sprintf("%s-part-%02d.csv", w.fileStem, w.partCount)
	entryW, err := w.zipW.Create(entryName)
	if err != nil {
		return err
	}
	if _, err := entryW.Write(utf8BOM); err != nil {
		return err
	}
	cw := csv.NewWriter(entryW)
	if err := cw.Write(w.headers); err != nil {
		return err
	}
	w.zipEntryCSV = cw
	w.partRows = 0
	return nil
}

// Finish 关闭底层缓冲与归档，返回成品临时文件路径、最终格式（csv 或 zip）及分卷数。
func (w *streamingExportWriter) Finish() (tempPath string, format string, partCount int, err error) {
	if w.finished {
		return "", "", 0, fmt.Errorf("writer already finished")
	}
	w.finished = true

	if w.inZip {
		if w.zipEntryCSV != nil {
			w.zipEntryCSV.Flush()
			if err := w.zipEntryCSV.Error(); err != nil {
				w.cleanupFiles()
				return "", "", 0, err
			}
		}
		if err := w.zipW.Close(); err != nil {
			_ = w.zipFile.Close()
			w.cleanupFiles()
			return "", "", 0, err
		}
		if err := w.zipBuf.Flush(); err != nil {
			_ = w.zipFile.Close()
			w.cleanupFiles()
			return "", "", 0, err
		}
		if err := w.zipFile.Close(); err != nil {
			w.cleanupFiles()
			return "", "", 0, err
		}
		w.zipFile = nil
		return w.zipPath, UsageExportFormatZIP, w.partCount, nil
	}

	w.csvW.Flush()
	if err := w.csvW.Error(); err != nil {
		_ = w.csvFile.Close()
		w.cleanupFiles()
		return "", "", 0, err
	}
	if err := w.csvBuf.Flush(); err != nil {
		_ = w.csvFile.Close()
		w.cleanupFiles()
		return "", "", 0, err
	}
	if err := w.csvFile.Close(); err != nil {
		w.cleanupFiles()
		return "", "", 0, err
	}
	w.csvFile = nil
	return w.csvPath, UsageExportFormatCSV, 1, nil
}

// Abort 在任务失败或取消时立即关闭句柄并删除所有半成品临时文件。
func (w *streamingExportWriter) Abort() {
	if w == nil || w.finished {
		return
	}
	w.finished = true
	if w.zipW != nil {
		_ = w.zipW.Close()
	}
	if w.zipFile != nil {
		_ = w.zipFile.Close()
	}
	if w.csvFile != nil {
		_ = w.csvFile.Close()
	}
	w.cleanupFiles()
}

func (w *streamingExportWriter) cleanupFiles() {
	if w.csvPath != "" {
		_ = os.Remove(w.csvPath)
		w.csvPath = ""
	}
	if w.zipPath != "" {
		_ = os.Remove(w.zipPath)
		w.zipPath = ""
	}
}
