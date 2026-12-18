package httputil

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/klauspost/compress/zstd"
)

const (
	requestBodyReadInitCap    = 512
	requestBodyReadMaxInitCap = 1 << 20
	jsonUTF8BOMLen            = 3
	// maxDecompressedBodySize limits the decompressed request body to 64 MB
	// to prevent decompression bomb attacks.
	maxDecompressedBodySize = 64 << 20
)

type preReadRequestBody struct {
	*bytes.Reader
	data []byte
}

// PreReadBytes borrows the bounded, unconsumed middleware buffer for routing only.
func PreReadBytes(req *http.Request) []byte {
	if req != nil {
		if b, ok := req.Body.(*preReadRequestBody); ok && b.Len() == len(b.data) {
			return b.data
		}
	}
	return nil
}

func (b *preReadRequestBody) Close() error { return nil }

// RestorePreReadRequestBody lets gateway handlers consume the bounded request
// body without allocating another copy after an ingress policy check.
func RestorePreReadRequestBody(req *http.Request, data []byte) {
	req.Body = &preReadRequestBody{Reader: bytes.NewReader(data), data: data}
	req.ContentLength = int64(len(data))
	req.Header.Del("Content-Length")
}

// ReadRequestBodyWithPrealloc reads request body with preallocated buffer based
// on content length, transparently decoding any Content-Encoding the upstream
// client used to compress the body (zstd, gzip, deflate).
func ReadRequestBodyWithPrealloc(req *http.Request) ([]byte, error) {
	return ReadBoundedRequestBody(req, 0)
}

// ReadBoundedRequestBody also limits the decoded body during decompression.
// A non-positive limit uses the default maximum decoded size.
func ReadBoundedRequestBody(req *http.Request, maxBytes int64) ([]byte, error) {
	if req == nil || req.Body == nil {
		return nil, nil
	}

	if body, ok := req.Body.(*preReadRequestBody); ok {
		start := len(body.data) - body.Len()
		if maxBytes > 0 && int64(body.Len()) > maxBytes {
			return nil, &http.MaxBytesError{Limit: maxBytes}
		}
		_, _ = body.Seek(0, io.SeekEnd)
		return body.data[start:], nil
	}

	capHint := requestBodyReadInitCap
	if req.ContentLength > 0 {
		switch {
		case req.ContentLength < int64(requestBodyReadInitCap):
			capHint = requestBodyReadInitCap
		case req.ContentLength > int64(requestBodyReadMaxInitCap):
			capHint = requestBodyReadMaxInitCap
		default:
			capHint = int(req.ContentLength)
		}
	}

	scope := BodyReservationFromContext(req.Context())
	var reader io.Reader = req.Body
	if maxBytes > 0 && maxBytes < math.MaxInt64 {
		reader = io.LimitReader(reader, maxBytes+1)
		capHint = int(min(int64(capHint), maxBytes+1))
	}
	raw, err := readRequestBodyChunks(reader, capHint, scope)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && int64(len(raw)) > maxBytes {
		return nil, &http.MaxBytesError{Limit: maxBytes}
	}

	enc := strings.ToLower(strings.TrimSpace(req.Header.Get("Content-Encoding")))
	if enc == "" || enc == "identity" {
		return raw, nil
	}

	decoded, err := decompressRequestBody(enc, raw, maxBytes, scope)
	if err != nil {
		return nil, fmt.Errorf("decode Content-Encoding %q: %w", enc, err)
	}

	req.Header.Del("Content-Encoding")
	req.Header.Del("Content-Length")
	req.ContentLength = int64(len(decoded))

	return decoded, nil
}

// Grow in bounded chunks; never allocate an untrusted Content-Length eagerly.
// Assemble only once so large inline images don't repeatedly double a buffer.
func readRequestBodyChunks(reader io.Reader, capacity int, scopes ...*BodyReservation) ([]byte, error) {
	var scope *BodyReservation
	if len(scopes) > 0 {
		scope = scopes[0]
	}
	if capacity < requestBodyReadInitCap {
		capacity = requestBodyReadInitCap
	}
	if capacity > requestBodyReadMaxInitCap {
		capacity = requestBodyReadMaxInitCap
	}
	var chunks [][]byte
	total, emptyReads := 0, 0
	for {
		if err := scope.Reserve(int64(capacity)); err != nil {
			return nil, err
		}
		chunk := make([]byte, capacity)
		n := 0
		var err error
		for n < len(chunk) && err == nil {
			var read int
			read, err = reader.Read(chunk[n:])
			n += read
			if read == 0 && err == nil {
				emptyReads++
				if emptyReads >= 100 {
					return nil, io.ErrNoProgress
				}
			} else {
				emptyReads = 0
			}
		}
		if err != nil && err != io.EOF {
			return nil, err
		}
		if n > 0 {
			chunks = append(chunks, chunk[:n])
			total += n
		}
		if err == io.EOF {
			if len(chunks) == 0 {
				return []byte{}, nil
			}
			if len(chunks) == 1 {
				return chunks[0], nil
			}
			if err := scope.Reserve(int64(total)); err != nil {
				return nil, err
			}
			body := make([]byte, total)
			offset := 0
			for _, part := range chunks {
				offset += copy(body[offset:], part)
			}
			return body, nil
		}
		capacity = min(capacity*2, requestBodyReadMaxInitCap)
	}
}

