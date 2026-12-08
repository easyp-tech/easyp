package lsp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/easyp-tech/easyprotoc/protoc"

	"github.com/easyp-tech/easyp/internal/adapters/gitmodules"
	"github.com/easyp-tech/easyp/internal/config"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/core"
	"github.com/easyp-tech/easyp/internal/core/path_helpers"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/modules"
	policyresolver "github.com/easyp-tech/easyp/internal/policy"
	"github.com/easyp-tech/easyp/internal/rules"
	"github.com/easyp-tech/easyp/internal/sourceview"
	"github.com/easyp-tech/easyp/wellknownimports"
)

// WorkspaceConfig configures workspace discovery for an LSP server instance.
type WorkspaceConfig struct {
	RootDir    string
	ConfigPath string
	CacheDir   string
	Logger     logger.Logger
}

type workspaceState struct {
	rootDir    string
	configPath string
	cacheDir   string
	log        logger.Logger

	localRoots     modules.SourceRoots
	allRoots       modules.SourceRoots
	importRootDirs []string

	mu               sync.RWMutex
	canonicalToAbs   map[string]string
	absToCanonical   map[string]string
	localCanonicals  map[string]bool
	availableImports []string
	openURIs         map[string]string // canonical -> client URI
	overlaysByPath   map[string][]byte // canonical -> live buffer
	overlaysByAbs    map[string][]byte // canonicalFSPath(abs) -> live buffer
	indexedDisk      map[string][]byte // canonical -> initial disk snapshot loaded into session

	session     *protoc.LSPSession
	symbolIndex *workspaceSymbolIndex

	hasPolicy  bool
	policyDir  string
	policy     v1.Policy
	lintConfig config.LintConfig
}

func loadWorkspace(ctx context.Context, cfg WorkspaceConfig) (*workspaceState, error) {
	rootDir := cfg.RootDir
	if rootDir == "" {
		var err error
		rootDir, err = os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("Getwd: %w", err)
		}
	}
	rootDir = canonicalFSPath(rootDir)

	log := cfg.Logger
	if log == nil {
		log = logger.NewNop()
	}

	ws := &workspaceState{
		rootDir:         rootDir,
		configPath:      cfg.ConfigPath,
		cacheDir:        cfg.CacheDir,
		log:             log,
		canonicalToAbs:  make(map[string]string),
		absToCanonical:  make(map[string]string),
		localCanonicals: make(map[string]bool),
		openURIs:        make(map[string]string),
		overlaysByPath:  make(map[string][]byte),
		overlaysByAbs:   make(map[string][]byte),
		indexedDisk:     make(map[string][]byte),
		symbolIndex:     newWorkspaceSymbolIndex(),
	}

	var mod v1.Module
	var hasMod bool
	var cache *gitmodules.Cache
	if ws.cacheDir != "" {
		cache = gitmodules.New(ws.cacheDir)
	}

	if _, parsedMod, err := modules.ReadManifest(rootDir); err == nil {
		mod = parsedMod
		hasMod = true
		if localRoots, err := modules.ModuleSources(rootDir, mod); err == nil && len(localRoots) > 0 {
			ws.localRoots = localRoots
		}
	}
	if len(ws.localRoots) == 0 {
		ws.localRoots = modules.SourceRoots{{Path: rootDir}}
	}

	ws.allRoots = append(ws.allRoots, ws.localRoots...)
	if hasMod {
		if replacedRoots, err := modules.LocalSources(rootDir, mod); err == nil && len(replacedRoots) > 0 {
			ws.allRoots = append(ws.allRoots, replacedRoots...)
		}
		if cache != nil {
			ws.allRoots = append(ws.allRoots, loadCachedDepRoots(rootDir, cache)...)
		}
	}
	vendorDir := filepath.Join(rootDir, modules.VendorDir)
	if info, err := os.Stat(vendorDir); err == nil && info.IsDir() {
		ws.allRoots = append(ws.allRoots, modules.SourceRoot{Path: vendorDir})
	}

	seenRoot := make(map[string]bool, len(ws.allRoots))
	for _, r := range ws.allRoots {
		canonRoot := canonicalFSPath(r.Path)
		if seenRoot[canonRoot] {
			continue
		}
		seenRoot[canonRoot] = true
		ws.importRootDirs = append(ws.importRootDirs, canonRoot)
	}

	// Discover local workspace .proto paths across local roots without eagerly parsing them.
	seenCanon := make(map[string]bool)
	localRootSet := make(map[string]bool, len(ws.localRoots))
	for _, r := range ws.localRoots {
		rootAbs := canonicalFSPath(r.Path)
		localRootSet[rootAbs] = true
		_ = filepath.WalkDir(rootAbs, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if path != rootAbs && shouldSkipWorkspaceDir(rootAbs, path, d.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".proto" {
				return nil
			}
			rel, err := filepath.Rel(rootAbs, path)
			if err != nil || !filepath.IsLocal(rel) {
				return nil
			}
			canon := filepath.ToSlash(rel)
			if seenCanon[canon] {
				return nil
			}
			seenCanon[canon] = true
			canonAbs := canonicalFSPath(path)
			ws.canonicalToAbs[canon] = canonAbs
			ws.absToCanonical[canonAbs] = canon
			ws.localCanonicals[canon] = true
			ws.availableImports = append(ws.availableImports, canon)
			return nil
		})
	}

	// Collect importable paths from cached dependencies and embedded WKTs for completion.
	for _, rootDir := range ws.importRootDirs {
		if localRootSet[rootDir] {
			continue
		}
		_ = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if path != rootDir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(path) != ".proto" {
				return nil
			}
			rel, err := filepath.Rel(rootDir, path)
			if err != nil || !filepath.IsLocal(rel) {
				return nil
			}
			canon := filepath.ToSlash(rel)
			if seenCanon[canon] {
				return nil
			}
			seenCanon[canon] = true
			ws.availableImports = append(ws.availableImports, canon)
			return nil
		})
	}
	_ = fs.WalkDir(wellknownimports.Content, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".proto" {
			return nil
		}
		if !seenCanon[path] {
			seenCanon[path] = true
			ws.availableImports = append(ws.availableImports, path)
		}
		return nil
	})
	sort.Strings(ws.availableImports)

	// Load easyp.yaml lint policy (best-effort, non-mutating).
	ws.loadLintPolicy(ctx, hasMod, mod, cache)

	// Build lazy compiler LSP session; files and transitive imports are indexed on demand.
	session, err := protoc.NewLSPSession(
		ctx,
		nil,
		protoc.WithResolverOnly(&workspaceResolver{ws: ws}),
		protoc.WithStandardImports(true),
	)
	if err != nil {
		return nil, fmt.Errorf("NewLSPSession: %w", err)
	}
	ws.session = session

	return ws, nil
}

