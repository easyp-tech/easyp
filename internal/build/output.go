package build

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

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
	if req.Output == "" && (req.Format != 0 || req.Compression != 0) {
		return fmt.Errorf("--output-format and --compression require --output")
	}

	workDir, err := resolveWorkDir(req.WorkDir)
	if err != nil {
		return fmt.Errorf("resolveWorkDir: %w", err)
	}
	req.WorkDir = workDir

	var (
		format      Format
		compression Compression
		outPath     string
		outMode     os.FileMode
	)
	if req.Output != "" {
		format, compression = ResolveOutputEncoding(req.Output, req.Format, req.Compression)
		if format == FormatJSON || format == FormatTxtPB {
			req.ResolveExtensions = true
		}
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
	}

	res, err := Build(ctx, log, cache, req)
	if err != nil {
		return fmt.Errorf("Build: %w", err)
	}

	if req.Output == "" {
		log.Info(ctx, "build succeeded", slog.Int("files", len(res.Targets)))
		return nil
	}

	encoded, err := Encode(ctx, res, format, compression)
	if err != nil {
		return fmt.Errorf("Encode: %w", err)
	}

	if req.Output == "-" {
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
	log.Info(ctx, "descriptor set written", slog.String("path", outPath), slog.Int("files", len(res.DescriptorSet.GetFile())))
	return nil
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