// ReadLenientJSONRequestBodyWithPrealloc reads a request body and normalizes
// raw JSON string control bytes before strict JSON validation.
func ReadLenientJSONRequestBodyWithPrealloc(req *http.Request, maxNormalizedBytes int64) ([]byte, error) {
	body, err := ReadRequestBodyWithPrealloc(req)
	if err != nil {
		return nil, err
	}
	scope := BodyReservationFromContext(req.Context())
	if scope != nil {
		// Only reserve normalization storage if a raw control byte may require a copy.
		for _, b := range body {
			if isJSONControlByte(b) {
				if err := scope.Reserve(int64(len(body)) * 6); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	return NormalizeLenientJSONRequestBody(body, maxNormalizedBytes)
}

func decompressRequestBody(encoding string, raw []byte, maxBytes int64, scope *BodyReservation) ([]byte, error) {
	window := int64(64 << 10)
	if encoding == "zstd" {
		window = 8 << 20
	}
	if err := scope.Reserve(window); err != nil {
		return nil, err
	}
	switch encoding {
	case "zstd":
		dec, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderMaxWindow(8<<20), zstd.WithDecoderConcurrency(1))
		if err != nil {
			return nil, err
		}
		defer dec.Close()
		return readDecompressedBody(dec, maxBytes, scope)
	case "gzip", "x-gzip":
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer func() { _ = gr.Close() }()
		return readDecompressedBody(gr, maxBytes, scope)
	case "deflate":
		zr, err := zlib.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		defer func() { _ = zr.Close() }()
		return readDecompressedBody(zr, maxBytes, scope)
	default:
		return nil, errors.New("unsupported Content-Encoding")
	}
}

func readDecompressedBody(r io.Reader, maxBytes int64, scope *BodyReservation) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > maxDecompressedBodySize {
		maxBytes = maxDecompressedBodySize
	}
	r = io.LimitReader(r, maxBytes+1)
	var body []byte
	var err error
	if scope == nil {
		body, err = io.ReadAll(r)
	} else {
		body, err = readRequestBodyChunks(r, requestBodyReadInitCap, scope)
	}
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, &http.MaxBytesError{Limit: maxBytes}
	}
	return body, nil
}

// NormalizeLenientJSONRequestBody escapes raw control bytes that broken
// OpenAI-compatible clients sometimes place inside JSON strings. Both the
// input body and normalized output are capped by maxNormalizedBytes.
func NormalizeLenientJSONRequestBody(body []byte, maxNormalizedBytes int64) ([]byte, error) {
	if maxNormalizedBytes <= 0 {
		maxNormalizedBytes = maxDecompressedBodySize
	}

	body = trimUTF8BOM(body)
	if len(body) == 0 {
		return body, nil
	}
	if int64(len(body)) > maxNormalizedBytes {
		return nil, &http.MaxBytesError{Limit: maxNormalizedBytes}
	}

	var out []byte
	inString := false
	escaped := false
	for i, b := range body {
		if inString && isJSONControlByte(b) {
			if out == nil {
				capHint := len(body) + 6
				if int64(capHint) > maxNormalizedBytes {
					capHint = int(maxNormalizedBytes)
				}
				out = make([]byte, 0, capHint)
				out = append(out, body[:i]...)
			}
			if int64(len(out)+6) > maxNormalizedBytes {
				return nil, &http.MaxBytesError{Limit: maxNormalizedBytes}
			}
			out = appendJSONUnicodeEscape(out, b)
			escaped = false
			continue
		}

		switch {
		case escaped:
			escaped = false
		case inString && b == '\\':
			escaped = true
		case b == '"':
			inString = !inString
		}

		if out != nil {
			if int64(len(out)+1) > maxNormalizedBytes {
				return nil, &http.MaxBytesError{Limit: maxNormalizedBytes}
			}
			out = append(out, b)
		}
	}
	if out != nil {
		return out, nil
	}
	return body, nil
}

func trimUTF8BOM(body []byte) []byte {
	if len(body) >= jsonUTF8BOMLen && body[0] == 0xef && body[1] == 0xbb && body[2] == 0xbf {
		return body[jsonUTF8BOMLen:]
	}
	return body
}

func isJSONControlByte(b byte) bool {
	return b < 0x20 || b == 0x7f
}

func appendJSONUnicodeEscape(dst []byte, b byte) []byte {
	const hex = "0123456789abcdef"
	return append(dst, '\\', 'u', '0', '0', hex[b>>4], hex[b&0x0f])
}
