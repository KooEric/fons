package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// A project's .fons/sources.yaml sits in a repository that anyone with commit access (or
// an agent) can change. If it could expand ${VAR}, a pull could point a source at any host
// and fons would send that host the secret. So a project source may use ${VAR} only once
// the person has looked at that exact file and run `fons trust`; any later change to the
// file needs trusting again. A project source with the same name and URL as a global one
// needs no trust: it sends the secret nowhere new.

// trustFile is $FONS_HOME/trusted.yaml (next to the global sources.yaml).
type trustFile struct {
	Version  int               `yaml:"version"`
	Projects map[string]string `yaml:"projects"` // absolute path of a project sources.yaml -> its SHA-256
}

// TrustPath is where trusted project files are recorded.
func TrustPath() (string, error) {
	gp, err := GlobalPath()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(gp), "trusted.yaml"), nil
}

func readTrust() (*trustFile, string, error) {
	path, err := TrustPath()
	if err != nil {
		return nil, "", err
	}
	t := &trustFile{Version: 1, Projects: map[string]string{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return t, path, nil
	}
	if err != nil {
		return nil, "", err
	}
	if err := yaml.Unmarshal(b, t); err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	if t.Projects == nil {
		t.Projects = map[string]string{}
	}
	return t, path, nil
}

func fileHash(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// IsTrusted reports whether this project sources.yaml, as it is now, was trusted.
func IsTrusted(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	t, _, err := readTrust()
	if err != nil {
		return false
	}
	want, ok := t.Projects[abs]
	if !ok {
		return false
	}
	got, err := fileHash(abs)
	return err == nil && got == want
}

// Trust records the current content of a project sources.yaml as trusted.
func Trust(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	h, err := fileHash(abs)
	if err != nil {
		return err
	}
	t, tp, err := readTrust()
	if err != nil {
		return err
	}
	t.Projects[abs] = h
	return writeTrust(tp, t)
}

// Untrust forgets a project sources.yaml.
func Untrust(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	t, tp, err := readTrust()
	if err != nil {
		return err
	}
	delete(t.Projects, abs)
	return writeTrust(tp, t)
}

func writeTrust(path string, t *trustFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := yaml.Marshal(t)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// UsesEnv reports whether a location refers to any ${VAR}.
func UsesEnv(loc string) bool { return envRe.MatchString(loc) }

// ExpandEntry expands a source's URL, refusing ${VAR} in a project source that was not trusted.
func ExpandEntry(e Entry) (string, error) {
	if e.Untrusted && UsesEnv(e.URL) {
		return "", fmt.Errorf("%s uses ${VAR} in %s, which is not trusted: a repository file could send that secret to any host. "+
			"Read the file, then run `fons trust` in that folder (again after every change)", e.Name, ProjectPath())
	}
	return Expand(e.URL)
}

// Host names where a location points, for showing the person what a trust decision sends where.
func Host(loc string) string {
	u, err := url.Parse(envRe.ReplaceAllString(loc, "x"))
	if err != nil || u.Host == "" {
		return loc
	}
	return u.Scheme + "://" + u.Host
}
