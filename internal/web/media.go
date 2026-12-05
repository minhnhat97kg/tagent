package web

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"tagent/internal/apppath"
	"tagent/internal/tasks"
)

// mediaDir is the one folder a pane may read images from: <config dir>/media. It is never created here.
func mediaDir() string {
	d := filepath.Join(apppath.ConfigDir(), "media")
	if !filepath.IsAbs(d) {
		return ""
	}
	return d
}

// media is GET /api/media?path=: an image under <config dir>/media, as a JSON data URL. The pane bridge is
// JSON-only and a sandboxed <img> carries no cookie, so the bytes travel in the reply.
func (s *server) media(w http.ResponseWriter, r *http.Request) {
	dir := mediaDir()
	name := strings.TrimSpace(r.URL.Query().Get("path"))
	if dir == "" || name == "" {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(name, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			http.NotFound(w, r)
			return
		}
		name = filepath.Join(home, name[2:])
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	rel, err := filepath.Rel(dir, name)
	if err != nil || !filepath.IsLocal(rel) {
		http.NotFound(w, r)
		return
	}
	f, err := tasks.OpenConfined(dir, rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if st.Size() > maxUpload {
		http.Error(w, "image exceeds 10 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	kind := http.DetectContentType(head[:n])
	if !imageTypes[kind] {
		http.Error(w, "not a png, jpeg, gif or webp image", http.StatusUnsupportedMediaType)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxUpload+1))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if len(data) > maxUpload {
		http.Error(w, "image exceeds 10 MiB", http.StatusRequestEntityTooLarge)
		return
	}
	writeJSON(w, map[string]string{"url": "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)})
}