func loadCachedDepRoots(moduleDir string, cache *gitmodules.Cache) modules.SourceRoots {
	lock, err := modules.ReadLock(filepath.Join(moduleDir, v1.LockFile))
	if err != nil {
		return nil
	}
	if roots, err := modules.CachedSources(lock, cache); err == nil {
		return roots
	}
	// Fallback: load whichever locked modules are already present in the local cache.
	var roots modules.SourceRoots
	for _, entry := range lock.Modules {
		installDir, dep, err := cache.Cached(entry)
		if err != nil {
			continue
		}
		depRoots, err := modules.ModuleSources(installDir, dep)
		if err != nil {
			continue
		}
		roots = append(roots, depRoots...)
	}
	return roots
}

func shouldSkipWorkspaceDir(rootAbs, path, name string) bool {
	if name == ".git" || name == "node_modules" || name == modules.VendorDir || strings.HasPrefix(name, ".") {
		return true
	}
	return path_helpers.ShouldSkipV1SourceDir(rootAbs, path)
}

func (ws *workspaceState) loadLintPolicy(ctx context.Context, hasMod bool, mod v1.Module, cache *gitmodules.Cache) {
	policyPath := ws.configPath
	if policyPath == "" {
		policyPath = filepath.Join(ws.rootDir, v1.PolicyFile)
	} else if !filepath.IsAbs(policyPath) {
		policyPath = filepath.Join(ws.rootDir, policyPath)
	}
	policyPath = canonicalFSPath(policyPath)

	raw, err := os.ReadFile(policyPath)
	if err != nil {
		return
	}
	pol, err := v1.ParsePolicy(bytes.NewReader(raw))
	if err != nil {
		return
	}

	effective := pol
	if pol.Linters.Extends != "" {
		res := policyresolver.NewResolver(ws.rootDir, func(graphCtx context.Context, moduleDir string) (modules.PolicyGraph, error) {
			if cache == nil {
				return modules.PolicyGraph{}, os.ErrNotExist
			}
			return modules.ResolvePolicyGraph(graphCtx, moduleDir, cache, true)
		})
		moduleDir := ""
		if hasMod {
			moduleDir = ws.rootDir
		}
		resolved, resolveErr := res.ResolveLint(ctx, policyresolver.LintInput{
			PolicyPath: policyPath,
			Policy:     pol,
			ModuleDir:  moduleDir,
		})
		if resolveErr != nil {
			return
		}
		effective = resolved.Policy
	}

	lintCfg, err := effective.LintConfig()
	if err != nil {
		return
	}
	if hasMod {
		lintCfg.PackageDirectoryPrefix = packageDirectoryPrefix(mod.Name)
	}
	ws.hasPolicy = true
	ws.policyDir = filepath.Dir(policyPath)
	ws.policy = effective
	ws.lintConfig = lintCfg
}

