// Package config reads and writes sources.yaml, the file that names every source fons can use.
//
// The file holds locations and references to secrets, never the secrets themselves:
// a value written as ${VAR} is read from the environment each time a command runs.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Version is the sources.yaml format version this build reads and writes.
const Version = 1

// Kinds fons knows how to connect to.
const (
	KindFiles    = "files"
	KindPostgres = "postgres"
	KindMySQL    = "mysql"
	KindSQLite   = "sqlite"
	KindDuckDB   = "duckdb"

	// Remote kinds run each query inside the source, in its own SQL dialect.
	KindRedshift  = "redshift"
	KindTrino     = "trino"     // Trino, and Hive or Iceberg tables through its catalogs
	KindPresto    = "presto"    // PrestoDB, and Hive tables through its catalogs
	KindSnowflake = "snowflake" // Snowflake, through the fons-snowflake plugin
	KindSpark     = "spark"     // Spark (and Hive tables in its catalog), through Spark Connect
)

// Kinds lists every supported kind, for help text and validation.
var Kinds = []string{KindFiles, KindPostgres, KindMySQL, KindSQLite, KindDuckDB, KindRedshift, KindTrino, KindPresto, KindSnowflake, KindSpark}

// IsRemote reports whether queries for this kind run inside the source rather than in fons.
func IsRemote(kind string) bool {
	return kind == KindRedshift || kind == KindTrino || kind == KindPresto || kind == KindSnowflake || kind == KindSpark
}

// Source is one named entry in sources.yaml.
type Source struct {
	Kind string `yaml:"kind"`
	URL  string `yaml:"url"`
}

// File is the whole sources.yaml document.
type File struct {
	Version int               `yaml:"version"`
	Sources map[string]Source `yaml:"sources"`
}

// Scope says which sources.yaml a source came from.
type Scope string

const (
	Global  Scope = "global"
	Project Scope = "project"
)

// Entry is a source with its name and the file it was read from.
type Entry struct {
	Name  string
	Scope Scope
	Source
}

// GlobalPath is ~/.config/fons/sources.yaml, or $FONS_HOME/sources.yaml when set.
func GlobalPath() (string, error) {
	if home := os.Getenv("FONS_HOME"); home != "" {
		return filepath.Join(home, "sources.yaml"), nil
	}
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot find the home directory: %w", err)
		}
		dir = filepath.Join(h, ".config")
	}
	return filepath.Join(dir, "fons", "sources.yaml"), nil
}

// ProjectPath is .fons/sources.yaml in the working directory.
func ProjectPath() string { return filepath.Join(".fons", "sources.yaml") }

