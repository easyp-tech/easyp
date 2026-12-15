package reference_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/easyp-tech/easyp/internal/format/reference"
)

func TestPinCoversReleasePlatforms(t *testing.T) {
	t.Parallel()

	pin := reference.Load()

	assert.Equal(t, "1.75.0", pin.Buf.Version)
	assert.Equal(t, "56248e843b5056e34c2665ee98515013b5165b45", pin.Protocompile.Commit)
	for _, platform := range []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"} {
		asset, ok := pin.Buf.Assets[platform]
		if assert.True(t, ok, platform) {
			assert.Len(t, asset.SHA256, 64, platform)
			assert.NotEmpty(t, asset.Name, platform)
		}
	}
}

func TestBufReturnsPinnedVersion(t *testing.T) {
	t.Parallel()

	bin := reference.Buf(t)

	out, err := exec.CommandContext(t.Context(), bin, "--version").Output()
	require.NoError(t, err)
	assert.Equal(t, reference.Load().Buf.Version, strings.TrimSpace(string(out)))
}
