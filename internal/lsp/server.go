package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/easyp-tech/easyprotoc/protoc"

	"github.com/easyp-tech/easyp/internal/version"
)

// Server implements a Protocol Buffers Language Server Protocol (3.17) server.
type Server struct {
	transport *Transport
	cfg       WorkspaceConfig

	ws                *workspaceState
	initialized       bool
	shutdownRequested bool

	openDocs map[string]*openDoc // client URI -> doc state
}

type openDoc struct {
	uri       string
	canonical string
	absPath   string
	version   int
	content   []byte
}

// NewServer creates an LSP server speaking JSON-RPC 2.0 over r and w.
func NewServer(r io.Reader, w io.Writer, cfg WorkspaceConfig) *Server {
	return &Server{
		transport: NewTransport(r, w),
		cfg:       cfg,
		openDocs:  make(map[string]*openDoc),
	}
}

// Run processes JSON-RPC messages until exit, EOF, or context cancellation.
func (s *Server) Run(ctx context.Context) error {
	for {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		payload, err := s.transport.ReadMessage()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("ReadMessage: %w", err)
		}

		var msg rpcMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			if s.cfg.Logger != nil {
				s.cfg.Logger.Debug(ctx, "invalid JSON-RPC message", slog.Any("error", err))
			}
			continue
		}

		done, exitErr := s.handleMessage(ctx, &msg)
		if done {
			return exitErr
		}
	}
}

func (s *Server) handleMessage(ctx context.Context, msg *rpcMessage) (done bool, err error) {
	isRequest := msg.ID != nil

	switch msg.Method {
	case "initialize":
		return false, s.handleInitialize(ctx, msg)
	case "initialized":
		return false, nil
	case "shutdown":
		s.shutdownRequested = true
		if isRequest {
			_ = s.transport.SendResponse(*msg.ID, nil, nil)
		}
		return false, nil
	case "exit":
		if s.shutdownRequested {
			return true, nil
		}
		return true, errors.New("exit received before shutdown")
	case "$/cancelRequest", "$/setTrace":
		return false, nil
	}

	if !s.initialized || s.ws == nil {
		if isRequest {
			_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{
				Code:    errServerNotInitialized,
				Message: "server not initialized",
			})
		}
		return false, nil
	}

	switch msg.Method {
	case "textDocument/didOpen":
		s.handleDidOpen(ctx, msg.Params)
	case "textDocument/didChange":
		s.handleDidChange(ctx, msg.Params)
	case "textDocument/didSave":
		s.handleDidSave(ctx, msg.Params)
	case "textDocument/didClose":
		s.handleDidClose(ctx, msg.Params)
	case "textDocument/definition":
		s.handleDefinition(msg)
	case "textDocument/hover":
		s.handleHover(msg)
	case "textDocument/documentSymbol":
		s.handleDocumentSymbol(msg)
	case "textDocument/completion":
		s.handleCompletion(msg)
	case "textDocument/references":
		s.handleReferences(ctx, msg)
	case "textDocument/prepareRename":
		s.handlePrepareRename(msg)
	case "textDocument/rename":
		s.handleRename(ctx, msg)
	case "workspace/symbol":
		s.handleWorkspaceSymbol(ctx, msg)
	case "textDocument/semanticTokens/full":
		s.handleSemanticTokensFull(msg)
	case "textDocument/formatting":
		s.handleFormatting(msg)
	case "textDocument/codeAction":
		s.handleCodeAction(ctx, msg)
	default:
		if isRequest {
			_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{
				Code:    errMethodNotFound,
				Message: fmt.Sprintf("method %q not supported", msg.Method),
			})
		}
	}
	return false, nil
}