// Read loads one sources.yaml. A missing file is an empty one.
func Read(path string) (*File, error) {
	f := &File{Version: Version, Sources: map[string]Source{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(b, f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if f.Version != Version {
		return nil, fmt.Errorf("%s: version %d is not supported (this fons reads version %d)", path, f.Version, Version)
	}
	if f.Sources == nil {
		f.Sources = map[string]Source{}
	}
	for name, s := range f.Sources {
		if err := ValidateName(name); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		// An unknown kind is not an error here: a newer tool may have added it. It is
		// reported when that source is used, so the other sources keep working.
		if s.Kind == "" {
			return nil, fmt.Errorf("%s: source %q has no kind", path, name)
		}
	}
	return f, nil
}

// Write saves a sources.yaml, creating its directory. The file is private to the user.
func Write(path string, f *File) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f.Version = Version
	b, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LoadAll merges the global and the project file. A project source wins over a global one of the same name.
func LoadAll() ([]Entry, error) {
	gp, err := GlobalPath()
	if err != nil {
		return nil, err
	}
	g, err := Read(gp)
	if err != nil {
		return nil, err
	}
	p, err := Read(ProjectPath())
	if err != nil {
		return nil, err
	}
	byName := map[string]Entry{}
	for n, s := range g.Sources {
		byName[n] = Entry{Name: n, Scope: Global, Source: s}
	}
	for n, s := range p.Sources {
		byName[n] = Entry{Name: n, Scope: Project, Source: s}
	}
	out := make([]Entry, 0, len(byName))
	for _, e := range byName {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Find returns the named source from the merged files.
func Find(name string) (Entry, error) {
	all, err := LoadAll()
	if err != nil {
		return Entry{}, err
	}
	for _, e := range all {
		if e.Name == name {
			return e, nil
		}
	}
	return Entry{}, fmt.Errorf("no source named %q (see `fons ls`)", name)
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

// reserved names would shadow DuckDB's own catalogs.
var reserved = map[string]bool{"main": true, "memory": true, "system": true, "temp": true, "information_schema": true, "pg_catalog": true}

// ValidateName accepts lower-case SQL identifiers, so a source name can be used unquoted in a query.
func ValidateName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("source name %q must start with a letter and use only a-z, 0-9 and _", name)
	}
	if reserved[name] {
		return fmt.Errorf("source name %q is reserved by DuckDB", name)
	}
	return nil
}

// KnownKind reports whether this build can use a kind.
func KnownKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// DetectKind guesses the kind from a location. It never connects.
func DetectKind(loc string) (string, error) {
	l := strings.ToLower(loc)
	switch {
	case strings.HasPrefix(l, "postgres://"), strings.HasPrefix(l, "postgresql://"):
		return KindPostgres, nil
	case strings.HasPrefix(l, "mysql://"):
		return KindMySQL, nil
	case strings.HasPrefix(l, "redshift://"):
		return KindRedshift, nil
	case strings.HasPrefix(l, "trino://"), strings.HasPrefix(l, "trino+http://"):
		return KindTrino, nil
	case strings.HasPrefix(l, "presto://"), strings.HasPrefix(l, "presto+http://"):
		return KindPresto, nil
	case strings.HasPrefix(l, "snowflake://"):
		return KindSnowflake, nil
	case strings.HasPrefix(l, "spark://"), strings.HasPrefix(l, "sc://"):
		return KindSpark, nil
	case strings.HasPrefix(l, "sqlite:"):
		return KindSQLite, nil
	case strings.HasSuffix(l, ".sqlite"), strings.HasSuffix(l, ".sqlite3"), strings.HasSuffix(l, ".db"):
		return KindSQLite, nil
	case strings.HasSuffix(l, ".duckdb"):
		return KindDuckDB, nil
	}
	if _, err := FileReader(loc); err == nil {
		return KindFiles, nil
	}
	return "", fmt.Errorf("cannot tell what %q is; pass --kind (%s)", loc, strings.Join(Kinds, ", "))
}

// FileReader picks the DuckDB table function for a file location, from its extension.
// A location ending in / is a folder of Parquet files.
func FileReader(loc string) (string, error) {
	l := strings.ToLower(loc)
	l = strings.TrimSuffix(l, ".gz")
	l = strings.TrimSuffix(l, ".zst")
	switch {
	case strings.HasSuffix(l, "/"):
		return "read_parquet", nil
	case strings.HasSuffix(l, ".parquet"):
		return "read_parquet", nil
	case strings.HasSuffix(l, ".csv"), strings.HasSuffix(l, ".tsv"), strings.HasSuffix(l, ".txt"):
		return "read_csv", nil
	case strings.HasSuffix(l, ".json"), strings.HasSuffix(l, ".jsonl"), strings.HasSuffix(l, ".ndjson"):
		return "read_json", nil
	case strings.HasSuffix(l, ".xlsx"):
		return "read_xlsx", nil
	}
	return "", fmt.Errorf("no reader for %q: use .csv, .tsv, .json, .jsonl, .parquet, .xlsx, or a folder ending in /", loc)
}

var envRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Expand replaces ${VAR} with the environment value. An unset variable is an error, not an empty string.
func Expand(s string) (string, error) {
	var missing []string
	out := envRe.ReplaceAllStringFunc(s, func(m string) string {
		name := envRe.FindStringSubmatch(m)[1]
		v, ok := os.LookupEnv(name)
		if !ok {
			missing = append(missing, name)
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("environment variable %s is not set", strings.Join(missing, ", "))
	}
	return out, nil
}

// CheckNoInlineSecret refuses a URL that carries a literal password, so none is ever written to sources.yaml.
func CheckNoInlineSecret(loc string) error {
	u, err := url.Parse(loc)
	if err != nil || u.User == nil {
		return checkQuerySecret(u)
	}
	if pw, ok := u.User.Password(); ok && !envRe.MatchString(pw) {
		return errors.New("the URL contains a password; write it as ${VAR} (for example postgres://app:${SHOP_PG_PASSWORD}@host/db) so it stays out of sources.yaml")
	}
	return checkQuerySecret(u)
}

func checkQuerySecret(u *url.URL) error {
	if u == nil {
		return nil
	}
	for k, vs := range u.Query() {
		lk := strings.ToLower(k)
		if lk == "password" || lk == "passwd" || lk == "token" || lk == "secret" {
			for _, v := range vs {
				if !envRe.MatchString(v) {
					return fmt.Errorf("the URL parameter %q holds a secret; write it as ${VAR}", k)
				}
			}
		}
	}
	return nil
}

// SecretValues returns the environment values a location refers to, so error messages can hide them.
func SecretValues(s string) []string {
	var out []string
	for _, m := range envRe.FindAllStringSubmatch(s, -1) {
		if v, ok := os.LookupEnv(m[1]); ok && len(v) >= 3 {
			out = append(out, v)
		}
	}
	return out
}
