package api

import (
	"fmt"
	"os"

	"github.com/urfave/cli/v2"

	"github.com/easyp-tech/easyp/internal/build"
	"github.com/easyp-tech/easyp/internal/flags"
)

var _ Handler = (*Build)(nil)

// Build compiles a producer protobuf module or directory and optionally writes
// a deterministic FileDescriptorSet without invoking generation plugins.
type Build struct{}

const (
	flagBuildDir               = "dir"
	flagBuildOutput            = "output"
	flagBuildOutputFormat      = "output-format"
	flagBuildCompression       = "compression"
	flagBuildExcludeImports    = "exclude-imports"
	flagBuildExcludeSourceInfo = "exclude-source-info"
	flagBuildPath              = "path"
	flagBuildPackage           = "package"
)

// Command implements Handler.
func (b Build) Command() *cli.Command {
	return &cli.Command{
		Name:        "build",
		Usage:       "compile proto files and optionally export a FileDescriptorSet",
		UsageText:   "easyp build [command options]",
		Description: "Compile a protobuf module (or plain directory) and verify imports without requiring easyp.gen.yaml or running plugins. Supply --output to write a FileDescriptorSet to a file or '-' for stdout.",
		Action:      b.Action,
		Flags: []cli.Flag{
			flags.Frozen(),
			&cli.StringFlag{
				Name:  flagBuildDir,
				Usage: "module or source directory to build (default: nearest ancestor protobuf.mod or current directory)",
			},
			&cli.StringFlag{
				Name:    flagBuildOutput,
				Aliases: []string{"o"},
				Usage:   "write compiled FileDescriptorSet to path, or '-' for stdout (omit for compile-only check)",
			},
			&cli.StringFlag{
				Name:  flagBuildOutputFormat,
				Usage: "output serialization format: binpb, json, or txtpb (default: inferred from --output extension, or binpb)",
			},
			&cli.StringFlag{
				Name:  flagBuildCompression,
				Usage: "output compression: none or gzip (default: inferred from --output .gz suffix, or none)",
			},
			&cli.BoolFlag{
				Name:  flagBuildExcludeImports,
				Usage: "exclude transitive dependency and well-known imports from the output descriptor set",
			},
			&cli.BoolFlag{
				Name:  flagBuildExcludeSourceInfo,
				Usage: "exclude SourceCodeInfo (comments and locations) from the output descriptor set",
			},
			&cli.StringSliceFlag{
				Name:    flagBuildPath,
				Aliases: []string{"p"},
				Usage:   "limit build targets to a module-relative file or directory path (repeatable)",
			},
			&cli.StringSliceFlag{
				Name:  flagBuildPackage,
				Usage: "limit build targets to an exact protobuf package name (repeatable)",
			},
		},
	}
}

// Action implements Handler.
func (b Build) Action(ctx *cli.Context) error {
	if ctx.NArg() != 0 {
		return fmt.Errorf("build accepts flags only; use --dir to select a module directory or --path to filter files")
	}

	dir, err := optionalNonEmptyFlag(ctx, flagBuildDir)
	if err != nil {
		return err
	}
	output, err := optionalNonEmptyFlag(ctx, flagBuildOutput)
	if err != nil {
		return err
	}
	rawFormat, err := optionalNonEmptyFlag(ctx, flagBuildOutputFormat)
	if err != nil {
		return err
	}
	rawCompression, err := optionalNonEmptyFlag(ctx, flagBuildCompression)
	if err != nil {
		return err
	}

	format, err := build.ParseFormat(rawFormat)
	if err != nil {
		return fmt.Errorf("ParseFormat: %w", err)
	}
	compression, err := build.ParseCompression(rawCompression)
	if err != nil {
		return fmt.Errorf("ParseCompression: %w", err)
	}

	workDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("Getwd: %w", err)
	}
	cache, err := moduleCache(ctx)
	if err != nil {
		return fmt.Errorf("moduleCache: %w", err)
	}

	return build.Run(ctx.Context, getLogger(ctx), cache, build.Request{
		WorkDir:           workDir,
		Dir:               dir,
		Frozen:            flags.IsFrozen(ctx),
		Paths:             ctx.StringSlice(flagBuildPath),
		Packages:          ctx.StringSlice(flagBuildPackage),
		ExcludeImports:    ctx.Bool(flagBuildExcludeImports),
		ExcludeSourceInfo: ctx.Bool(flagBuildExcludeSourceInfo),
		Output:            output,
		Format:            format,
		Compression:       compression,
	}, outputWriter(ctx))
}

func optionalNonEmptyFlag(ctx *cli.Context, name string) (string, error) {
	if !ctx.IsSet(name) {
		return "", nil
	}
	value := ctx.String(name)
	if value == "" {
		return "", fmt.Errorf("--%s must not be empty", name)
	}
	return value, nil
}