func (s *Server) handleInitialize(ctx context.Context, msg *rpcMessage) error {
	var params initializeParams
	if len(msg.Params) > 0 {
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			if msg.ID != nil {
				_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{
					Code:    errInvalidParams,
					Message: err.Error(),
				})
			}
			return nil
		}
	}

	wsCfg := s.cfg
	if wsCfg.RootDir == "" {
		wsCfg.RootDir = resolveInitRoot(params)
	}

	ws, err := loadWorkspace(ctx, wsCfg)
	if err != nil {
		if msg.ID != nil {
			_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{
				Code:    errInternalError,
				Message: err.Error(),
			})
		}
		return nil
	}
	s.ws = ws
	s.initialized = true

	result := initializeResult{
		Capabilities: serverCapabilities{
			TextDocumentSync: textDocumentSyncOptions{
				OpenClose: true,
				Change:    1, // Full document sync
				Save:      &saveOptions{IncludeText: false},
			},
			CompletionProvider: &completionOptions{
				TriggerCharacters: []string{".", `"`, "/", "(", "="},
			},
			HoverProvider:              true,
			DefinitionProvider:         true,
			ReferencesProvider:         true,
			DocumentSymbolProvider:     true,
			WorkspaceSymbolProvider:    true,
			CodeActionProvider:         &codeActionOptions{CodeActionKinds: []string{"quickfix"}},
			DocumentFormattingProvider: true,
			RenameProvider:             &renameOptions{PrepareProvider: true},
			SemanticTokensProvider: &semanticTokensOptions{
				Legend: semanticTokensLegend{
					TokenTypes:     protoc.LSPSemanticTokenTypes(),
					TokenModifiers: protoc.LSPSemanticTokenModifiers(),
				},
				Full: true,
			},
		},
		ServerInfo: &serverInfo{
			Name:    "easyp",
			Version: version.System(),
		},
	}

	if msg.ID != nil {
		return s.transport.SendResponse(*msg.ID, result, nil)
	}
	return nil
}

func resolveInitRoot(params initializeParams) string {
	if len(params.WorkspaceFolders) > 0 && params.WorkspaceFolders[0].URI != "" {
		if p, err := URIToPath(params.WorkspaceFolders[0].URI); err == nil && p != "" {
			return p
		}
	}
	if params.RootURI != "" {
		if p, err := URIToPath(params.RootURI); err == nil && p != "" {
			return p
		}
	}
	if params.RootPath != "" {
		return params.RootPath
	}
	return ""
}

func (s *Server) handleDidOpen(ctx context.Context, raw json.RawMessage) {
	var params didOpenTextDocumentParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	uri := params.TextDocument.URI
	canonical, absPath, err := s.ws.uriToCanonical(uri)
	if err != nil {
		return
	}
	content := []byte(params.TextDocument.Text)
	doc := &openDoc{
		uri:       uri,
		canonical: canonical,
		absPath:   absPath,
		version:   params.TextDocument.Version,
		content:   content,
	}
	s.openDocs[uri] = doc
	s.ws.setOverlay(canonical, absPath, uri, content)
	s.ws.symbolIndex.updateFile(canonical, content)

	var compileDiags []protoc.LSPDiagnostic
	if s.ws.session.HasFile(canonical) && s.ws.matchesIndexedDisk(canonical, content) {
		compileDiags = s.ws.session.FileDiagnostics(canonical)
	} else {
		compileDiags, _ = s.ws.session.UpsertFile(ctx, canonical, content)
	}
	s.publishFileDiagnostics(ctx, doc, compileDiags)
}

func (s *Server) handleDidChange(ctx context.Context, raw json.RawMessage) {
	var params didChangeTextDocumentParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	uri := params.TextDocument.URI
	doc, ok := s.openDocs[uri]
	if !ok {
		canonical, absPath, err := s.ws.uriToCanonical(uri)
		if err != nil {
			return
		}
		doc = &openDoc{uri: uri, canonical: canonical, absPath: absPath}
		s.openDocs[uri] = doc
	}
	if params.TextDocument.Version != nil {
		doc.version = *params.TextDocument.Version
	}
	if len(params.ContentChanges) == 0 {
		return
	}

	content := doc.content
	for _, change := range params.ContentChanges {
		if change.Range == nil {
			content = []byte(change.Text)
		} else {
			content = applyIncrementalEdit(content, *change.Range, change.Text)
		}
	}
	doc.content = content
	s.ws.setOverlay(doc.canonical, doc.absPath, uri, content)
	s.ws.symbolIndex.updateFile(doc.canonical, content)

	compileDiags, _ := s.ws.session.UpsertFile(ctx, doc.canonical, content)
	s.publishFileDiagnostics(ctx, doc, compileDiags)

	// Refresh diagnostics for other open tabs in case cross-file symbols changed.
	for otherURI, other := range s.openDocs {
		if otherURI == uri {
			continue
		}
		otherCompile := s.ws.session.FileDiagnostics(other.canonical)
		s.publishFileDiagnostics(ctx, other, otherCompile)
	}
}