func packageDirectoryPrefix(identity string) string {
	logical := filepath.ToSlash(strings.TrimSuffix(identity, "/"))
	if major, err := v1.ModulePathMajor(identity); err == nil && major != "" {
		logical = strings.TrimSuffix(logical, major)
	}
	logical = strings.TrimSuffix(logical, "/")
	if logical == "" {
		return ""
	}
	base := filepath.Base(logical)
	return strings.TrimSuffix(base, ".git")
}

// uriToCanonical resolves a client file:// URI to its canonical proto import path and canonical OS path.
func (ws *workspaceState) uriToCanonical(rawURI string) (canonical string, absPath string, err error) {
	p, err := URIToPath(rawURI)
	if err != nil {
		return "", "", err
	}
	canonAbs := canonicalFSPath(p)

	ws.mu.RLock()
	if known, ok := ws.absToCanonical[canonAbs]; ok {
		ws.mu.RUnlock()
		return known, canonAbs, nil
	}
	ws.mu.RUnlock()

	// Match against longest import root (local roots, replaced deps, cached deps).
	var bestCanon string
	bestRootLen := -1
	for _, rootDir := range ws.importRootDirs {
		rel, relErr := filepath.Rel(rootDir, canonAbs)
		if relErr != nil || !filepath.IsLocal(rel) {
			continue
		}
		if len(rootDir) > bestRootLen {
			bestRootLen = len(rootDir)
			bestCanon = filepath.ToSlash(rel)
		}
	}
	if bestCanon == "" {
		// Check materialized WKT directory under <cacheDir>/v1/wkt.
		if ws.cacheDir != "" {
			wktRoot := canonicalFSPath(filepath.Join(ws.cacheDir, "v1", "wkt"))
			if rel, relErr := filepath.Rel(wktRoot, canonAbs); relErr == nil && filepath.IsLocal(rel) {
				bestCanon = filepath.ToSlash(rel)
			}
		}
	}
	if bestCanon == "" {
		if rel, relErr := filepath.Rel(ws.rootDir, canonAbs); relErr == nil && filepath.IsLocal(rel) {
			bestCanon = filepath.ToSlash(rel)
		} else {
			bestCanon = filepath.Base(canonAbs)
		}
	}

	ws.mu.Lock()
	ws.absToCanonical[canonAbs] = bestCanon
	if _, exists := ws.canonicalToAbs[bestCanon]; !exists {
		ws.canonicalToAbs[bestCanon] = canonAbs
	}
	ws.mu.Unlock()

	return bestCanon, canonAbs, nil
}

// canonicalToURI maps a canonical proto path back to a file:// URI for Go-to-Definition.
func (ws *workspaceState) canonicalToURI(canonicalPath string) (string, bool) {
	clean := filepath.ToSlash(filepath.Clean(canonicalPath))

	ws.mu.RLock()
	if u, ok := ws.openURIs[clean]; ok && u != "" {
		ws.mu.RUnlock()
		return u, true
	}
	if abs, ok := ws.canonicalToAbs[clean]; ok && abs != "" {
		ws.mu.RUnlock()
		return PathToURI(abs), true
	}
	ws.mu.RUnlock()

	// Search local and dependency roots on disk.
	for _, rootDir := range ws.importRootDirs {
		candidate := filepath.Join(rootDir, filepath.FromSlash(clean))
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			canonAbs := canonicalFSPath(candidate)
			ws.mu.Lock()
			ws.canonicalToAbs[clean] = canonAbs
			ws.absToCanonical[canonAbs] = clean
			ws.mu.Unlock()
			return PathToURI(canonAbs), true
		}
	}

	// Lazily materialize embedded well-known types (google/protobuf/*.proto) into cache.
	if wktPath, ok := ws.materializeWKT(clean); ok {
		return PathToURI(wktPath), true
	}

	return "", false
}

