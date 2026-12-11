package build

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/easyp-tech/easyp/internal/compilerbackend"
	"github.com/easyp-tech/easyp/internal/fs/fs"
	"github.com/easyp-tech/easyp/internal/logger"
	"github.com/easyp-tech/easyp/internal/modules"
)

// Run executes a descriptor build and writes the encoded output when requested.
// When Request.Output is empty, Run performs a compile-only check and writes
// nothing. When Request.Output is "-", encoded bytes are written to stdout.
func Run(ctx context.Context, log logger.Logger, cache modules.Cache, req Request, stdout io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = logger.NewNop()
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("Err: %w", err)
	}
	if req.Output == "" && (req.Format != 0 || req.Compression != 0) {
		return fmt.Errorf("--output-format and --compression require --output")
	}

	workDir, err := resolveWorkDir(req.WorkDir)
	if err != nil {
		return fmt.Errorf("resolveWorkDir: %w", err)
	}
	req.WorkDir = workDir

	if req.Output == "" {
		return runCompileOnly(ctx, log, cache, req)
	}

	format, compression := ResolveOutputEncoding(req.Output, req.Format, req.Compression)

	var (
		outPath string
		outMode os.FileMode
	)
	if req.Output != "-" {
		outPath = req.Output
		if !filepath.IsAbs(outPath) {
			outPath = filepath.Join(workDir, outPath)
		}
		outMode, err = preflightOutputFile(outPath)
		if err != nil {
			return fmt.Errorf("preflightOutputFile: %w", err)
		}
	}

	if format == FormatBinPB {
		encoded, fileCount, err := buildBinPB(ctx, log, cache, req, compression)
		if err != nil {
			return fmt.Errorf("buildBinPB: %w", err)
		}
		return writeBuildOutput(ctx, log, req.Output, outPath, outMode, encoded, fileCount, stdout)
	}

	req.ResolveExtensions = true
	res, err := Build(ctx, log, cache, req)
	if err != nil {
		return fmt.Errorf("Build: %w", err)
	}

	encoded, err := Encode(ctx, res, format, compression)
	if err != nil {
		return fmt.Errorf("Encode: %w", err)
	}

	return writeBuildOutput(ctx, log, req.Output, outPath, outMode, encoded, len(res.DescriptorSet.GetFile()), stdout)
}

func runCompileOnly(ctx context.Context, log logger.Logger, cache modules.Cache, req Request) (resultErr error) {
	prepared, err := prepareBuild(ctx, cache, req)
	if err != nil {
		return fmt.Errorf("prepareBuild: %w", err)
	}
	defer func() {
		closeErr := prepared.close()
		if closeErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("Close: %w", closeErr))
		}
	}()

	log.Debug(ctx, "compiling build targets",
		slog.String("module_dir", prepared.moduleDir),
		slog.String("module", prepared.moduleName),
		slog.Int("targets", len(prepared.targets)),
		slog.Bool("exclude_imports", false),
		slog.Bool("exclude_source_info", true),
	)

	_, err = compilerbackend.CompileWireBytes(ctx, compilerbackend.Request{
		Files:           prepared.targets,
		ImportPaths:     prepared.allRoots.Paths(),
		Accessor:        prepared.opener,
		StandardImports: true,
		SourceInfo:      false,
		ExcludeImports:  false,
	})
	if err != nil {
		return fmt.Errorf("CompileWireBytes: %w", err)
	}

	log.Info(ctx, "build succeeded", slog.Int("files", len(prepared.targets)))
	return nil
}

