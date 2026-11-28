package settings

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"videosat/internal/config"
)

type memStore map[string]string

func (m memStore) Setting(_ context.Context, k string) (string, bool, error) {
	v, ok := m[k]
	return v, ok, nil
}
func (m memStore) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }
func (m memStore) DeleteSetting(_ context.Context, k string) error { delete(m, k); return nil }

func newManager(t *testing.T, st memStore) (*Manager, *config.Config) {
	t.Helper()
	base, err := config.Load(func(string) string { return "" }, false)
	require.NoError(t, err)
	running := *base
	require.NoError(t, config.Overlay(&running, st.Setting0))
	applied := &config.Config{}
	return New(st, *base, running, func(c *config.Config) { *applied = *c }, nil), applied
}

func (m memStore) Setting0(k string) (string, bool, error) { v, ok := m[k]; return v, ok, nil }

func TestSaveStoresOnlyWhatDiffersFromTheDefault(t *testing.T) {
	st := memStore{}
	m, _ := newManager(t, st)
	ctx := context.Background()
	require.NoError(t, m.Save(ctx, map[string]string{"max_poster_px": "1500", "max_preview_px": "480"}))
	assert.Equal(t, "1500", st["max_poster_px"])
	_, has := st["max_preview_px"]
	assert.False(t, has, "480 is the default, nothing to store")

	require.NoError(t, m.Save(ctx, map[string]string{"max_poster_px": "1200"}))
	_, has = st["max_poster_px"]
	assert.False(t, has, "back to the default forgets the saved value")
}

func TestSaveRejectsEverythingWhenOneValueIsWrong(t *testing.T) {
	st := memStore{}
	m, _ := newManager(t, st)
	err := m.Save(context.Background(), map[string]string{"max_poster_px": "1500", "addr": "nonsense", "nope": "1", "max_preview_px": "x"})
	var e Errors
	require.ErrorAs(t, err, &e)
	assert.Contains(t, e, "addr")
	assert.Contains(t, e, "nope")
	assert.Contains(t, e, "max_preview_px")
	assert.Empty(t, st, "all or nothing")
}

func TestPendingUntilRestartOrReload(t *testing.T) {
	st := memStore{}
	m, applied := newManager(t, st)
	ctx := context.Background()
	require.NoError(t, m.Save(ctx, map[string]string{"max_poster_px": "1500", "login_max_failures": "9", "video_max_gb": "400"}))

	pend, err := m.Pending(ctx)
	require.NoError(t, err)
	keys := map[string]bool{}
	for _, it := range pend {
		keys[it.Key] = true
	}
	assert.Equal(t, map[string]bool{"max_poster_px": true, "login_max_failures": true, "video_max_gb": true}, keys)

	require.NoError(t, m.Reload(ctx))
	assert.Equal(t, 9, applied.LoginMaxFailures, "hot settings are applied")
	assert.EqualValues(t, 400<<30, applied.VideoMaxBytes)
	pend, _ = m.Pending(ctx)
	require.Len(t, pend, 1, "only the one that needs a restart is left")
	assert.Equal(t, "max_poster_px", pend[0].Key)
}

func TestListShowsDefaultsAndSavedValues(t *testing.T) {
	m, _ := newManager(t, memStore{"max_poster_bytes": "2"})
	items, err := m.List(context.Background())
	require.NoError(t, err)
	var got *Item
	for i := range items {
		if items[i].Key == "max_poster_bytes" {
			got = &items[i]
		}
	}
	require.NotNil(t, got)
	assert.Equal(t, "2", got.Value)
	assert.Equal(t, "1", got.Default)
	assert.True(t, got.Saved)
	assert.False(t, got.Pending, "the running config already has it")
}
