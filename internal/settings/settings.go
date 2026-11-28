// Package settings is the configuration that the administration and the API edit: the registry of config.Fields
// with the values saved in the database over the defaults (the environment). The secrets (PIN, token, TMDB key) are not here.
package settings

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"videosat/internal/config"
)

// Store is the part of the database the settings need.
type Store interface {
	Setting(ctx context.Context, key string) (string, bool, error)
	SetSetting(ctx context.Context, key, value string) error
	DeleteSetting(ctx context.Context, key string) error
}

// Errors are the invalid values of a save, by key.
type Errors map[string]string

func (e Errors) Error() string {
	keys := make([]string, 0, len(e))
	for k := range e {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + e[k]
	}
	return strings.Join(parts, "; ")
}

// Item is one setting with its values.
type Item struct {
	Key, Group, Sub, Label, Hint, Kind, Unit string
	Hot                                      bool   // can be applied without a restart
	Value                                    string // the saved value, or the default
	Default                                  string // from the environment or the built-in one
	Saved                                    bool   // differs from the default and is stored in the database
	Running                                  string // what the running server uses
	Pending                                  bool   // saved but not in use yet (needs a restart, or a reload for the hot ones)
}

// Manager reads and saves the settings and applies them.
type Manager struct {
	Store Store
	// Apply puts the hot settings of the configuration into use (the downloader, the login limits…).
	Apply func(*config.Config)
	// RestartFn restarts the server (nil: not possible).
	RestartFn func()

	base config.Config // the defaults: the environment before the saved values

	mu      sync.Mutex
	running map[string]string
}

// New remembers the defaults (base) and what the server runs with (running: the base with the saved values applied).
func New(st Store, base, running config.Config, apply func(*config.Config), restart func()) *Manager {
	m := &Manager{Store: st, Apply: apply, RestartFn: restart, base: base, running: map[string]string{}}
	for _, f := range config.Fields() {
		m.running[f.Key] = f.Get(&running)
	}
	return m
}

// CanRestart reports whether the server can restart itself.
func (m *Manager) CanRestart() bool { return m.RestartFn != nil }

// Restart restarts the server (after the response has been sent).
func (m *Manager) Restart() {
	if m.RestartFn != nil {
		m.RestartFn()
	}
}

// List returns every setting in the order of the administration.
func (m *Manager) List(ctx context.Context) ([]Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Item
	for _, f := range config.Fields() {
		it := Item{Key: f.Key, Group: f.Group, Sub: f.Sub, Unit: f.Unit, Label: f.Label, Hint: f.Hint, Kind: f.Kind, Hot: f.Hot, Default: f.Get(&m.base), Running: m.running[f.Key]}
		it.Value = it.Default
		v, ok, err := m.Store.Setting(ctx, f.Key)
		if err != nil {
			return nil, err
		}
		if ok {
			// normalised through the field, so that "1.0" and "1" are the same
			scratch := m.base
			if f.Set(&scratch, v) == nil {
				it.Value, it.Saved = f.Get(&scratch), true
			}
		}
		it.Pending = it.Value != it.Running
		out = append(out, it)
	}
	return out, nil
}

// Pending lists the settings that are saved but not in use yet.
func (m *Manager) Pending(ctx context.Context) ([]Item, error) {
	all, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []Item
	for _, it := range all {
		if it.Pending {
			out = append(out, it)
		}
	}
	return out, nil
}

// Save validates every given value first and stores them only when all are valid (a value equal to the default is forgotten,
// so the default applies again). It does not apply anything: see Reload.
func (m *Manager) Save(ctx context.Context, values map[string]string) error {
	fields := map[string]config.Field{}
	for _, f := range config.Fields() {
		fields[f.Key] = f
	}
	errs := Errors{}
	canon := map[string]string{}
	for k, v := range values {
		f, ok := fields[k]
		if !ok {
			errs[k] = "neznámé nastavení"
			continue
		}
		scratch := m.base
		if err := f.Set(&scratch, v); err != nil {
			errs[k] = err.Error()
			continue
		}
		canon[k] = f.Get(&scratch)
	}
	if len(errs) > 0 {
		return errs
	}
	for k, v := range canon {
		var err error
		if v == fields[k].Get(&m.base) {
			err = m.Store.DeleteSetting(ctx, k)
		} else {
			err = m.Store.SetSetting(ctx, k, v)
		}
		if err != nil {
			return fmt.Errorf("saving %s: %w", k, err)
		}
	}
	return nil
}

// Check validates one value the way Save does and returns the reason it is refused (nil: it is fine).
func (m *Manager) Check(key, value string) error {
	for _, f := range config.Fields() {
		if f.Key == key {
			scratch := m.base
			return f.Set(&scratch, strings.TrimSpace(value))
		}
	}
	return fmt.Errorf("neznámé nastavení")
}

// Reload reads the saved values again and puts the hot ones into use. The other ones wait for a restart.
func (m *Manager) Reload(ctx context.Context) error {
	next := m.base
	if err := config.Overlay(&next, func(k string) (string, bool, error) { return m.Store.Setting(ctx, k) }); err != nil {
		return err
	}
	if m.Apply != nil {
		m.Apply(&next)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range config.Fields() {
		if f.Hot {
			m.running[f.Key] = f.Get(&next)
		}
	}
	return nil
}