func (ws *workspaceState) materializeWKT(canonicalPath string) (string, bool) {
	if !filepath.IsLocal(filepath.FromSlash(canonicalPath)) {
		return "", false
	}
	data, err := wellknownimports.Content.ReadFile(canonicalPath)
	if err != nil {
		return "", false
	}
	baseDir := ws.cacheDir
	if baseDir == "" {
		baseDir = filepath.Join(os.TempDir(), "easyp-lsp")
	}
	target := filepath.Join(baseDir, "v1", "wkt", filepath.FromSlash(canonicalPath))
	if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, data) {
		return target, true
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", false
	}
	_ = os.Chmod(target, 0o644)
	if err := os.WriteFile(target, data, 0o444); err != nil {
		return "", false
	}
	return target, true
}

func (ws *workspaceState) setOverlay(canonical, absPath, clientURI string, content []byte) {
	buf := slices.Clone(content)
	ws.mu.Lock()
	ws.openURIs[canonical] = clientURI
	ws.overlaysByPath[canonical] = buf
	ws.overlaysByAbs[absPath] = buf
	ws.canonicalToAbs[canonical] = absPath
	ws.absToCanonical[absPath] = canonical
	ws.mu.Unlock()
}

func (ws *workspaceState) clearOverlay(canonical, absPath string) {
	ws.mu.Lock()
	delete(ws.openURIs, canonical)
	delete(ws.overlaysByPath, canonical)
	delete(ws.overlaysByAbs, absPath)
	ws.mu.Unlock()
}

func (ws *workspaceState) matchesIndexedDisk(canonical string, content []byte) bool {
	ws.mu.RLock()
	disk, ok := ws.indexedDisk[canonical]
	ws.mu.RUnlock()
	return ok && bytes.Equal(disk, content)
}

func (ws *workspaceState) isLocalFile(canonicalPath string) bool {
	clean := filepath.ToSlash(filepath.Clean(canonicalPath))
	ws.mu.RLock()
	if ws.localCanonicals[clean] {
		ws.mu.RUnlock()
		return true
	}
	abs := ws.canonicalToAbs[clean]
	ws.mu.RUnlock()
	if abs == "" {
		return false
	}
	for _, r := range ws.localRoots {
		rel, err := filepath.Rel(canonicalFSPath(r.Path), abs)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// ensureCandidatesForSymbol scans unindexed local workspace .proto files in parallel
// for occurrences of needle and batch-loads only matching files into the LSP session.
func (ws *workspaceState) ensureCandidatesForSymbol(ctx context.Context, needle string) {
	if needle == "" || ws.session == nil {
		return
	}
	needleBytes := []byte(needle)

	type candidate struct {
		canon string
		abs   string
	}
	ws.mu.RLock()
	unloaded := make([]candidate, 0, len(ws.localCanonicals))
	for canon := range ws.localCanonicals {
		if ws.session.HasFile(canon) {
			continue
		}
		if abs := ws.canonicalToAbs[canon]; abs != "" {
			unloaded = append(unloaded, candidate{canon: canon, abs: abs})
		}
	}
	ws.mu.RUnlock()

	if len(unloaded) == 0 {
		return
	}

	workers := runtime.NumCPU()
	if workers > len(unloaded) {
		workers = len(unloaded)
	}
	if workers < 1 {
		workers = 1
	}

	matched := make([]bool, len(unloaded))
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1) - 1)
				if i >= len(unloaded) {
					return
				}
				if ctx != nil && ctx.Err() != nil {
					return
				}
				raw, err := os.ReadFile(unloaded[i].abs)
				if err != nil {
					continue
				}
				if bytes.Contains(raw, needleBytes) {
					matched[i] = true
				}
			}
		}()
	}
	wg.Wait()

	var toLoad []string
	for i, ok := range matched {
		if ok {
			toLoad = append(toLoad, unloaded[i].canon)
		}
	}
	if len(toLoad) > 0 {
		_ = ws.session.EnsureFilesLoaded(ctx, toLoad)
	}
}