func (s *Server) handleDidSave(ctx context.Context, raw json.RawMessage) {
	var params didSaveTextDocumentParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	doc, ok := s.openDocs[params.TextDocument.URI]
	if !ok {
		return
	}
	if params.Text != nil {
		doc.content = []byte(*params.Text)
		s.ws.setOverlay(doc.canonical, doc.absPath, doc.uri, doc.content)
		s.ws.symbolIndex.updateFile(doc.canonical, doc.content)
		compileDiags, _ := s.ws.session.UpsertFile(ctx, doc.canonical, doc.content)
		s.publishFileDiagnostics(ctx, doc, compileDiags)
		return
	}
	compileDiags := s.ws.session.FileDiagnostics(doc.canonical)
	s.publishFileDiagnostics(ctx, doc, compileDiags)
}

func (s *Server) handleDidClose(ctx context.Context, raw json.RawMessage) {
	var params didCloseTextDocumentParams
	if err := json.Unmarshal(raw, &params); err != nil {
		return
	}
	uri := params.TextDocument.URI
	doc, ok := s.openDocs[uri]
	if !ok {
		return
	}
	delete(s.openDocs, uri)
	s.ws.clearOverlay(doc.canonical, doc.absPath)
	_, _ = s.ws.session.CloseOverlay(ctx, doc.canonical)

	_ = s.transport.SendNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{
		URI:         uri,
		Diagnostics: []lspDiagnostic{},
	})

	for _, other := range s.openDocs {
		otherCompile := s.ws.session.FileDiagnostics(other.canonical)
		s.publishFileDiagnostics(ctx, other, otherCompile)
	}
}

func (s *Server) handleDefinition(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params textDocumentPositionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	locs, ok := s.ws.session.DefinitionAt(canonical, protoc.LSPPosition{
		Line:      params.Position.Line,
		Character: params.Position.Character,
	})
	if !ok || len(locs) == 0 {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	out := s.protocLocationsToLSP(locs)
	if len(out) == 0 {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	_ = s.transport.SendResponse(*msg.ID, out, nil)
}

func (s *Server) handleHover(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params textDocumentPositionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	hov, ok := s.ws.session.HoverAt(canonical, protoc.LSPPosition{
		Line:      params.Position.Line,
		Character: params.Position.Character,
	})
	if !ok || hov.Markdown == "" {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	rng := fromProtocRange(hov.Range)
	_ = s.transport.SendResponse(*msg.ID, lspHover{
		Contents: markupContent{
			Kind:  "markdown",
			Value: hov.Markdown,
		},
		Range: &rng,
	}, nil)
}

func (s *Server) handleDocumentSymbol(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params documentSymbolParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, []documentSymbol{}, nil)
		return
	}
	syms := s.ws.session.DocumentSymbols(canonical)
	out := make([]documentSymbol, 0, len(syms))
	for _, sym := range syms {
		out = append(out, convertDocumentSymbol(sym))
	}
	_ = s.transport.SendResponse(*msg.ID, out, nil)
}

func (s *Server) handleCompletion(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params textDocumentPositionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, []completionItem{}, nil)
		return
	}
	items := s.ws.session.CompleteAt(canonical, protoc.LSPPosition{
		Line:      params.Position.Line,
		Character: params.Position.Character,
	}, s.ws.availableImports)

	out := make([]completionItem, 0, len(items))
	for _, it := range items {
		ci := completionItem{
			Label:         it.Label,
			Kind:          int(it.Kind),
			Detail:        it.Detail,
			Documentation: it.Documentation,
			SortText:      it.SortText,
			InsertText:    it.InsertText,
		}
		if it.TextEdit != nil {
			ci.TextEdit = &lspTextEdit{
				Range:   fromProtocRange(it.TextEdit.Range),
				NewText: it.TextEdit.NewText,
			}
		}
		out = append(out, ci)
	}
	_ = s.transport.SendResponse(*msg.ID, out, nil)
}

