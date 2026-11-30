// Package skillsrc lists, shows and searches the skills an agent loads through the
// tagent MCP tools and `tagent skill`. Sources, first match wins: project
// (.tasks/skills, then .tasks/library/skills), user (~/.config/tagent/skills),
// built-in (the tagent skill) and catalog (public skills, fetched on demand).
package skillsrc

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"tagent/internal/library"
	"tagent/internal/skill"
)

const (
	SourceProject = "project"
	SourceUser    = "user"
	SourceBuiltin = "builtin"
	SourceCatalog = "catalog"
)

// Entry is one skill a source offers. Path is the skill directory of a local
// skill. Cached is set for a catalog entry whose text is already on disk.
type Entry struct {
	Name        string
	Description string
	Source      string
	Path        string
	Cached      bool
}

// Env locates the sources. Default fills it for this process; tests set the fields.
type Env struct {
	Root        string // project root (tasks.MainRoot of the working directory)
	Home        string // user home: ~/.config/tagent/skills and the catalog cache
	Bin         string // the tagent binary, rendered into the built-in skill
	CatalogBase string // raw file host of the catalog, https://raw.githubusercontent.com
	CacheDir    string // catalog cache, ~/.cache/tagent/skills
	Client      *http.Client
}

// Default is the Env of this process for the project at root.
func Default(root string) Env {
	home, _ := os.UserHomeDir()
	bin, err := os.Executable()
	if err != nil {
		bin = "tagent"
	}
	e := Env{Root: root, Home: home, Bin: bin, CatalogBase: "https://raw.githubusercontent.com"}
	if home != "" {
		e.CacheDir = filepath.Join(home, ".cache", "tagent", "skills")
	}
	return e
}

var nameOK = func(name string) bool {
	return name != "" && !strings.Contains(name, "..") && library.ValidSkillName(name)
}

// local returns the built-in and local skills, one per name. warnings name the
// skills that were skipped (malformed) or shadowed by a higher-precedence one.
func (e Env) local() (entries []Entry, warnings []string) {
	seen := map[string]string{}
	dirs := []struct{ path, source string }{
		{filepath.Join(e.Root, ".tasks", "skills"), SourceProject},
		{filepath.Join(e.Root, ".tasks", "library", "skills"), SourceProject},
		{filepath.Join(e.Home, ".config", "tagent", "skills"), SourceUser},
	}
	for _, d := range dirs {
		items, err := os.ReadDir(d.path)
		if err != nil {
			continue // a missing directory is normal
		}
		for _, item := range items {
			p := filepath.Join(d.path, item.Name())
			if info, err := os.Stat(p); err != nil || !info.IsDir() {
				continue
			}
			name, desc, err := library.SkillInfo(p)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: %v (skipped)", p, err))
				continue
			}
			if name == skill.Name {
				// The built-in name is reserved: a copy (library init writes one) would go stale after an upgrade.
				warnings = append(warnings, fmt.Sprintf("skill %q in %s is ignored: the built-in one is used", name, p))
				continue
			}
			if won, ok := seen[name]; ok {
				warnings = append(warnings, fmt.Sprintf("skill %q in %s is shadowed by %s", name, p, won))
				continue
			}
			seen[name] = p
			entries = append(entries, Entry{Name: name, Description: desc, Source: d.source, Path: p})
		}
	}
	name, desc, err := library.ParseSkill(skill.Render(e.Bin), skill.Name)
	if err != nil {
		warnings = append(warnings, "built-in skill: "+err.Error())
	} else {
		entries = append(entries, Entry{Name: name, Description: desc, Source: SourceBuiltin})
	}
	return entries, warnings
}

// List returns every skill the agent can load, sorted by name, and warnings for
// the local entries that were skipped. It never touches the network.
func (e Env) List() ([]Entry, []string) {
	entries, warnings := e.local()
	have := map[string]bool{}
	for _, en := range entries {
		have[en.Name] = true
	}
	for _, item := range catalog {
		if have[item.Name] {
			continue
		}
		_, cached := e.cached(item)
		entries = append(entries, Entry{Name: item.Name, Description: item.Description, Source: SourceCatalog, Cached: cached})
	}
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries, warnings
}

// Search returns the listed skills whose name or description contains q, ignoring case.
func (e Env) Search(q string) []Entry {
	entries, _ := e.List()
	q = strings.ToLower(strings.TrimSpace(q))
	var out []Entry
	for _, en := range entries {
		if strings.Contains(strings.ToLower(en.Name+" "+en.Description), q) {
			out = append(out, en)
		}
	}
	return out
}

// Show returns the SKILL.md text of name, headed by its source. An unknown name
// is an error that lists similar names.
func (e Env) Show(name string) (string, error) {
	if !nameOK(name) {
		return "", fmt.Errorf("skill name %q: use letters, digits, ., - and _", name)
	}
	entries, _ := e.local()
	for _, en := range entries {
		if en.Name != name {
			continue
		}
		if en.Source == SourceBuiltin {
			return header(en.Source) + skill.Render(e.Bin), nil
		}
		b, err := os.ReadFile(filepath.Join(en.Path, "SKILL.md"))
		if err != nil {
			return "", err
		}
		return header(en.Source) + string(b), nil
	}
	if item, ok := catalogItem(name); ok {
		return e.showCatalog(item)
	}
	return "", notFound(name, e)
}

func header(source string) string { return "source: " + source + "\n\n" }

// Lines formats skills for agents and the CLI: one line each with name, source
// and description, then one "warning:" line per skipped or shadowed skill.
func Lines(entries []Entry, warnings []string) string {
	var b strings.Builder
	for _, en := range entries {
		src := en.Source
		if en.Cached {
			src += ", cached"
		}
		fmt.Fprintf(&b, "%s [%s] %s\n", en.Name, src, en.Description)
	}
	for _, w := range warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	return b.String()
}

// notFound names the skills whose name contains the query or that the query contains.
func notFound(name string, e Env) error {
	entries, _ := e.List()
	var similar []string
	for _, en := range entries {
		if strings.Contains(en.Name, name) || strings.Contains(name, en.Name) {
			similar = append(similar, en.Name)
		}
	}
	msg := fmt.Sprintf("skill %q not found", name)
	if len(similar) > 0 {
		msg += "; similar: " + strings.Join(similar, ", ")
	}
	return errors.New(msg)
}
