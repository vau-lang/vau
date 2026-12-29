package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Clipboard and shot rows for the editor surface, read in vau itself.
// The pasteboard index and the screenshot folders are the only sources.

type recentItem struct {
	at      int64
	id      string
	kind    string
	clock   string
	where   string
	preview string
	detail  string
}

type clipboardRow struct {
	ID    string  `json:"id"`
	TS    string  `json:"ts"`
	Clock string  `json:"clock"`
	Epoch float64 `json:"epoch"`
	Kind  string  `json:"kind"`
	Text  string  `json:"text"`
	Path  string  `json:"path"`
	Hash  string  `json:"hash"`
}

func snippet(s string, n int) string {
	return clipText(strings.Join(strings.Fields(s), " "), n)
}

func readRecent(limit int) (shots, clips []recentItem, payloads map[string]string) {
	home, _ := os.UserHomeDir()
	payloads = map[string]string{}
	shots = readShots(limit, home)
	clips, payloads = readClips(limit, home)
	return shots, clips, payloads
}

var (
	imageExt = regexp.MustCompile(`(?i)\.(png|jpe?g|webp|heic|tiff?|bmp)$`)
	shotName = regexp.MustCompile(`(?i)screenshot|screen shot|clean.?shot|截屏|截圖|snip`)
)

func readShots(limit int, home string) []recentItem {
	tmp := os.TempDir()
	var dirs []string
	for _, d := range []string{tmp, filepath.Join(home, "Desktop"), filepath.Join(home, "Downloads"),
		filepath.Join(home, "Pictures", "Screenshots")} {
		if d == "" {
			continue
		}
		if _, err := os.Stat(d); err != nil {
			continue
		}
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	type fileRow struct {
		path string
		mod  time.Time
	}
	var found []fileRow
	for _, dir := range dirs {
		isTmp := dir == tmp
		filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if info.IsDir() {
				if path != dir && strings.HasPrefix(info.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			name := info.Name()
			if !imageExt.MatchString(name) {
				return nil
			}
			if !isTmp && !shotName.MatchString(name) {
				return nil
			}
			found = append(found, fileRow{path, info.ModTime()})
			return nil
		})
	}
	slices.SortStableFunc(found, func(a, b fileRow) int { return b.mod.Compare(a.mod) })
	seen := map[string]bool{}
	var out []recentItem
	for _, f := range found {
		base := filepath.Base(f.path)
		if seen[base] {
			continue
		}
		seen[base] = true
		out = append(out, recentItem{
			at: f.mod.UnixMilli(), id: f.path, kind: "shot", clock: f.mod.Format("15:04"),
			where: f.path, preview: snippet(base, 90), detail: f.path,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func readClips(limit int, home string) ([]recentItem, map[string]string) {
	payloads := map[string]string{}
	path := filepath.Join(home, ".local", "share", "vau", "clipboard", "index.jsonl")
	f, err := os.Open(path)
	if err != nil {
		return nil, payloads
	}
	defer f.Close()
	type kept struct {
		row clipboardRow
		at  int64
	}
	latest := map[string]kept{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	seq := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r clipboardRow
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		if r.Kind != "text" && r.Kind != "image" {
			continue
		}
		at := int64(r.Epoch)
		if at <= 0 {
			if t, err := time.Parse(time.RFC3339Nano, r.TS); err == nil {
				at = t.UnixMilli()
			}
		}
		if r.Clock == "" && at > 0 {
			r.Clock = time.UnixMilli(at).Format("15:04")
		}
		key := first(r.Hash, first(r.ID, r.Kind+"-"+strconv.Itoa(seq)))
		seq++
		if old, ok := latest[key]; !ok || at >= old.at {
			latest[key] = kept{r, at}
		}
	}
	items := make([]recentItem, 0, len(latest))
	for _, k := range latest {
		r := k.row
		if r.Kind == "text" {
			where := first(r.ID, r.Hash)
			if where == "" {
				continue
			}
			payloads[where] = r.Text
			items = append(items, recentItem{
				at: k.at, id: where, kind: "text", clock: r.Clock, where: where,
				preview: snippet(r.Text, 90), detail: snippet(r.Text, 240),
			})
			continue
		}
		if r.Path == "" {
			continue
		}
		where := r.Path
		if abs, err := filepath.Abs(where); err == nil {
			where = abs
		}
		items = append(items, recentItem{
			at: k.at, id: where, kind: "image", clock: r.Clock, where: where,
			preview: snippet(filepath.Base(where), 90), detail: where,
		})
	}
	slices.SortStableFunc(items, func(a, b recentItem) int { return cmpInt(b.at, a.at) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items, payloads
}
