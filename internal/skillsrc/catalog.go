package skillsrc

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// catalogJSON lists the public skills, each pinned to a commit (docs/skills.md
// has the research: license, stars, activity). Only SKILL.md of these is ever fetched.
//
//go:embed catalog.json
var catalogJSON []byte

// CatalogItem is one public skill. Repo is owner/name on GitHub, Ref the full
// commit SHA the text is read at, Path the directory holding SKILL.md.
type CatalogItem struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Repo        string `json:"repo"`
	Ref         string `json:"ref"`
	Path        string `json:"path"`
	License     string `json:"license"`
}

var catalog []CatalogItem

func init() {
	// The file is ours and tested; a parse error is a build mistake, not a user error.
	if err := json.Unmarshal(catalogJSON, &catalog); err != nil {
		panic("skillsrc: catalog.json: " + err.Error())
	}
}

const (
	maxSkillBytes = 256 << 10
	fetchTimeout  = 10 * time.Second
)

func catalogItem(name string) (CatalogItem, bool) {
	for _, item := range catalog {
		if item.Name == name {
			return item, true
		}
	}
	return CatalogItem{}, false
}

// cacheFile is where the text of item is cached: the repo, the commit and the path,
// so a pinned commit never changes under a cached name.
func (e Env) cacheFile(item CatalogItem) string {
	return filepath.Join(e.CacheDir, filepath.FromSlash(item.Repo), item.Ref, filepath.FromSlash(item.Path), "SKILL.md")
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// cached returns the cached text of item when it is present and matches its
// checksum. A truncated or altered file does not match and is fetched again.
func (e Env) cached(item CatalogItem) ([]byte, bool) {
	if e.CacheDir == "" {
		return nil, false
	}
	file := e.cacheFile(item)
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	want, err := os.ReadFile(file + ".sha256")
	if err != nil || string(want) != digest(b) {
		return nil, false
	}
	return b, true
}

// fetchCatalog returns the text of item from the cache, or from GitHub at its
// pinned commit. A response that is not 200, too large or not UTF-8 is rejected
// and nothing is cached.
func (e Env) fetchCatalog(item CatalogItem) (body []byte, fromCache bool, err error) {
	if b, ok := e.cached(item); ok {
		return b, true, nil
	}
	u := strings.TrimSuffix(e.CatalogBase, "/") + "/" + item.Repo + "/" + item.Ref + "/" + item.Path + "/SKILL.md"
	b, err := e.get(u)
	if err != nil {
		return nil, false, fmt.Errorf("fetch %s from %s: %w", item.Name, item.Repo, err)
	}
	if e.CacheDir != "" {
		file := e.cacheFile(item)
		// Best effort: a cache that cannot be written only costs a later fetch.
		if os.MkdirAll(filepath.Dir(file), 0o700) == nil &&
			os.WriteFile(file, b, 0o600) == nil {
			_ = os.WriteFile(file+".sha256", []byte(digest(b)), 0o600)
		}
	}
	return b, false, nil
}

func (e Env) get(u string) ([]byte, error) {
	client := e.Client
	if client == nil {
		client = &http.Client{Timeout: fetchTimeout, CheckRedirect: checkRedirect}
	}
	resp, err := client.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSkillBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSkillBytes {
		return nil, fmt.Errorf("SKILL.md is larger than %d KB", maxSkillBytes>>10)
	}
	if !utf8.Valid(b) {
		return nil, errors.New("SKILL.md is not UTF-8 text")
	}
	return b, nil
}

// checkRedirect follows only redirects to GitHub's file hosts.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > 3 {
		return errors.New("too many redirects")
	}
	if !githubHost(req.URL.Hostname()) {
		return fmt.Errorf("redirect to %s is not GitHub", req.URL.Host)
	}
	return nil
}

func githubHost(host string) bool {
	return host == "github.com" || host == "raw.githubusercontent.com" || strings.HasSuffix(host, ".githubusercontent.com")
}

// showCatalog returns the SKILL.md of a catalog entry. Scripts it may mention are
// never fetched or run: the text says so.
func (e Env) showCatalog(item CatalogItem) (string, error) {
	b, fromCache, err := e.fetchCatalog(item)
	if err != nil {
		return "", err
	}
	src := SourceCatalog
	if fromCache {
		src += " (cached)"
	}
	out := header(src) + string(b)
	if strings.Contains(string(b), "scripts/") {
		out += "\n\nnote: scripts not installed; need user approval before they are used.\n"
	}
	return out, nil
}
