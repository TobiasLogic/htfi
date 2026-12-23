package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type profile struct {
	Token   string `json:"token"`
	Login   string `json:"login"`
	SavedAt int64  `json:"saved_at"`
}

type credFile struct {
	Profiles map[string]profile `json:"profiles"`
}

// credStore keeps a missing config dir as an error for later, so commands that never touch saved tokens (version, or anything run with HTFI_TOKEN) still work.
type credStore struct {
	path string
	err  error
}

func openCredStore() (*credStore, error) {
	dir := os.Getenv("HTFI_CONFIG_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return &credStore{err: fmt.Errorf("no place to keep the saved token: %w. Set HTFI_TOKEN or HTFI_CONFIG_DIR", err)}, nil
		}
		dir = filepath.Join(base, "htfi")
	}
	return &credStore{path: filepath.Join(dir, "credentials.json")}, nil
}

func (c *credStore) load() (*credFile, error) {
	if c.err != nil {
		return nil, c.err
	}
	f := &credFile{Profiles: map[string]profile{}}
	b, err := os.ReadFile(c.path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, f); err != nil {
		return nil, errors.New(c.path + " is damaged. Delete it and run htfi login again")
	}
	if f.Profiles == nil {
		f.Profiles = map[string]profile{}
	}
	return f, nil
}

func (c *credStore) save(f *credFile) error {
	if c.err != nil {
		return c.err
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".credentials-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), c.path)
}

func (c *credStore) get(api string) (profile, bool, error) {
	f, err := c.load()
	if err != nil {
		return profile{}, false, err
	}
	p, ok := f.Profiles[api]
	return p, ok && p.Token != "", nil
}

func (c *credStore) put(api, token, login string) error {
	f, err := c.load()
	if err != nil {
		return err
	}
	f.Profiles[api] = profile{Token: token, Login: login, SavedAt: time.Now().Unix()}
	return c.save(f)
}

func (c *credStore) remove(api string) error {
	f, err := c.load()
	if err != nil {
		return err
	}
	delete(f.Profiles, api)
	if len(f.Profiles) == 0 {
		err := os.Remove(c.path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return c.save(f)
}
