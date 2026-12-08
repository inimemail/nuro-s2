package service

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"slices"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/tidwall/gjson"
)

const (
	goJSONCompressionMinBytes = 16 << 10
	goJSONCompressionMaxBytes = 4 << 20
)

var codexRequestEncoder = sync.OnceValues(func() (*zstd.Encoder, error) {
	return zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(2))
})

var goJSONCompressionSlots = make(chan struct{}, 2)

// Compress the final Go HTTP request without changing the logical request
// body used for cache keys, moderation, protocol translation or retries.
func compressCodexHTTPRequest(req *http.Request, account *Account) {
	if !account.IsOpenAIOAuthLike() || account.IsShadow() || account.IsOpenAIAgentIdentity() {
		return
	}
	if enabled, _ := account.Extra["codex_request_compression"].(bool); !enabled {
		return
	}
	if req == nil || req.URL == nil || req.URL.String() != chatgptCodexURL {
		return
	}
	compressGoJSONRequest(req, "zstd", func(raw []byte) ([]byte, error) {
		encoder, err := codexRequestEncoder()
		if err != nil {
			return nil, err
		}
		return encoder.EncodeAll(raw, nil), nil
	})
}

func (s *OpenAIGatewayService) compressOpenCodeGoHTTPRequest(req *http.Request, account *Account) {
	if !account.IsOpenCodeGo() || account.Type != AccountTypeAPIKey || account.IsShadow() ||
		s.cfg == nil || !slices.Contains(s.cfg.Gateway.UpstreamGzipRequestHosts, "opencode.ai") ||
		req == nil || req.URL == nil {
		return
	}
	switch req.URL.String() {
	case "https://opencode.ai/zen/go/v1/responses", "https://opencode.ai/zen/go/anthropic/v1/messages", "https://opencode.ai/zen/go/v1/messages":
	default:
		return
	}
	compressGoJSONRequest(req, "gzip", func(raw []byte) ([]byte, error) {
		var buf bytes.Buffer
		writer, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if err != nil {
			return nil, err
		}
		_, writeErr := writer.Write(raw)
		closeErr := writer.Close()
		if writeErr != nil {
			return nil, writeErr
		}
		return buf.Bytes(), closeErr
	})
}

func compressGoJSONRequest(req *http.Request, encoding string, encode func([]byte) ([]byte, error)) {
	if req.Method != http.MethodPost ||
		(req.Host != "" && req.Host != req.URL.Host) || req.Body == nil || req.GetBody == nil ||
		req.ContentLength < goJSONCompressionMinBytes || req.ContentLength > goJSONCompressionMaxBytes ||
		len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 || req.Context().Err() != nil {
		return
	}
	contentType, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if contentType != "application/json" {
		return
	}
	for _, header := range []string{"Content-Encoding", "Content-Digest", "Digest", "Content-MD5", "Signature", "Signature-Input"} {
		if len(req.Header.Values(header)) != 0 {
			return
		}
	}
	select {
	case goJSONCompressionSlots <- struct{}{}:
		defer func() { <-goJSONCompressionSlots }()
	default:
		return
	}

	copyBody, err := req.GetBody()
	if err != nil {
		return
	}
	defer copyBody.Close()
	raw, err := io.ReadAll(io.LimitReader(copyBody, req.ContentLength+1))
	if err != nil || int64(len(raw)) != req.ContentLength || req.Context().Err() != nil {
		return
	}
	if encoding == "zstd" && IsExplicitImageGenerationIntentForValidJSON(openAIResponsesEndpoint, gjson.GetBytes(raw, "model").String(), raw) {
		return
	}
	encoded, err := encode(raw)
	if err != nil || len(encoded)*10 > len(raw)*9 || req.Context().Err() != nil {
		return
	}

	attempt := OpenAIUpstreamAttemptFromContext(req.Context())
	getBody := func() (io.ReadCloser, error) {
		body := io.NopCloser(bytes.NewReader(encoded))
		if attempt != nil {
			return &openAITrackedBody{reader: body, attempt: attempt}, nil
		}
		return body, nil
	}
	_ = req.Body.Close()
	req.Body, _ = getBody()
	req.GetBody = getBody
	req.ContentLength = int64(len(encoded))
	req.Header.Del("Content-Length")
	req.Header.Set("Content-Encoding", encoding)
	*req = *req.WithContext(WithHTTPUpstreamRedirectsDisabled(req.Context()))
}