// workspaceResolver serves protoc.LSPSession from overlays, workspace/dependency roots, and WKT.
type workspaceResolver struct {
	ws *workspaceState
}

func (r *workspaceResolver) FindFileByPath(ctx context.Context, path string) ([]byte, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	clean := filepath.ToSlash(filepath.Clean(path))

	r.ws.mu.RLock()
	if ov, ok := r.ws.overlaysByPath[clean]; ok {
		r.ws.mu.RUnlock()
		return ov, nil
	}
	knownAbs := r.ws.canonicalToAbs[clean]
	r.ws.mu.RUnlock()

	if knownAbs != "" {
		if data, err := os.ReadFile(knownAbs); err == nil {
			r.ws.mu.Lock()
			if _, exists := r.ws.indexedDisk[clean]; !exists {
				r.ws.indexedDisk[clean] = data
			}
			r.ws.mu.Unlock()
			return data, nil
		}
	}

	for _, rootDir := range r.ws.importRootDirs {
		candidate := filepath.Join(rootDir, filepath.FromSlash(clean))
		data, err := os.ReadFile(candidate)
		if err != nil {
			continue
		}
		canonAbs := canonicalFSPath(candidate)
		r.ws.mu.Lock()
		r.ws.canonicalToAbs[clean] = canonAbs
		r.ws.absToCanonical[canonAbs] = clean
		if _, exists := r.ws.indexedDisk[clean]; !exists {
			r.ws.indexedDisk[clean] = data
		}
		r.ws.mu.Unlock()
		return data, nil
	}

	if data, err := wellknownimports.Content.ReadFile(clean); err == nil {
		return data, nil
	}

	return nil, protoc.ErrFileNotFound
}

// lintFile runs easyp's v1 lint rules on a single workspace file using live overlays.
func (ws *workspaceState) lintFile(ctx context.Context, absPath string, content []byte) []lspDiagnostic {
	if !ws.hasPolicy {
		return nil
	}
	relFromRoot, err := filepath.Rel(ws.rootDir, absPath)
	if err != nil || !filepath.IsLocal(relFromRoot) {
		return nil
	}
	relFromPolicy := relFromRoot
	if ws.policyDir != "" {
		if r, relErr := filepath.Rel(ws.policyDir, absPath); relErr == nil && filepath.IsLocal(r) {
			relFromPolicy = r
		}
	}
	excludedLinters, excludeFile, err := ws.policy.Linters.ExclusionsForPath(filepath.ToSlash(relFromPolicy))
	if err != nil || excludeFile {
		return nil
	}

	lintRules, ignoreOnly, err := rules.New(ws.lintConfig)
	if err != nil {
		return nil
	}

	session := sourceview.NewSession()
	defer func() { _ = session.Close() }()

	allowed := ws.allRoots.FileAllowed()
	baseOpener := ws.allRoots.SourceOpenerIn(session, allowed)

	overlayOpener := func(path string) (io.ReadCloser, error) {
		canon := canonicalFSPath(path)
		ws.mu.RLock()
		ov, ok := ws.overlaysByAbs[canon]
		ws.mu.RUnlock()
		if ok {
			return io.NopCloser(bytes.NewReader(ov)), nil
		}
		if baseOpener != nil {
			f, openErr := baseOpener(path)
			if openErr == nil || !errors.Is(openErr, os.ErrNotExist) {
				return f, openErr
			}
		}
		return os.Open(path)
	}

	c := core.New(core.Options{
		Rules:               lintRules,
		Ignore:              append(append([]string(nil), ws.lintConfig.Ignore...), modules.VendorDir),
		IgnoreOnly:          ignoreOnly,
		AllowCommentIgnores: ws.lintConfig.AllowCommentIgnores,
		KnownLintRules:      rules.AllRuleNames(),
		Logger:              logger.NewNop(),
		ImportRoots:         ws.importRootDirs,
		OpenSourceFile:      overlayOpener,
		SourceSession:       session,
	})

	scanPath := filepath.ToSlash(relFromRoot)
	walker := &overlayLintWalker{
		rootDir: ws.rootDir,
		files:   []string{scanPath},
		ws:      ws,
	}

	issues, err := c.Lint(ctx, walker)
	if err != nil || len(issues) == 0 {
		return nil
	}

	li := newSrcLineIndex(content)
	out := make([]lspDiagnostic, 0, len(issues))
	for _, issue := range issues {
		if issue.RuleName == core.CompileRuleName {
			continue
		}
		if isRuleExcluded(issue.RuleName, excludedLinters) {
			continue
		}
		out = append(out, lspDiagnostic{
			Range:    li.lintPositionToRange(content, issue.Position),
			Severity: severityWarning,
			Code:     issue.RuleName,
			Source:   sourceLint,
			Message:  issue.Message,
		})
	}
	return out
}

