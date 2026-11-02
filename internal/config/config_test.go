package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"KATALOG_ADMIN_PIN": "123456", "KATALOG_API_TOKEN": "0123456789abcdef0123456789abcdef"}), true)
	require.NoError(t, err)
	assert.Equal(t, ":8080", c.Addr)
	assert.Equal(t, "/var/lib/katalog", c.DataDir)
	assert.EqualValues(t, 1<<20, c.MaxPosterBytes)
	assert.Equal(t, 1200, c.MaxPosterPx)
	assert.Equal(t, 480, c.MaxPreviewPx)
}

func TestLoadRequiresSecrets(t *testing.T) {
	_, err := Load(env(nil), true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "KATALOG_ADMIN_PIN")
	assert.Contains(t, err.Error(), "KATALOG_API_TOKEN")

	_, err = Load(env(map[string]string{"KATALOG_ADMIN_PIN": "1", "KATALOG_API_TOKEN": "short"}), true)
	assert.ErrorContains(t, err, "at least 32 characters")

	_, err = Load(env(nil), false)
	assert.NoError(t, err, "the backup and seed commands do not require secrets")
}

func TestLoadRejectsBadNumbers(t *testing.T) {
	_, err := Load(env(map[string]string{"KATALOG_MAX_POSTER_PX": "-5"}), false)
	assert.ErrorContains(t, err, "KATALOG_MAX_POSTER_PX")
}

func TestEnsureDirsCreatesLayout(t *testing.T) {
	c, err := Load(env(map[string]string{"KATALOG_DATA_DIR": t.TempDir() + "/data"}), false)
	require.NoError(t, err)
	require.NoError(t, c.EnsureDirs())
	assert.DirExists(t, c.MediaDir())
	assert.DirExists(t, c.IncomingDir())
	assert.DirExists(t, c.MediaTmpDir())
}
