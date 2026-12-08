package lsp

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/easyp-tech/easyprotoc/protoc"
)

type testClient struct {
	t         *testing.T
	transport *Transport
	nextID    int
	pending   []rpcMessage
}

func newTestClient(t *testing.T, r io.Reader, w io.Writer) *testClient {
	t.Helper()
	return &testClient{
		t:         t,
		transport: NewTransport(r, w),
	}
}

func (c *testClient) sendNotification(method string, params any) {
	c.t.Helper()
	if err := c.transport.SendNotification(method, params); err != nil {
		c.t.Fatalf("SendNotification(%s): %v", method, err)
	}
}

func (c *testClient) call(method string, params any) rpcMessage {
	c.t.Helper()
	c.nextID++
	idRaw, err := json.Marshal(c.nextID)
	if err != nil {
		c.t.Fatalf("Marshal id: %v", err)
	}
	id := json.RawMessage(idRaw)
	var paramsRaw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			c.t.Fatalf("Marshal params: %v", err)
		}
		paramsRaw = b
	}
	if err := c.transport.WriteMessage(rpcMessage{
		JSONRPC: "2.0",
		ID:      &id,
		Method:  method,
		Params:  paramsRaw,
	}); err != nil {
		c.t.Fatalf("WriteMessage(%s): %v", method, err)
	}

	for {
		raw, err := c.transport.ReadMessage()
		if err != nil {
			c.t.Fatalf("ReadMessage waiting for %s: %v", method, err)
		}
		var msg rpcMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			c.t.Fatalf("Unmarshal response: %v", err)
		}
		if msg.ID != nil && string(*msg.ID) == string(id) {
			return msg
		}
		c.pending = append(c.pending, msg)
	}
}

func (c *testClient) nextDiagnostics() publishDiagnosticsParams {
	c.t.Helper()
	for len(c.pending) > 0 {
		msg := c.pending[0]
		c.pending = c.pending[1:]
		if msg.Method == "textDocument/publishDiagnostics" {
			var p publishDiagnosticsParams
			if err := json.Unmarshal(msg.Params, &p); err != nil {
				c.t.Fatalf("Unmarshal diagnostics: %v", err)
			}
			return p
		}
	}
	for {
		raw, err := c.transport.ReadMessage()
		if err != nil {
			c.t.Fatalf("ReadMessage waiting for diagnostics: %v", err)
		}
		var msg rpcMessage
		if err := json.Unmarshal(raw, &msg); err != nil {
			c.t.Fatalf("Unmarshal notification: %v", err)
		}
		if msg.Method == "textDocument/publishDiagnostics" {
			var p publishDiagnosticsParams
			if err := json.Unmarshal(msg.Params, &p); err != nil {
				c.t.Fatalf("Unmarshal diagnostics: %v", err)
			}
			return p
		}
	}
}

func posFor(t *testing.T, src, needle string) lspPosition {
	t.Helper()
	idx := strings.Index(src, needle)
	if idx < 0 {
		t.Fatalf("needle %q not found", needle)
	}
	p := protoc.ByteOffsetToPosition([]byte(src), uint32(idx+1))
	return lspPosition{Line: p.Line, Character: p.Character}
}

