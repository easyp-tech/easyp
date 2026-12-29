package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/easyp-tech/easyp/internal/adapters/gitmodules"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	disk "github.com/easyp-tech/easyp/internal/fs/fs"
)

type initializationPrompter interface {
	Input(context.Context, string, string) (string, error)
	Confirm(context.Context, string, bool) (bool, error)
}

type initV1Options struct {
	identity string
	roots    []string
	writer   io.Writer
}

type initialConfigFile struct {
	name     string
	contents []byte
}

type initialConfigResult struct {
	file   initialConfigFile
	status string
	write  bool
}

// initializeV1 writes the three independent v1 files with default options.
func initializeV1(ctx context.Context, root, identity string, prompt initializationPrompter) error {
	return initializeV1WithOptions(ctx, root, initV1Options{identity: identity, writer: io.Discard}, prompt)
}

// initializeV1WithOptions writes the three independent v1 files. All overwrite
// choices are collected before changing any file, so declining one cannot truncate it.
func initializeV1WithOptions(ctx context.Context, root string, opts initV1Options, prompt initializationPrompter) error {
	if err := checkV1Initialization(root); err != nil {
		return fmt.Errorf("checkV1Initialization: %w", err)
	}
	if err := v1.ValidateModuleRoots(opts.roots); err != nil {
		return fmt.Errorf("ValidateModuleRoots: %w", err)
	}
	identity, err := initialModuleIdentity(ctx, root, opts.identity, prompt)
	if err != nil {
		return fmt.Errorf("initialModuleIdentity: %w", err)
	}
	if len(strings.Fields(identity)) != 1 || strings.ContainsAny(identity, "\r\n") {
		return fmt.Errorf("expected one module identity, without whitespace or newlines")
	}
	identity = v1.TrimModuleIdentityTrailingSlash(identity)
	manifest := formatInitialManifest(identity, opts.roots)
	if _, err := v1.ParseModule(bytes.NewReader(manifest)); err != nil {
		return fmt.Errorf("ParseModule: %w", err)
	}
	baseline := gitmodules.WorkspaceDefaultBranch(ctx, root)
	files := []initialConfigFile{
		{name: v1.ModuleFile, contents: manifest},
		{name: v1.PolicyFile, contents: []byte("version: v1\nlinters:\n  default: STANDARD\nbreaking:\n  baseline: " + baseline + "\n")},
		{name: v1.GenerateFile, contents: []byte("version: v1\nplugins: []\n")},
	}
	results, err := confirmInitialConfigFiles(ctx, root, files, prompt)
	if err != nil {
		return fmt.Errorf("confirmInitialConfigFiles: %w", err)
	}
	for _, res := range results {
		if !res.write {
			continue
		}
		if err := disk.WriteAtomicFile(filepath.Join(root, res.file.name), res.file.contents, 0o644); err != nil {
			return fmt.Errorf("WriteAtomicFile: %w", err)
		}
	}
	writer := opts.writer
	if writer == nil {
		writer = io.Discard
	}
	if _, err := fmt.Fprintf(writer, "Initialized EasyP v1 module %s\n", identity); err != nil {
		return fmt.Errorf("Fprintf: %w", err)
	}
	for _, res := range results {
		if _, err := fmt.Fprintf(writer, "  %-9s %s\n", res.status, res.file.name); err != nil {
			return fmt.Errorf("Fprintf: %w", err)
		}
	}
	return nil
}

func formatInitialManifest(identity string, roots []string) []byte {
	if len(roots) == 0 {
		return []byte("module " + identity + "\n")
	}
	var buf strings.Builder
	buf.WriteString("module " + identity + "\n\nroots (\n")
	for _, r := range roots {
		buf.WriteString("\t" + r + "\n")
	}
	buf.WriteString(")\n")
	return []byte(buf.String())
}

func checkV1Initialization(root string) error {
	for _, name := range []string{"buf.yaml", "buf.yml"} {
		_, err := os.Stat(filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("Stat: %w", err)
		}
		return fmt.Errorf("%s exists: Buf dependency migration needs explicit Git module mappings and is not available yet", name)
	}
	policyBytes, policyFound, err := readOptionalFile(filepath.Join(root, v1.PolicyFile))
	if err != nil {
		return fmt.Errorf("readOptionalFile: %w", err)
	}
	if policyFound && isLegacyV0Policy(policyBytes) {
		return fmt.Errorf("legacy EasyP v0 configuration detected in %s: run \"easyp migrate\" to convert to v1", v1.PolicyFile)
	}
	if !policyFound {
		_, err := os.Stat(filepath.Join(root, "easyp.lock"))
		if err == nil {
			return fmt.Errorf("easyp.lock exists without native v1 configuration: run \"easyp migrate\" to convert to v1")
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("Stat: %w", err)
		}
	}
	return nil
}

func isLegacyV0Policy(raw []byte) bool {
	if v1.LegacyPolicy(raw) {
		return true
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	mapping := doc.Content[0]
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		if key.Value == "version" {
			if value.Value == "v1" {
				return false
			}
			if value.Value == "v1alpha" {
				return true
			}
		}
		if key.Value == "breaking" && value.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(value.Content); j += 2 {
				if value.Content[j].Value == "against_git_ref" {
					return true
				}
			}
		}
	}
	return false
}

func initialModuleIdentity(ctx context.Context, root, identity string, prompt initializationPrompter) (string, error) {
	if identity != "" {
		return identity, nil
	}
	raw, found, err := readOptionalFile(filepath.Join(root, v1.ModuleFile))
	if err != nil {
		return "", fmt.Errorf("readOptionalFile: %w", err)
	}
	if found {
		module, err := v1.ParseModule(bytes.NewReader(raw))
		if err != nil {
			return "", fmt.Errorf("ParseModule: %w", err)
		}
		return module.Name, nil
	}
	if identity := gitmodules.WorkspaceIdentity(ctx, root); identity != "" {
		return identity, nil
	}
	value, err := prompt.Input(ctx, "Protobuf module identity (for example github.com/acme/service)", "")
	if err != nil {
		return "", fmt.Errorf("module identity is required; pass --module: %w", err)
	}
	return strings.TrimSpace(value), nil
}

func confirmInitialConfigFiles(ctx context.Context, root string, files []initialConfigFile, prompt initializationPrompter) ([]initialConfigResult, error) {
	results := make([]initialConfigResult, 0, len(files))
	for _, file := range files {
		path := filepath.Join(root, file.name)
		current, found, err := readOptionalFile(path)
		if err != nil {
			return nil, fmt.Errorf("readOptionalFile: %w", err)
		}
		if !found {
			results = append(results, initialConfigResult{file: file, status: "created", write: true})
			continue
		}
		if bytes.Equal(current, file.contents) {
			results = append(results, initialConfigResult{file: file, status: "unchanged", write: false})
			continue
		}
		overwrite, err := prompt.Confirm(ctx, file.name+" already exists. Overwrite?", false)
		if err != nil {
			return nil, fmt.Errorf("Confirm: %w", err)
		}
		if !overwrite {
			results = append(results, initialConfigResult{file: file, status: "skipped", write: false})
			continue
		}
		results = append(results, initialConfigResult{file: file, status: "updated", write: true})
	}
	return results, nil
}
