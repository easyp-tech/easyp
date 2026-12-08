package lsp

import (
	"context"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/easyp-tech/easyprotoc/parser"
	"github.com/easyp-tech/easyprotoc/protoc"
	"github.com/easyp-tech/easyprotoc/protoc/syntax"
)

type workspaceSymbolEntry struct {
	name          string
	lowerName     string
	container     string
	kind          int
	canonicalPath string
	rng           lspRange
}

type workspaceSymbolIndex struct {
	mu      sync.RWMutex
	indexed bool
	byFile  map[string][]workspaceSymbolEntry
}

func newWorkspaceSymbolIndex() *workspaceSymbolIndex {
	return &workspaceSymbolIndex{
		byFile: make(map[string][]workspaceSymbolEntry),
	}
}

func (idx *workspaceSymbolIndex) updateFile(canonicalPath string, src []byte) {
	entries := extractFileSymbols(canonicalPath, src)
	idx.mu.Lock()
	idx.byFile[canonicalPath] = entries
	idx.mu.Unlock()
}

func (idx *workspaceSymbolIndex) ensureIndexed(ctx context.Context, ws *workspaceState) {
	idx.mu.RLock()
	done := idx.indexed
	idx.mu.RUnlock()
	if done {
		return
	}

	ws.mu.RLock()
	paths := make([]string, 0, len(ws.localCanonicals))
	for canon := range ws.localCanonicals {
		paths = append(paths, canon)
	}
	ws.mu.RUnlock()

	type fileResult struct {
		canon   string
		entries []workspaceSymbolEntry
	}
	results := make([]fileResult, len(paths))
	workers := runtime.NumCPU()
	if workers > len(paths) {
		workers = len(paths)
	}
	if workers < 1 {
		workers = 1
	}

	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(paths) {
					return
				}
				if ctx != nil && ctx.Err() != nil {
					return
				}
				canon := paths[i]
				src, ok := ws.readWorkspaceBytes(canon)
				if !ok {
					continue
				}
				results[i] = fileResult{
					canon:   canon,
					entries: extractFileSymbols(canon, src),
				}
			}
		}()
	}
	wg.Wait()

	idx.mu.Lock()
	for _, r := range results {
		if r.canon == "" {
			continue
		}
		if _, alreadyLive := idx.byFile[r.canon]; !alreadyLive {
			idx.byFile[r.canon] = r.entries
		}
	}
	idx.indexed = true
	idx.mu.Unlock()
}

func (idx *workspaceSymbolIndex) search(ctx context.Context, ws *workspaceState, query string, limit int) []symbolInformation {
	idx.ensureIndexed(ctx, ws)

	if limit <= 0 {
		limit = 200
	}
	lowerQ := strings.ToLower(strings.TrimSpace(query))

	type scored struct {
		rank  int
		entry workspaceSymbolEntry
	}

	idx.mu.RLock()
	var matches []scored
	for _, entries := range idx.byFile {
		for _, e := range entries {
			rank := 2
			if lowerQ != "" {
				switch {
				case e.lowerName == lowerQ:
					rank = 0
				case strings.HasPrefix(e.lowerName, lowerQ):
					rank = 1
				case strings.Contains(e.lowerName, lowerQ) ||
					(e.container != "" && strings.Contains(strings.ToLower(e.container+"."+e.name), lowerQ)):
					rank = 2
				default:
					continue
				}
			}
			matches = append(matches, scored{rank: rank, entry: e})
		}
	}
	idx.mu.RUnlock()

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].rank != matches[j].rank {
			return matches[i].rank < matches[j].rank
		}
		if matches[i].entry.name != matches[j].entry.name {
			return matches[i].entry.name < matches[j].entry.name
		}
		return matches[i].entry.canonicalPath < matches[j].entry.canonicalPath
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}

	out := make([]symbolInformation, 0, len(matches))
	for _, m := range matches {
		uri, ok := ws.canonicalToURI(m.entry.canonicalPath)
		if !ok {
			continue
		}
		out = append(out, symbolInformation{
			Name:          m.entry.name,
			Kind:          m.entry.kind,
			ContainerName: m.entry.container,
			Location: lspLocation{
				URI:   uri,
				Range: m.entry.rng,
			},
		})
	}
	return out
}

