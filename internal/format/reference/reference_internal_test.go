package reference

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPin pins a fake buf whose checksum nothing matches.
func testPin(url string) BufPin {
	return BufPin{
		Version:     "0.0.0-test",
		DownloadURL: url,
		Assets: map[string]Asset{
			runtime.GOOS + "/" + runtime.GOARCH: {Name: "buf-test", SHA256: "0000"},
		},
	}
}

// useCacheDir points os.UserCacheDir at a temporary directory and returns it.
func useCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LocalAppData", dir)
	cache, err := os.UserCacheDir()
	require.NoError(t, err)
	return cache
}

func TestEnsureBufNamesTheCorruptCachedBinary(t *testing.T) {
	cache := useCacheDir(t)
	pin := testPin("http://127.0.0.1:0/")
	path := filepath.Join(cache, "easyp", "test", "buf", pin.Version, "buf-test")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("corrupt"), 0o755))

	_, err := ensureBuf(t.Context(), pin)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "verify: "+path+": checksum mismatch")
}

func TestEnsureBufNamesTheDownloadURL(t *testing.T) {
	useCacheDir(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not buf"))
	}))
	t.Cleanup(server.Close)
	pin := testPin(server.URL + "/")

	_, err := ensureBuf(t.Context(), pin)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "download: "+server.URL+"/buf-test: verify: checksum mismatch")
}
