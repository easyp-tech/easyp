package lsp

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

// Transport reads and writes Content-Length framed JSON-RPC 2.0 messages.
type Transport struct {
	reader  *bufio.Reader
	writer  io.Writer
	writeMu sync.Mutex
}

// NewTransport constructs a JSON-RPC 2.0 transport over r and w.
func NewTransport(r io.Reader, w io.Writer) *Transport {
	return &Transport{
		reader: bufio.NewReaderSize(r, 64*1024),
		writer: w,
	}
}

// ReadMessage reads a single JSON-RPC 2.0 frame.
func (t *Transport) ReadMessage() ([]byte, error) {
	contentLength := -1
	for {
		line, err := t.reader.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && line == "" {
				return nil, io.EOF
			}
			return nil, fmt.Errorf("ReadString: %w", err)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			if contentLength < 0 {
				continue
			}
			break
		}
		colon := strings.IndexByte(trimmed, ':')
		if colon < 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:colon])
		val := strings.TrimSpace(trimmed[colon+1:])
		if strings.EqualFold(key, "Content-Length") {
			n, convErr := strconv.Atoi(val)
			if convErr != nil || n < 0 {
				return nil, fmt.Errorf("invalid Content-Length %q", val)
			}
			contentLength = n
		}
	}

	payload := make([]byte, contentLength)
	if _, err := io.ReadFull(t.reader, payload); err != nil {
		return nil, fmt.Errorf("ReadFull: %w", err)
	}
	return payload, nil
}

// WriteMessage writes a Content-Length framed JSON payload.
func (t *Transport) WriteMessage(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("Marshal: %w", err)
	}

	t.writeMu.Lock()
	defer t.writeMu.Unlock()

	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	if _, err := io.WriteString(t.writer, header); err != nil {
		return fmt.Errorf("WriteString: %w", err)
	}
	if _, err := t.writer.Write(body); err != nil {
		return fmt.Errorf("Write: %w", err)
	}
	return nil
}

// SendResponse sends a JSON-RPC 2.0 response for request id.
func (t *Transport) SendResponse(id json.RawMessage, result any, rpcErr *rpcError) error {
	idCopy := append(json.RawMessage(nil), id...)
	if rpcErr != nil {
		return t.WriteMessage(rpcMessage{
			JSONRPC: "2.0",
			ID:      &idCopy,
			Error:   rpcErr,
		})
	}
	// Preserve explicit JSON null when result is nil (e.g. hover/definition not found or shutdown).
	type responseWithResult struct {
		JSONRPC string           `json:"jsonrpc"`
		ID      *json.RawMessage `json:"id"`
		Result  any              `json:"result"`
	}
	return t.WriteMessage(responseWithResult{
		JSONRPC: "2.0",
		ID:      &idCopy,
		Result:  result,
	})
}

// SendNotification sends a JSON-RPC 2.0 notification.
func (t *Transport) SendNotification(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("Marshal: %w", err)
	}
	return t.WriteMessage(rpcMessage{
		JSONRPC: "2.0",
		Method:  method,
		Params:  raw,
	})
}