func extractFileSymbols(canonicalPath string, src []byte) []workspaceSymbolEntry {
	sf, err := syntax.Parse(canonicalPath, src)
	if err != nil || sf == nil || sf.AST == nil {
		return nil
	}
	ast := sf.AST
	orig := src
	if ast.SrcLen > 0 && int(ast.SrcLen) <= len(ast.Src) {
		orig = ast.Src[:ast.SrcLen]
	}
	li := newSrcLineIndex(orig)
	pkg := ast.Package.String(ast.Src)

	spanRange := func(sp parser.TextSpan) lspRange {
		if sp.IsEmpty() {
			p := li.offsetToPosition(orig, int(sp.Start))
			return lspRange{Start: p, End: p}
		}
		return lspRange{
			Start: li.offsetToPosition(orig, int(sp.Start)),
			End:   li.offsetToPosition(orig, int(sp.End)),
		}
	}

	var entries []workspaceSymbolEntry
	add := func(name, container string, kind protoc.LSPSymbolKind, sp parser.TextSpan) {
		if name == "" {
			return
		}
		entries = append(entries, workspaceSymbolEntry{
			name:          name,
			lowerName:     strings.ToLower(name),
			container:     container,
			kind:          int(kind),
			canonicalPath: canonicalPath,
			rng:           spanRange(sp),
		})
	}

	var walkMsg func(msgIdx uint32, container string)
	walkMsg = func(msgIdx uint32, container string) {
		m := &ast.Messages[msgIdx]
		if m.IsMapEntry {
			return
		}
		name := m.Name.String(ast.Src)
		add(name, container, protoc.LSPSymbolStruct, m.Name)
		childContainer := name
		if container != "" {
			childContainer = container + "." + name
		}
		for nmi := m.NestedMessages.Start; nmi < m.NestedMessages.End(); nmi++ {
			walkMsg(ast.ChildIndices[nmi], childContainer)
		}
		for nei := m.NestedEnums.Start; nei < m.NestedEnums.End(); nei++ {
			en := &ast.Enums[ast.ChildIndices[nei]]
			eName := en.Name.String(ast.Src)
			add(eName, childContainer, protoc.LSPSymbolEnum, en.Name)
		}
	}

	for i := ast.TopLevelMessages.Start; i < ast.TopLevelMessages.End(); i++ {
		walkMsg(ast.ChildIndices[i], pkg)
	}
	for i := ast.TopLevelEnums.Start; i < ast.TopLevelEnums.End(); i++ {
		en := &ast.Enums[ast.ChildIndices[i]]
		eName := en.Name.String(ast.Src)
		add(eName, pkg, protoc.LSPSymbolEnum, en.Name)
		evContainer := eName
		if pkg != "" {
			evContainer = pkg + "." + eName
		}
		for vi := en.Values.Start; vi < en.Values.End(); vi++ {
			ev := &ast.EnumValues[ast.ChildIndices[vi]]
			add(ev.Name.String(ast.Src), evContainer, protoc.LSPSymbolEnumMember, ev.Name)
		}
	}
	for si := range ast.Services {
		svc := &ast.Services[si]
		sName := svc.Name.String(ast.Src)
		add(sName, pkg, protoc.LSPSymbolInterface, svc.Name)
		mContainer := sName
		if pkg != "" {
			mContainer = pkg + "." + sName
		}
		for mi := svc.Methods.Start; mi < svc.Methods.End(); mi++ {
			m := &ast.Methods[ast.ChildIndices[mi]]
			add(m.Name.String(ast.Src), mContainer, protoc.LSPSymbolMethod, m.Name)
		}
	}

	return entries
}

func (ws *workspaceState) readWorkspaceBytes(canonicalPath string) ([]byte, bool) {
	ws.mu.RLock()
	if ov, ok := ws.overlaysByPath[canonicalPath]; ok {
		ws.mu.RUnlock()
		return ov, true
	}
	abs := ws.canonicalToAbs[canonicalPath]
	ws.mu.RUnlock()
	if abs == "" {
		return nil, false
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, false
	}
	return data, true
}