func (s *Server) handleReferences(ctx context.Context, msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params referenceParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, []lspLocation{}, nil)
		return
	}
	pos := protoc.LSPPosition{
		Line:      params.Position.Line,
		Character: params.Position.Character,
	}
	if name, _, _, ok := s.ws.session.SymbolAt(canonical, pos); ok && name != "" {
		s.ws.ensureCandidatesForSymbol(ctx, name)
	}
	locs, ok := s.ws.session.ReferencesAt(canonical, pos, params.Context.IncludeDeclaration)
	if !ok || len(locs) == 0 {
		_ = s.transport.SendResponse(*msg.ID, []lspLocation{}, nil)
		return
	}
	_ = s.transport.SendResponse(*msg.ID, s.protocLocationsToLSP(locs), nil)
}

func (s *Server) handlePrepareRename(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params textDocumentPositionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	rng, placeholder, defPath, ok := s.ws.session.PrepareRenameAt(canonical, protoc.LSPPosition{
		Line:      params.Position.Line,
		Character: params.Position.Character,
	})
	if !ok || !s.ws.isLocalFile(defPath) {
		_ = s.transport.SendResponse(*msg.ID, nil, nil)
		return
	}
	_ = s.transport.SendResponse(*msg.ID, prepareRenameResult{
		Range:       fromProtocRange(rng),
		Placeholder: placeholder,
	}, nil)
}

func (s *Server) handleRename(ctx context.Context, msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params renameParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	pos := protoc.LSPPosition{
		Line:      params.Position.Line,
		Character: params.Position.Character,
	}
	_, curName, defPath, ok := s.ws.session.PrepareRenameAt(canonical, pos)
	if !ok {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: "cannot rename symbol at position"})
		return
	}
	if !s.ws.isLocalFile(defPath) {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: "cannot rename symbol defined in external dependency or standard library"})
		return
	}
	s.ws.ensureCandidatesForSymbol(ctx, curName)

	editsByFile, err := s.ws.session.RenameAt(canonical, pos, params.NewName)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	changes := s.protocEditsToWorkspaceChanges(editsByFile)
	_ = s.transport.SendResponse(*msg.ID, workspaceEdit{Changes: changes}, nil)
}

func (s *Server) handleWorkspaceSymbol(ctx context.Context, msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params workspaceSymbolParams
	if len(msg.Params) > 0 {
		if err := json.Unmarshal(msg.Params, &params); err != nil {
			_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
			return
		}
	}
	out := s.ws.symbolIndex.search(ctx, s.ws, params.Query, 200)
	if out == nil {
		out = []symbolInformation{}
	}
	_ = s.transport.SendResponse(*msg.ID, out, nil)
}

func (s *Server) handleSemanticTokensFull(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params semanticTokensParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI)
	if err != nil {
		_ = s.transport.SendResponse(*msg.ID, semanticTokensResult{Data: []uint32{}}, nil)
		return
	}
	data := s.ws.session.SemanticTokens(canonical)
	if data == nil {
		data = []uint32{}
	}
	_ = s.transport.SendResponse(*msg.ID, semanticTokensResult{Data: data}, nil)
}

func (s *Server) handleFormatting(msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params documentFormattingParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	var content []byte
	if doc, ok := s.openDocs[params.TextDocument.URI]; ok {
		content = doc.content
	} else if canonical, _, err := s.ws.uriToCanonical(params.TextDocument.URI); err == nil {
		if raw, ok := s.ws.readWorkspaceBytes(canonical); ok {
			content = raw
		}
	}
	if len(content) == 0 {
		_ = s.transport.SendResponse(*msg.ID, []lspTextEdit{}, nil)
		return
	}
	opts := protoc.FormatOptions{
		IndentSize: params.Options.TabSize,
		UseTabs:    !params.Options.InsertSpaces && params.Options.TabSize > 0,
	}
	formatted, err := protoc.Format(content, opts)
	if err != nil || bytes.Equal(content, formatted) {
		_ = s.transport.SendResponse(*msg.ID, []lspTextEdit{}, nil)
		return
	}
	li := newSrcLineIndex(content)
	endPos := li.offsetToPosition(content, len(content))
	_ = s.transport.SendResponse(*msg.ID, []lspTextEdit{{
		Range: lspRange{
			Start: lspPosition{Line: 0, Character: 0},
			End:   endPos,
		},
		NewText: string(formatted),
	}}, nil)
}