func buildBinPB(ctx context.Context, log logger.Logger, cache modules.Cache, req Request, compression Compression) (_ []byte, _ int, resultErr error) {
	prepared, err := prepareBuild(ctx, cache, req)
	if err != nil {
		return nil, 0, fmt.Errorf("prepareBuild: %w", err)
	}
	defer func() {
		closeErr := prepared.close()
		if closeErr != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("Close: %w", closeErr))
		}
	}()

	log.Debug(ctx, "compiling build targets",
		slog.String("module_dir", prepared.moduleDir),
		slog.String("module", prepared.moduleName),
		slog.Int("targets", len(prepared.targets)),
		slog.Bool("exclude_imports", req.ExcludeImports),
		slog.Bool("exclude_source_info", req.ExcludeSourceInfo),
	)

	wire, err := compilerbackend.CompileWireBytes(ctx, compilerbackend.Request{
		Files:           prepared.targets,
		ImportPaths:     prepared.allRoots.Paths(),
		Accessor:        prepared.opener,
		StandardImports: true,
		SourceInfo:      !req.ExcludeSourceInfo,
		ExcludeImports:  req.ExcludeImports,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("CompileWireBytes: %w", err)
	}

	fileCount := countDescriptorFiles(wire)
	switch compression {
	case CompressionNone:
		return wire, fileCount, nil
	case CompressionGzip:
		compressed, err := compressGzip(wire)
		if err != nil {
			return nil, 0, fmt.Errorf("compressGzip: %w", err)
		}
		return compressed, fileCount, nil
	default:
		return nil, 0, fmt.Errorf("invalid compression %d", compression)
	}
}

func writeBuildOutput(
	ctx context.Context,
	log logger.Logger,
	output string,
	outPath string,
	outMode os.FileMode,
	encoded []byte,
	fileCount int,
	stdout io.Writer,
) error {
	if output == "-" {
		if stdout == nil {
			stdout = os.Stdout
		}
		if _, err := stdout.Write(encoded); err != nil {
			return fmt.Errorf("Write: %w", err)
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return fmt.Errorf("MkdirAll: %w", err)
	}
	if err := fs.WriteAtomicFile(outPath, encoded, outMode); err != nil {
		return fmt.Errorf("WriteAtomicFile: %w", err)
	}
	log.Info(ctx, "descriptor set written", slog.String("path", outPath), slog.Int("files", fileCount))
	return nil
}

func countDescriptorFiles(wire []byte) int {
	count := 0
	for remaining := wire; len(remaining) > 0; {
		number, kind, tagLen := protowire.ConsumeTag(remaining)
		if tagLen < 0 {
			break
		}
		valueLen := protowire.ConsumeFieldValue(number, kind, remaining[tagLen:])
		if valueLen < 0 {
			break
		}
		if number == 1 && kind == protowire.BytesType {
			count++
		}
		remaining = remaining[tagLen+valueLen:]
	}
	return count
}

func preflightOutputFile(path string) (os.FileMode, error) {
	mode := os.FileMode(0o644)
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return 0, fmt.Errorf("build output %q is not a regular file", path)
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return 0, fmt.Errorf("Lstat: %w", err)
	}

	if _, err := canonicalOutputPath(path); err != nil {
		return 0, fmt.Errorf("canonicalOutputPath: %w", err)
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		dirInfo, statErr := os.Stat(dir)
		if statErr == nil {
			if !dirInfo.IsDir() {
				return 0, fmt.Errorf("build output parent %q is not a directory", dir)
			}
			break
		}
		if !os.IsNotExist(statErr) || filepath.Dir(dir) == dir {
			return 0, fmt.Errorf("Stat: %w", statErr)
		}
	}
	return mode, nil
}

// canonicalOutputPath resolves existing ancestor symlinks while rejecting
// dangling parent symlinks before any directory is created.
func canonicalOutputPath(outputPath string) (string, error) {
	directory := filepath.Dir(outputPath)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(directory)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Join(resolved, filepath.Base(outputPath)), nil
		}
		if !os.IsNotExist(err) || directory == filepath.Dir(directory) {
			return "", fmt.Errorf("EvalSymlinks: %w", err)
		}
		if _, statErr := os.Lstat(directory); statErr == nil {
			return "", fmt.Errorf("EvalSymlinks: %w", err)
		} else if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("Lstat: %w", statErr)
		}
		missing = append(missing, filepath.Base(directory))
		directory = filepath.Dir(directory)
	}
}