type srcLineIndex struct {
	starts []int
}

func isRuleExcluded(name string, selections []string) bool {
	if len(selections) == 0 {
		return false
	}
	if slices.Contains(selections, name) {
		return true
	}
	for _, group := range rules.V1Groups() {
		if slices.Contains(selections, group.Key) && slices.Contains(group.Rules, name) {
			return true
		}
	}
	return false
}

func newSrcLineIndex(src []byte) srcLineIndex {
	starts := make([]int, 1, len(src)/32+1)
	starts[0] = 0
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return srcLineIndex{starts: starts}
}

func (li srcLineIndex) offsetToPosition(src []byte, offset int) lspPosition {
	if len(src) == 0 {
		return lspPosition{}
	}
	if offset < 0 {
		offset = 0
	}
	if offset > len(src) {
		offset = len(src)
	}
	line := sort.Search(len(li.starts), func(i int) bool {
		return li.starts[i] > offset
	}) - 1
	if line < 0 {
		line = 0
	}
	return lspPosition{
		Line:      line,
		Character: utf16LenBytes(src[li.starts[line]:offset]),
	}
}

func utf16LenBytes(b []byte) int {
	units := 0
	for len(b) > 0 {
		if b[0] < utf8.RuneSelf {
			units++
			b = b[1:]
			continue
		}
		r, size := utf8.DecodeRune(b)
		if size <= 0 {
			break
		}
		n := utf16.RuneLen(r)
		if n < 0 {
			n = 1
		}
		units += n
		b = b[size:]
	}
	return units
}

func (li srcLineIndex) lintPositionToRange(src []byte, pos core.Position) lspRange {
	if pos.Offset > 0 && pos.Offset <= len(src) {
		start := li.offsetToPosition(src, pos.Offset)
		endOff := lintTokenEnd(src, pos.Offset)
		end := li.offsetToPosition(src, endOff)
		return lspRange{
			Start: start,
			End:   end,
		}
	}
	line := pos.Line - 1
	if line < 0 {
		line = 0
	}
	col := pos.Column - 1
	if col < 0 {
		col = 0
	}
	return lspRange{
		Start: lspPosition{Line: line, Character: col},
		End:   lspPosition{Line: line, Character: col + 1},
	}
}

func lintTokenEnd(src []byte, start int) int {
	if start >= len(src) {
		return len(src)
	}
	end := start
	for end < len(src) && src[end] != '\n' && src[end] != '\r' {
		b := src[end]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.' {
			end++
			continue
		}
		break
	}
	if end == start {
		return start + 1
	}
	return end
}

type overlayLintWalker struct {
	rootDir string
	files   []string
	ws      *workspaceState
}

func (w *overlayLintWalker) RootPath() string { return w.rootDir }

func (w *overlayLintWalker) WalkDir(callback func(path string, err error) error) error {
	for _, f := range w.files {
		if err := callback(f, nil); err != nil {
			return err
		}
	}
	return nil
}

func (w *overlayLintWalker) Open(name string) (io.ReadCloser, error) {
	full := canonicalFSPath(filepath.Join(w.rootDir, filepath.FromSlash(name)))
	w.ws.mu.RLock()
	ov, ok := w.ws.overlaysByAbs[full]
	w.ws.mu.RUnlock()
	if ok {
		return io.NopCloser(bytes.NewReader(ov)), nil
	}
	return os.Open(full)
}

func (w *overlayLintWalker) Create(string) (io.WriteCloser, error) {
	return nil, os.ErrPermission
}

func (w *overlayLintWalker) Exists(name string) bool {
	full := canonicalFSPath(filepath.Join(w.rootDir, filepath.FromSlash(name)))
	w.ws.mu.RLock()
	_, ok := w.ws.overlaysByAbs[full]
	w.ws.mu.RUnlock()
	if ok {
		return true
	}
	_, err := os.Stat(full)
	return err == nil
}

func (w *overlayLintWalker) Remove(string) error {
	return os.ErrPermission
}
