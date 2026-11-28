package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"VIDEOSAT_ADMIN_PIN": "123456", "VIDEOSAT_API_TOKEN": "0123456789abcdef0123456789abcdef"}), true)
	require.NoError(t, err)
	assert.Equal(t, ":8080", c.Addr)
	assert.Equal(t, "/var/lib/videosat", c.DataDir)
	assert.EqualValues(t, 1<<20, c.MaxPosterBytes)
	assert.Equal(t, 1200, c.MaxPosterPx)
	assert.Equal(t, 480, c.MaxPreviewPx)
}

func TestSecretsAreOptionalButAShortTokenIsRefused(t *testing.T) {
	_, err := Load(env(nil), true)
	assert.NoError(t, err, "without them the first visit of the administration sets the PIN")

	_, err = Load(env(map[string]string{"VIDEOSAT_ADMIN_PIN": "1", "VIDEOSAT_API_TOKEN": "short"}), true)
	assert.ErrorContains(t, err, "at least 32 characters")
}

func TestStoredSettingsOverrideTheEnvironment(t *testing.T) {
	c, err := Load(env(map[string]string{"VIDEOSAT_ADDR": ":9000"}), false)
	require.NoError(t, err)
	saved := map[string]string{"addr": "127.0.0.1:8081", "max_poster_px": "1500", "max_poster_bytes": "2.5", "session_days": "7", "import": "false"}
	require.NoError(t, Overlay(c, func(k string) (string, bool, error) { v, ok := saved[k]; return v, ok, nil }))
	assert.Equal(t, "127.0.0.1:8081", c.Addr)
	assert.Equal(t, 1500, c.MaxPosterPx)
	assert.EqualValues(t, 5<<19, c.MaxPosterBytes)
	assert.Equal(t, 7*24*60*60, int(c.SessionTTL.Seconds()))
	assert.False(t, c.ImportEnabled)

	bad := map[string]string{"addr": "nonsense", "max_poster_px": "5"}
	err = Overlay(c, func(k string) (string, bool, error) { v, ok := bad[k]; return v, ok, nil })
	assert.Error(t, err, "a wrong saved value is reported")
	assert.Equal(t, 1500, c.MaxPosterPx, "and skipped")
}

func TestLoadRejectsBadNumbers(t *testing.T) {
	_, err := Load(env(map[string]string{"VIDEOSAT_MAX_POSTER_PX": "-5"}), false)
	assert.ErrorContains(t, err, "VIDEOSAT_MAX_POSTER_PX")
}

func TestEnsureDirsCreatesLayout(t *testing.T) {
	c, err := Load(env(map[string]string{"VIDEOSAT_DATA_DIR": t.TempDir() + "/data"}), false)
	require.NoError(t, err)
	require.NoError(t, c.EnsureDirs())
	assert.DirExists(t, c.MediaDir())
	assert.DirExists(t, c.IncomingDir())
	assert.DirExists(t, c.MediaTmpDir())
}