func TestServerEndToEndWorkspaceLintAndWKT(t *testing.T) {
	wsDir := t.TempDir()
	cacheDir := t.TempDir()

	// Create v1 EasyP workspace with roots proto + easyp.yaml
	if err := os.WriteFile(filepath.Join(wsDir, "protobuf.mod"), []byte("module github.com/acme/demo\nroots proto\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "easyp.yaml"), []byte("version: v1\nlinters:\n  default: STANDARD\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	commonDir := filepath.Join(wsDir, "proto", "acme", "common", "v1")
	userDir := filepath.Join(wsDir, "proto", "acme", "user", "v1")
	if err := os.MkdirAll(commonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		t.Fatal(err)
	}

	commonSrc := `syntax = "proto3";
package acme.common.v1;

// Shared address message.
message Address {
  string city = 1;
}
`
	// Deliberate lint issue: badField (camelCase instead of snake_case -> FIELD_LOWER_SNAKE_CASE)
	userSrc := `syntax = "proto3";
package acme.user.v1;

import "google/protobuf/timestamp.proto";
import "acme/common/v1/common.proto";

// Account user entity.
message User {
  string badField = 1;
  acme.common.v1.Address address = 2;
  google.protobuf.Timestamp created_at = 3;
}
`
	commonPath := filepath.Join(commonDir, "common.proto")
	userPath := filepath.Join(userDir, "user.proto")
	if err := os.WriteFile(commonPath, []byte(commonSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(userSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := NewServer(c2sR, s2cW, WorkspaceConfig{CacheDir: cacheDir})
	done := make(chan error, 1)
	go func() {
		done <- srv.Run(ctx)
		_ = s2cW.Close()
	}()

	client := newTestClient(t, s2cR, c2sW)

	// 1. Initialize
	initResp := client.call("initialize", initializeParams{
		RootURI: PathToURI(wsDir),
	})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	client.sendNotification("initialized", struct{}{})

	// 2. didOpen -> should receive easyp-lint diagnostic for badField (FIELD_LOWER_SNAKE_CASE)
	userURI := PathToURI(userPath)
	client.sendNotification("textDocument/didOpen", didOpenTextDocumentParams{
		TextDocument: textDocumentItem{
			URI:        userURI,
			LanguageID: "proto",
			Version:    1,
			Text:       userSrc,
		},
	})
	diagParams := client.nextDiagnostics()
	if diagParams.URI != userURI {
		t.Fatalf("diagnostics URI = %q, want %q", diagParams.URI, userURI)
	}
	var foundLint bool
	for _, d := range diagParams.Diagnostics {
		if d.Source == sourceLint && d.Code == "FIELD_LOWER_SNAKE_CASE" {
			foundLint = true
		}
	}
	if !foundLint {
		t.Fatalf("expected FIELD_LOWER_SNAKE_CASE lint diagnostic, got %+v", diagParams.Diagnostics)
	}

	// 3. Go-to-definition across roots proto -> common.proto
	defResp := client.call("textDocument/definition", textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "acme.common.v1.Address"),
	})
	if defResp.Error != nil {
		t.Fatalf("definition error: %+v", defResp.Error)
	}
	var locs []lspLocation
	rawRes, _ := json.Marshal(defResp.Result)
	if err := json.Unmarshal(rawRes, &locs); err != nil {
		t.Fatalf("unmarshal definition result: %v (raw=%s)", err, string(rawRes))
	}
	if len(locs) != 1 || !strings.HasSuffix(locs[0].URI, "/proto/acme/common/v1/common.proto") {
		t.Fatalf("unexpected definition locations: %+v", locs)
	}

	// 4. Go-to-definition into WKT -> lazily materialized file under cacheDir/v1/wkt
	wktResp := client.call("textDocument/definition", textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "google.protobuf.Timestamp"),
	})
	rawRes, _ = json.Marshal(wktResp.Result)
	locs = nil
	if err := json.Unmarshal(rawRes, &locs); err != nil {
		t.Fatalf("unmarshal WKT definition result: %v", err)
	}
	if len(locs) != 1 || !strings.HasSuffix(locs[0].URI, "/v1/wkt/google/protobuf/timestamp.proto") {
		t.Fatalf("unexpected WKT definition locations: %+v", locs)
	}
	wktDiskPath, err := URIToPath(locs[0].URI)
	if err != nil {
		t.Fatalf("URIToPath(WKT): %v", err)
	}
	if _, err := os.Stat(wktDiskPath); err != nil {
		t.Fatalf("materialized WKT file missing on disk: %v", err)
	}

	// 5. Hover returns Markdown signature + doc comment
	hovResp := client.call("textDocument/hover", textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "acme.common.v1.Address"),
	})
	rawRes, _ = json.Marshal(hovResp.Result)
	var hov lspHover
	if err := json.Unmarshal(rawRes, &hov); err != nil {
		t.Fatalf("unmarshal hover: %v", err)
	}
	if !strings.Contains(hov.Contents.Value, "message acme.common.v1.Address") || !strings.Contains(hov.Contents.Value, "Shared address message.") {
		t.Fatalf("unexpected hover contents: %q", hov.Contents.Value)
	}

	// 6. DocumentSymbol returns outline
	symResp := client.call("textDocument/documentSymbol", documentSymbolParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
	})
	rawRes, _ = json.Marshal(symResp.Result)
	var syms []documentSymbol
	if err := json.Unmarshal(rawRes, &syms); err != nil {
		t.Fatalf("unmarshal documentSymbol: %v", err)
	}
	if len(syms) < 2 || syms[1].Name != "User" {
		t.Fatalf("unexpected document symbols: %+v", syms)
	}

	// 7. didChange introduces syntax error -> compile diagnostic reported AND hover still works via last valid AST
	brokenSrc := strings.Replace(userSrc, "string badField = 1;", "string bad_field =", 1)
	v2 := 2
	client.sendNotification("textDocument/didChange", didChangeTextDocumentParams{
		TextDocument:   versionedTextDocumentIdentifier{URI: userURI, Version: &v2},
		ContentChanges: []textDocumentContentChangeEvent{{Text: brokenSrc}},
	})
	diagParams = client.nextDiagnostics()
	if len(diagParams.Diagnostics) == 0 || diagParams.Diagnostics[0].Source != sourceCompile {
		t.Fatalf("expected compile diagnostic on syntax error, got %+v", diagParams.Diagnostics)
	}
	hovResp2 := client.call("textDocument/hover", textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "acme.common.v1.Address"),
	})
	if hovResp2.Result == nil {
		t.Fatalf("expected hover to keep working on last valid AST during syntax error")
	}

	// 8. didChange fixes both syntax and lint error -> 0 diagnostics
	fixedSrc := strings.Replace(userSrc, "badField", "user_id", 1)
	v3 := 3
	client.sendNotification("textDocument/didChange", didChangeTextDocumentParams{
		TextDocument:   versionedTextDocumentIdentifier{URI: userURI, Version: &v3},
		ContentChanges: []textDocumentContentChangeEvent{{Text: fixedSrc}},
	})
	diagParams = client.nextDiagnostics()
	if len(diagParams.Diagnostics) != 0 {
		t.Fatalf("expected 0 diagnostics after fix, got %+v", diagParams.Diagnostics)
	}

	// 9. shutdown & exit
	shutResp := client.call("shutdown", nil)
	if shutResp.Error != nil {
		t.Fatalf("shutdown error: %+v", shutResp.Error)
	}
	client.sendNotification("exit", nil)
	_ = c2sW.Close()

	if err := <-done; err != nil {
		t.Fatalf("server exited with error: %v", err)
	}
}