func (s *Server) handleCodeAction(ctx context.Context, msg *rpcMessage) {
	if msg.ID == nil {
		return
	}
	var params codeActionParams
	if err := json.Unmarshal(msg.Params, &params); err != nil {
		_ = s.transport.SendResponse(*msg.ID, nil, &rpcError{Code: errInvalidParams, Message: err.Error()})
		return
	}
	actions := s.computeCodeActions(ctx, params)
	_ = s.transport.SendResponse(*msg.ID, actions, nil)
}

func (s *Server) protocLocationsToLSP(locs []protoc.LSPLocation) []lspLocation {
	out := make([]lspLocation, 0, len(locs))
	for _, loc := range locs {
		targetURI, found := s.ws.canonicalToURI(loc.Path)
		if !found {
			continue
		}
		out = append(out, lspLocation{
			URI:   targetURI,
			Range: fromProtocRange(loc.Range),
		})
	}
	return out
}

func (s *Server) protocEditsToWorkspaceChanges(editsByFile map[string][]protoc.LSPTextEdit) map[string][]lspTextEdit {
	changes := make(map[string][]lspTextEdit, len(editsByFile))
	for canon, edits := range editsByFile {
		targetURI, ok := s.ws.canonicalToURI(canon)
		if !ok {
			continue
		}
		lspEdits := make([]lspTextEdit, 0, len(edits))
		for _, e := range edits {
			lspEdits = append(lspEdits, lspTextEdit{
				Range:   fromProtocRange(e.Range),
				NewText: e.NewText,
			})
		}
		changes[targetURI] = lspEdits
	}
	return changes
}

func (s *Server) publishFileDiagnostics(ctx context.Context, doc *openDoc, compileDiags []protoc.LSPDiagnostic) {
	diags := make([]lspDiagnostic, 0, len(compileDiags))
	hasCompileError := false
	for _, d := range compileDiags {
		sev := severityError
		if d.IsWarn {
			sev = severityWarning
		} else {
			hasCompileError = true
		}
		diags = append(diags, lspDiagnostic{
			Range:    fromProtocRange(d.Range),
			Severity: sev,
			Code:     "COMPILE",
			Source:   sourceCompile,
			Message:  d.Message,
		})
	}
	if !hasCompileError {
		diags = append(diags, s.ws.lintFile(ctx, doc.absPath, doc.content)...)
	}

	ver := doc.version
	_ = s.transport.SendNotification("textDocument/publishDiagnostics", publishDiagnosticsParams{
		URI:         doc.uri,
		Version:     &ver,
		Diagnostics: diags,
	})
}

func fromProtocRange(r protoc.LSPRange) lspRange {
	return lspRange{
		Start: lspPosition{Line: r.Start.Line, Character: r.Start.Character},
		End:   lspPosition{Line: r.End.Line, Character: r.End.Character},
	}
}

func convertDocumentSymbol(sym protoc.LSPDocumentSymbol) documentSymbol {
	out := documentSymbol{
		Name:           sym.Name,
		Detail:         sym.Detail,
		Kind:           int(sym.Kind),
		Range:          fromProtocRange(sym.Range),
		SelectionRange: fromProtocRange(sym.SelectionRange),
	}
	if len(sym.Children) > 0 {
		out.Children = make([]documentSymbol, 0, len(sym.Children))
		for _, ch := range sym.Children {
			out.Children = append(out.Children, convertDocumentSymbol(ch))
		}
	}
	return out
}

func applyIncrementalEdit(src []byte, rng lspRange, replacement string) []byte {
	start := int(protoc.PositionToByteOffset(src, protoc.LSPPosition{
		Line:      rng.Start.Line,
		Character: rng.Start.Character,
	}))
	end := int(protoc.PositionToByteOffset(src, protoc.LSPPosition{
		Line:      rng.End.Line,
		Character: rng.End.Character,
	}))
	if start > len(src) {
		start = len(src)
	}
	if end < start {
		end = start
	}
	if end > len(src) {
		end = len(src)
	}
	out := make([]byte, 0, start+len(replacement)+(len(src)-end))
	out = append(out, src[:start]...)
	out = append(out, replacement...)
	out = append(out, src[end:]...)
	return out
}
