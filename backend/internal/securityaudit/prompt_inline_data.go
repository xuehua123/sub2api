package securityaudit

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"regexp"
	"strings"
)

const (
	// promptInlineImagePlaceholder replaces a stripped base64 image payload.
	// The data URI header stays in place so nothing but verified image bytes
	// leaves the scan.
	promptInlineImagePlaceholder = "[image data omitted]"

	// promptInlineImageMinPayloadChars keeps short payloads in the scan. Only
	// large blobs threaten the shared audit deadline, and a short run of
	// base64-alphabet characters is cheap to scan as ordinary text.
	promptInlineImageMinPayloadChars = 256
)

// inlineImageDataURIPattern finds base64 image data URI candidates embedded in
// plain text, including the JSON-escaped form where "/" is written as "\/".
// Only the header is case-insensitive. The payload (group 1) is limited to the
// standard base64 alphabet with padding only at the end, so prose with spaces
// or punctuation is never captured.
var inlineImageDataURIPattern = regexp.MustCompile(
	`(?i:data:image(?:/|\\/)[a-z0-9][a-z0-9.+-]*(?:;[a-z0-9._+-]+=[a-z0-9._+-]*)*;base64,)[ \t\r\n]*((?:[A-Za-z0-9+/]|\\/)+={0,2})`,
)

// sanitizePromptAuditText prepares one extracted text segment for the prompt
// guard. A base64 payload is replaced by a placeholder only when it decodes,
// as a whole, to a complete PNG/JPEG/GIF/WEBP file (signature and trailer).
// Structured input_image parts are already skipped during extraction. The
// data URI header and everything that is not a verified image stays in the
// scan, and the text is never truncated: an over-long prompt keeps the
// existing fail-closed timeout path.
//
// Accepted residual: only the format signature and trailer are verified, not
// the inner structure. A sender can wrap base64-alphabet text (for example
// words joined by "+") in roughly 20 characters of forged framing and hide it
// from the guard. This is accepted because the sender controls the request
// anyway: instructions can already be base64-encoded or sent as structured
// images, which are not audited at all.
func sanitizePromptAuditText(value string) string {
	if value == "" || (!strings.Contains(value, ";base64,") && !strings.Contains(value, ";BASE64,")) {
		return value
	}
	matches := inlineImageDataURIPattern.FindAllStringSubmatchIndex(value, -1)
	if len(matches) == 0 {
		return value
	}
	var out strings.Builder
	last := 0
	for _, match := range matches {
		payloadStart, payloadEnd := match[2], match[3]
		if payloadStart < 0 || !inlineBase64PayloadIsImage(value[payloadStart:payloadEnd]) {
			continue
		}
		_, _ = out.WriteString(value[last:payloadStart])
		_, _ = out.WriteString(promptInlineImagePlaceholder)
		last = payloadEnd
	}
	if last == 0 {
		return value
	}
	_, _ = out.WriteString(value[last:])
	return out.String()
}

type jsonSlashUnescapeReader struct {
	s string
	i int
}

func (r *jsonSlashUnescapeReader) Read(p []byte) (int, error) {
	if r.i >= len(r.s) {
		return 0, io.EOF
	}
	n := 0
	for n < len(p) && r.i < len(r.s) {
		if r.s[r.i] == '\\' && r.i+1 < len(r.s) && r.s[r.i+1] == '/' {
			p[n] = '/'
			r.i += 2
		} else {
			p[n] = r.s[r.i]
			r.i++
		}
		n++
	}
	return n, nil
}

type inlineImageHeadTailSink struct {
	head    [12]byte
	headLen int
	tail    [8]byte
	tailLen int
	total   int64
}

func (w *inlineImageHeadTailSink) Write(p []byte) (int, error) {
	if w.headLen < len(w.head) {
		copied := copy(w.head[w.headLen:], p)
		w.headLen += copied
	}
	if len(p) >= len(w.tail) {
		copy(w.tail[:], p[len(p)-len(w.tail):])
		w.tailLen = len(w.tail)
	} else if len(p) > 0 {
		overflow := w.tailLen + len(p) - len(w.tail)
		if overflow > 0 {
			copy(w.tail[:], w.tail[overflow:w.tailLen])
			w.tailLen -= overflow
		}
		copy(w.tail[w.tailLen:], p)
		w.tailLen += len(p)
	}
	w.total += int64(len(p))
	return len(p), nil
}

// inlineBase64PayloadIsImage strictly decodes the whole payload and requires a
// binary raster image framed by its format signature and trailer. Text-based
// formats such as SVG are deliberately excluded: their decoded content is
// readable markup and must stay in the audit scan.
func inlineBase64PayloadIsImage(payload string) bool {
	if len(payload) < promptInlineImageMinPayloadChars {
		return false
	}
	// base64.NewDecoder validates padding per internal 1024-byte chunk without
	// rejecting data resuming after an '=' aligned to a chunk boundary. Reject
	// any non-padding, non-newline character after the first '=' upfront.
	if eq := strings.IndexByte(payload, '='); eq >= 0 {
		for i := eq + 1; i < len(payload); i++ {
			if payload[i] != '=' && payload[i] != '\r' && payload[i] != '\n' {
				return false
			}
		}
	}
	// Cheap signature check on the first 16 unescaped base64 chars without
	// copying or decoding the entire blob into memory.
	var headEnc [16]byte
	headReader := &jsonSlashUnescapeReader{s: payload}
	if _, err := io.ReadFull(headReader, headEnc[:]); err != nil {
		return false
	}
	var headDec [12]byte
	nHead, err := base64.StdEncoding.Decode(headDec[:], headEnc[:])
	if err != nil || !hasInlineImageSignature(headDec[:nHead]) {
		return false
	}
	// Stream-validate strict RFC 4648 base64 in O(1) memory, retaining only
	// the first 12 bytes, last 8 bytes, and total decoded length.
	var sink inlineImageHeadTailSink
	decoder := base64.NewDecoder(base64.StdEncoding.Strict(), &jsonSlashUnescapeReader{s: payload})
	if _, err := io.Copy(&sink, decoder); err != nil || sink.total == 0 {
		return false
	}
	head := sink.head[:sink.headLen]
	tail := sink.tail[:sink.tailLen]
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return bytes.HasSuffix(tail, []byte("IEND\xaeB`\x82"))
	case bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}):
		return bytes.HasSuffix(tail, []byte{0xff, 0xd9})
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return len(tail) > 0 && tail[len(tail)-1] == 0x3b
	case len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")):
		return sink.total >= 12 && uint64(binary.LittleEndian.Uint32(head[4:8])) == uint64(sink.total-8)
	default:
		return false
	}
}

func hasInlineImageSignature(head []byte) bool {
	return bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")) ||
		bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}) ||
		bytes.HasPrefix(head, []byte("GIF87a")) || bytes.HasPrefix(head, []byte("GIF89a")) ||
		(len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")))
}
