package plugin

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/pluginpb"

	"github.com/easyp-tech/easyp/internal/logger"
)

type stubConsole struct {
	dir     string
	command string
	args    []string
	stdin   []byte
	stdout  string
	err     error
}

func (s *stubConsole) RunCmd(context.Context, string, string, ...string) (string, error) {
	return "", errors.New("unexpected RunCmd call")
}

func (s *stubConsole) RunCmdWithStdin(_ context.Context, dir string, stdin io.Reader, command string, args ...string) (string, error) {
	raw, err := io.ReadAll(stdin)
	if err != nil {
		return "", err
	}
	s.dir, s.command, s.args, s.stdin = dir, command, append([]string(nil), args...), raw
	return s.stdout, s.err
}

func TestCommandPluginExecutor(t *testing.T) {
	t.Parallel()

	encodedResp, err := proto.Marshal(&pluginpb.CodeGeneratorResponse{
		File: []*pluginpb.CodeGeneratorResponse_File{{
			Name:    proto.String("out.go"),
			Content: proto.String("package out\n"),
		}},
	})
	require.NoError(t, err)

	t.Run("explicit_command_and_workdir", func(t *testing.T) {
		t.Parallel()
		c := &stubConsole{stdout: string(encodedResp)}
		exec := NewCommandPluginExecutor(c, logger.NewNop())
		assert.Equal(t, "CommandPluginExecutor", exec.GetName())

		resp, err := exec.Execute(t.Context(), Info{
			Command: []string{"go", "run", "./tools/gen"},
			WorkDir: "/tmp/work",
			Options: map[string][]string{"paths": {"source_relative"}},
		}, &pluginpb.CodeGeneratorRequest{FileToGenerate: []string{"api.proto"}})

		require.NoError(t, err)
		require.Len(t, resp.GetFile(), 1)
		assert.Equal(t, "out.go", resp.GetFile()[0].GetName())
		assert.Equal(t, "/tmp/work", c.dir)
		assert.Equal(t, "go", c.command)
		assert.Equal(t, []string{"run", "./tools/gen"}, c.args)

		var gotReq pluginpb.CodeGeneratorRequest
		require.NoError(t, proto.Unmarshal(c.stdin, &gotReq))
		assert.Equal(t, "paths=source_relative", gotReq.GetParameter())
		assert.Equal(t, []string{"api.proto"}, gotReq.GetFileToGenerate())
	})

	t.Run("fallback_to_source_and_default_workdir", func(t *testing.T) {
		t.Parallel()
		c := &stubConsole{stdout: string(encodedResp)}
		exec := NewCommandPluginExecutor(c, logger.NewNop())

		_, err := exec.Execute(t.Context(), Info{Source: "protoc-gen-custom --flag"}, &pluginpb.CodeGeneratorRequest{})
		require.NoError(t, err)
		assert.Equal(t, ".", c.dir)
		assert.Equal(t, "protoc-gen-custom", c.command)
		assert.Equal(t, []string{"--flag"}, c.args)
	})

	t.Run("empty_command_rejected", func(t *testing.T) {
		t.Parallel()
		exec := NewCommandPluginExecutor(&stubConsole{}, logger.NewNop())
		_, err := exec.Execute(t.Context(), Info{}, &pluginpb.CodeGeneratorRequest{})
		require.ErrorContains(t, err, "empty command")
	})

	t.Run("console_error_propagated", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("exit status 2")
		exec := NewCommandPluginExecutor(&stubConsole{err: sentinel}, logger.NewNop())
		_, err := exec.Execute(t.Context(), Info{Command: []string{"bad-cmd"}}, &pluginpb.CodeGeneratorRequest{})
		require.ErrorIs(t, err, sentinel)
	})

	t.Run("invalid_protobuf_response_rejected", func(t *testing.T) {
		t.Parallel()
		exec := NewCommandPluginExecutor(&stubConsole{stdout: "\xff\xff\xff"}, logger.NewNop())
		_, err := exec.Execute(t.Context(), Info{Command: []string{"broken-plugin"}}, &pluginpb.CodeGeneratorRequest{})
		require.ErrorContains(t, err, "proto.Unmarshal")
	})
}
