package service

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// codexRequestContentEncoding is the encoding the official Codex client uses
// for Responses request bodies sent to the ChatGPT Codex backend.
const (
	codexRequestContentEncoding         = "zstd"
	codexRequestCompressionMaxBodyBytes = 64 << 20
	codexRequestCompressionConcurrency  = 4
)

var codexRequestCompressionSlots = make(chan struct{}, codexRequestCompressionConcurrency)

// codexRequestZstdEncoder is shared by all requests. EncodeAll is safe for
// concurrent use; SpeedDefault corresponds to zstd level 3, the level used by
// the official Codex client.
var codexRequestZstdEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil,
		zstd.WithEncoderLevel(zstd.SpeedDefault),
		zstd.WithEncoderConcurrency(codexRequestCompressionConcurrency),
		zstd.WithLowerEncoderMem(true),
	)
})

func hasCodexRequestContentEncoding(h http.Header) bool {
	for k, vals := range h {
		if !strings.EqualFold(k, "Content-Encoding") {
			continue
		}
		for _, v := range vals {
			if strings.TrimSpace(v) != "" {
				return true
			}
		}
	}
	return false
}

// codexResponsesEndpoint is the parsed form of chatgptCodexURL.
var codexResponsesEndpoint = sync.OnceValue(func() *url.URL {
	parsed, err := url.Parse(chatgptCodexURL)
	if err != nil {
		panic(fmt.Sprintf("invalid chatgptCodexURL %q: %v", chatgptCodexURL, err))
	}
	return parsed
})

// isCodexResponsesUpstreamRequest reports whether req targets the ChatGPT Codex
// Responses endpoint itself. Sub-paths such as /compact are left unchanged.
func isCodexResponsesUpstreamRequest(req *http.Request) bool {
	if req == nil || req.URL == nil || req.Method != http.MethodPost {
		return false
	}
	endpoint := codexResponsesEndpoint()
	return strings.EqualFold(req.URL.Scheme, endpoint.Scheme) &&
		strings.EqualFold(req.URL.Host, endpoint.Host) &&
		strings.TrimSuffix(req.URL.Path, "/") == endpoint.Path
}

// applyCodexRequestCompression compresses the final body of an upstream request
// to the ChatGPT Codex Responses endpoint with zstd when the account enables it,
// as the official Codex client does when signed in with ChatGPT. It must run
// after every step that reads or rewrites the request body. Requests that
// already carry a Content-Encoding, have no body, exceed the compression size
// cap, arrive while all compression slots are busy, or target other endpoints
// are forwarded uncompressed (fail-open).
func applyCodexRequestCompression(req *http.Request, account *Account) error {
	if !account.IsCodexRequestCompressionEnabled() || !isCodexResponsesUpstreamRequest(req) {
		return nil
	}
	if req.GetBody == nil || hasCodexRequestContentEncoding(req.Header) {
		return nil
	}
	if req.ContentLength > codexRequestCompressionMaxBodyBytes {
		return nil
	}

	select {
	case codexRequestCompressionSlots <- struct{}{}:
	default:
		return nil
	}
	defer func() { <-codexRequestCompressionSlots }()

	bodyReader, err := req.GetBody()
	if err != nil {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(bodyReader, codexRequestCompressionMaxBodyBytes+1))
	_ = bodyReader.Close()
	if err != nil || len(body) == 0 || len(body) > codexRequestCompressionMaxBodyBytes {
		return nil
	}

	encoder, err := codexRequestZstdEncoder()
	if err != nil {
		return nil
	}
	compressed := encoder.EncodeAll(body, make([]byte, 0, len(body)/4))

	if req.Body != nil {
		_ = req.Body.Close()
	}
	req.Body = io.NopCloser(bytes.NewReader(compressed))
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(compressed)), nil
	}
	req.ContentLength = int64(len(compressed))
	for k := range req.Header {
		if strings.EqualFold(k, "Content-Length") || strings.EqualFold(k, "Content-Encoding") {
			delete(req.Header, k)
		}
	}
	req.Header.Set("Content-Encoding", codexRequestContentEncoding)
	return nil
}
