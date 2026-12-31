package link

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/lotekrelay/matrix/state"
)

// File returns the file that keeps the client's own settings on this computer: how it looks and what it remembers. The server keeps
// none of that, and its settings folder holds the server's own files, so the client's file has a folder of its own beside it.
func File() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("This computer names no folder for settings, so the client cannot keep its own: %w", err)
	}
	return filepath.Join(dir, "icebath-terminal", "client.json"), nil
}

// file keeps named values in one JSON file.
type file struct {
	path   string
	values *state.Store[map[string]json.RawMessage]

	mu  sync.Mutex // Held while the file is written.
	err error      // Why the file cannot be read or written, nil while it can.
}

// openFile reads the file at path. A file that cannot be read leaves every value at its default and is never written over.
func openFile(path string) *file {
	f := &file{path: path, values: state.NewStore(map[string]json.RawMessage{})}
	data, err := os.ReadFile(path)
	if err == nil {
		values := map[string]json.RawMessage{}
		if err = json.Unmarshal(data, &values); err == nil {
			f.values.Set(values)
		}
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		f.err = err
	}
	return f
}

// set keeps value under name.
func (f *file) set(name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	next := f.values.Update(func(values map[string]json.RawMessage) map[string]json.RawMessage {
		values = maps.Clone(values)
		values[name] = raw
		return values
	})
	if f.err != nil {
		return f.err
	}
	return write(f.path, next)
}

// write replaces the file at path in one step, so a client that stops midway leaves the file whole.
func write(path string, values map[string]json.RawMessage) error {
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".client-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(append(data, '\n'))
	if err := errors.Join(err, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

// Keep is a hook that binds a value the client remembers on this computer under name, such as "chat.history". It starts at initial.
// Clients that run at the same time each write what they last kept.
func Keep[T any](c *state.Ctx, name string, initial T) state.Binding[T] {
	l := state.Use(c, Current)
	raw := string(state.Use(c, state.Select(l.kept.values, func(values map[string]json.RawMessage) string { return string(values[name]) })))
	value := state.UseMemo(c, func() T {
		kept := initial
		if raw != "" && json.Unmarshal([]byte(raw), &kept) != nil {
			return initial
		}
		return kept
	}, state.On(raw))
	return state.Bind(value, func(next T) {
		if err := l.kept.set(name, next); err != nil {
			l.Tell(Notice{ID: "client-file", Tone: Broke, Title: "The client could not save its own settings",
				Body: l.kept.path + ": " + err.Error()})
		}
	})
}
