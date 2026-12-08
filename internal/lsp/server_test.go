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

func TestServerPhase2Capabilities(t *testing.T) {
	wsDir := t.TempDir()
	cacheDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(wsDir, "protobuf.mod"), []byte("module github.com/acme/demo\nroots proto\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "easyp.yaml"), []byte("version: v1\nlinters:\n  default: STANDARD\n  allow_comment_ignores: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	commonDir := filepath.Join(wsDir, "proto", "acme", "common", "v1")
	userDir := filepath.Join(wsDir, "proto", "acme", "user", "v1")
	orderDir := filepath.Join(wsDir, "proto", "acme", "order", "v1")
	for _, d := range []string{commonDir, userDir, orderDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	commonSrc := `syntax = "proto3";
package acme.common.v1;

// Shared postal address.
message Address {
  string city = 1;
}
`
	userSrc := `syntax = "proto3";
package acme.user.v1;

import "google/protobuf/timestamp.proto";
import "google/protobuf/empty.proto";
import "acme/common/v1/common.proto";

message User {
  string badField = 1;
  acme.common.v1.Address address = 2;
  google.protobuf.Timestamp created_at = 3;
}
`
	// Unopened sibling file referencing Address (tests lazy byte pre-filter for references/rename + workspace/symbol!)
	orderSrc := `syntax = "proto3";
package acme.order.v1;

import "acme/common/v1/common.proto";

message Order {
  acme.common.v1.Address shipping = 1;
}
`
	commonPath := filepath.Join(commonDir, "common.proto")
	userPath := filepath.Join(userDir, "user.proto")
	orderPath := filepath.Join(orderDir, "order.proto")
	if err := os.WriteFile(commonPath, []byte(commonSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userPath, []byte(userSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orderPath, []byte(orderSrc), 0o644); err != nil {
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

	// 1. Initialize and verify Phase 2 capabilities
	initResp := client.call("initialize", initializeParams{RootURI: PathToURI(wsDir)})
	if initResp.Error != nil {
		t.Fatalf("initialize error: %+v", initResp.Error)
	}
	initJSON, _ := json.Marshal(initResp.Result)
	for _, capKey := range []string{"completionProvider", "referencesProvider", "renameProvider", "workspaceSymbolProvider", "documentFormattingProvider", "codeActionProvider", "semanticTokensProvider"} {
		if !strings.Contains(string(initJSON), capKey) {
			t.Fatalf("missing capability %q in %s", capKey, string(initJSON))
		}
	}
	client.sendNotification("initialized", struct{}{})

	// 2. Open only user.proto -> order.proto stays lazily unloaded!
	userURI := PathToURI(userPath)
	client.sendNotification("textDocument/didOpen", didOpenTextDocumentParams{
		TextDocument: textDocumentItem{URI: userURI, LanguageID: "proto", Version: 1, Text: userSrc},
	})
	diags := client.nextDiagnostics()

	// 3. References on Address lazily discovers unopened order.proto too (decl + user + order = 3)!
	refResp := client.call("textDocument/references", referenceParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "acme.common.v1.Address"),
		Context:      referenceContext{IncludeDeclaration: true},
	})
	var refLocs []lspLocation
	rawRes, _ := json.Marshal(refResp.Result)
	if err := json.Unmarshal(rawRes, &refLocs); err != nil {
		t.Fatalf("unmarshal references: %v", err)
	}
	if len(refLocs) != 3 {
		t.Fatalf("expected 3 references across common/user/order, got %d: %+v", len(refLocs), refLocs)
	}

	// 4. PrepareRename & Rename on external WKT Timestamp is rejected!
	wktPrep := client.call("textDocument/prepareRename", textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "google.protobuf.Timestamp"),
	})
	if wktPrep.Result != nil {
		t.Fatalf("expected nil prepareRename for external WKT symbol, got %+v", wktPrep.Result)
	}
	wktRen := client.call("textDocument/rename", renameParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "google.protobuf.Timestamp"),
		NewName:      "CustomTs",
	})
	if wktRen.Error == nil {
		t.Fatalf("expected error renaming external WKT symbol")
	}

	// 5. Rename local Address -> PostalAddress updates all 3 workspace files!
	renResp := client.call("textDocument/rename", renameParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     posFor(t, userSrc, "acme.common.v1.Address"),
		NewName:      "PostalAddress",
	})
	if renResp.Error != nil {
		t.Fatalf("rename error: %+v", renResp.Error)
	}
	var we workspaceEdit
	rawRes, _ = json.Marshal(renResp.Result)
	if err := json.Unmarshal(rawRes, &we); err != nil {
		t.Fatalf("unmarshal workspaceEdit: %v", err)
	}
	if len(we.Changes) != 3 {
		t.Fatalf("expected edits in 3 files, got %d: %+v", len(we.Changes), we.Changes)
	}

	// 6. workspace/symbol finds Order from unopened file
	wsSymResp := client.call("workspace/symbol", workspaceSymbolParams{Query: "Order"})
	var wsSyms []symbolInformation
	rawRes, _ = json.Marshal(wsSymResp.Result)
	if err := json.Unmarshal(rawRes, &wsSyms); err != nil {
		t.Fatalf("unmarshal workspace/symbol: %v", err)
	}
	if len(wsSyms) == 0 || wsSyms[0].Name != "Order" {
		t.Fatalf("expected Order in workspace/symbol, got %+v", wsSyms)
	}

	// 7. Semantic tokens full returns non-empty delta tuples
	semResp := client.call("textDocument/semanticTokens/full", semanticTokensParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
	})
	var semRes semanticTokensResult
	rawRes, _ = json.Marshal(semResp.Result)
	if err := json.Unmarshal(rawRes, &semRes); err != nil {
		t.Fatalf("unmarshal semanticTokens: %v", err)
	}
	if len(semRes.Data) == 0 || len(semRes.Data)%5 != 0 {
		t.Fatalf("unexpected semanticTokens data length: %d", len(semRes.Data))
	}

	// 8. Code actions return quick fixes for FIELD_LOWER_SNAKE_CASE, IMPORT_USED, and easyp:disable
	caResp := client.call("textDocument/codeAction", codeActionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Context:      codeActionContext{Diagnostics: diags.Diagnostics},
	})
	var actions []codeAction
	rawRes, _ = json.Marshal(caResp.Result)
	if err := json.Unmarshal(rawRes, &actions); err != nil {
		t.Fatalf("unmarshal codeAction: %v", err)
	}
	var hasRenameFix, hasUnusedImportFix, hasSuppressFix bool
	for _, a := range actions {
		if strings.Contains(a.Title, "bad_field") {
			hasRenameFix = true
		}
		if a.Title == "Remove unused import" {
			hasUnusedImportFix = true
		}
		if strings.Contains(a.Title, "// easyp:disable") {
			hasSuppressFix = true
		}
	}
	if !hasRenameFix || !hasUnusedImportFix || !hasSuppressFix {
		t.Fatalf("missing expected quick fixes (rename=%v unusedImport=%v suppress=%v): %+v", hasRenameFix, hasUnusedImportFix, hasSuppressFix, actions)
	}

	// 9. Formatting produces edits for messy source
	messy := "syntax=\"proto3\";\npackage acme.user.v1;\nmessage   Messy{string  x=1;}\n"
	v2 := 2
	client.sendNotification("textDocument/didChange", didChangeTextDocumentParams{
		TextDocument:   versionedTextDocumentIdentifier{URI: userURI, Version: &v2},
		ContentChanges: []textDocumentContentChangeEvent{{Text: messy}},
	})
	_ = client.nextDiagnostics()
	fmtResp := client.call("textDocument/formatting", documentFormattingParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Options:      formattingOptions{TabSize: 2, InsertSpaces: true},
	})
	var fmtEdits []lspTextEdit
	rawRes, _ = json.Marshal(fmtResp.Result)
	if err := json.Unmarshal(rawRes, &fmtEdits); err != nil {
		t.Fatalf("unmarshal formatting: %v", err)
	}
	if len(fmtEdits) != 1 || !strings.Contains(fmtEdits[0].NewText, "message Messy {\n  string x = 1;\n}") {
		t.Fatalf("unexpected formatting edits: %+v", fmtEdits)
	}

	// 10. Completion suggests workspace import path on half-typed import line
	impBuf := "syntax = \"proto3\";\npackage acme.user.v1;\nimport \"acme/order/\n"
	v3 := 3
	client.sendNotification("textDocument/didChange", didChangeTextDocumentParams{
		TextDocument:   versionedTextDocumentIdentifier{URI: userURI, Version: &v3},
		ContentChanges: []textDocumentContentChangeEvent{{Text: impBuf}},
	})
	_ = client.nextDiagnostics()
	compResp := client.call("textDocument/completion", textDocumentPositionParams{
		TextDocument: textDocumentIdentifier{URI: userURI},
		Position:     lspPosition{Line: 2, Character: len(`import "acme/order/`)},
	})
	var compItems []completionItem
	rawRes, _ = json.Marshal(compResp.Result)
	if err := json.Unmarshal(rawRes, &compItems); err != nil {
		t.Fatalf("unmarshal completion: %v", err)
	}
	if len(compItems) == 0 || compItems[0].Label != "acme/order/v1/order.proto" {
		t.Fatalf("expected acme/order/v1/order.proto completion, got %+v", compItems)
	}

	_ = client.call("shutdown", nil)
	client.sendNotification("exit", nil)
	_ = c2sW.Close()
	if err := <-done; err != nil {
		t.Fatalf("server exited with error: %v", err)
	}
}
