package library

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	braceIDRe = regexp.MustCompile(`\{(\d{4,})\}`)
	parenEndRe = regexp.MustCompile(`\((\d{4,})\)(?:\.zip)?$`)
	parenAnyRe = regexp.MustCompile(`\((\d{4,})\)`)
)

func ExtractGalleryIDFromZip(filename string) (int, bool) {
	m := braceIDRe.FindStringSubmatch(filename)
	if len(m) >= 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			return id, true
		}
	}
	return 0, false
}

func ExtractGalleryIDFromFolder(folderName string) (int, bool) {
	trimmed := strings.TrimSpace(folderName)
	if m := parenEndRe.FindStringSubmatch(trimmed); len(m) >= 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			return id, true
		}
	}
	if m := parenAnyRe.FindStringSubmatch(folderName); len(m) >= 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			return id, true
		}
	}
	if m := braceIDRe.FindStringSubmatch(folderName); len(m) >= 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			return id, true
		}
	}
	return 0, false
}

type DuplicateGroup struct {
	GalleryID int      `json:"gallery_id"`
	Files     []string `json:"files"`
}

type Index struct {
	mu          sync.RWMutex
	libraryDir  string
	idToFiles   map[int][]string
	totalZips   int
	lastMtime   int64
	lastScanAt  int64
	initialized bool
}

func NewIndex(libraryDir string) *Index {
	return &Index{
		libraryDir: libraryDir,
		idToFiles:  make(map[int][]string),
		lastMtime:  -1,
	}
}

func (idx *Index) dirMtime() int64 {
	st, err := os.Stat(idx.libraryDir)
	if err != nil {
		return -1
	}
	return st.ModTime().UnixNano()
}

func (idx *Index) Scan(force bool) map[string]any {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	return idx.scanLocked(force)
}

func (idx *Index) scanLocked(force bool) map[string]any {
	curMtime := idx.dirMtime()
	if !force && idx.initialized && curMtime == idx.lastMtime {
		return idx.statusLocked()
	}

	idMap := make(map[int][]string)
	totalZips := 0

	if entries, err := os.ReadDir(idx.libraryDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".zip") {
				continue
			}
			totalZips++
			if gid, ok := ExtractGalleryIDFromZip(name); ok {
				idMap[gid] = append(idMap[gid], name)
			}
		}
	}

	for _, files := range idMap {
		sort.Strings(files)
	}

	idx.idToFiles = idMap
	idx.totalZips = totalZips
	idx.lastMtime = curMtime
	idx.lastScanAt = time.Now().Unix()
	idx.initialized = true
	return idx.statusLocked()
}

func (idx *Index) EnsureFresh() {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized || idx.dirMtime() != idx.lastMtime {
		idx.scanLocked(true)
	}
}

func (idx *Index) AddFile(filename string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if !idx.initialized {
		idx.scanLocked(true)
		return
	}
	if gid, ok := ExtractGalleryIDFromZip(filename); ok {
		lst := idx.idToFiles[gid]
		found := false
		for _, f := range lst {
			if f == filename {
				found = true
				break
			}
		}
		if !found {
			lst = append(lst, filename)
			sort.Strings(lst)
			idx.idToFiles[gid] = lst
		}
	}
	idx.totalZips++
	idx.lastMtime = idx.dirMtime()
}

func (idx *Index) IsOwned(gid int) bool {
	idx.EnsureFresh()
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	_, ok := idx.idToFiles[gid]
	return ok
}

func (idx *Index) GetFiles(gid int) []string {
	idx.EnsureFresh()
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	src := idx.idToFiles[gid]
	if len(src) == 0 {
		return []string{}
	}
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func (idx *Index) OwnedIDSet() map[int]struct{} {
	idx.EnsureFresh()
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make(map[int]struct{}, len(idx.idToFiles))
	for k := range idx.idToFiles {
		out[k] = struct{}{}
	}
	return out
}

func (idx *Index) GetDuplicates() []DuplicateGroup {
	idx.EnsureFresh()
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	var gids []int
	for gid, files := range idx.idToFiles {
		if len(files) >= 2 {
			gids = append(gids, gid)
		}
	}
	sort.Ints(gids)
	out := make([]DuplicateGroup, 0, len(gids))
	for _, gid := range gids {
		cp := make([]string, len(idx.idToFiles[gid]))
		copy(cp, idx.idToFiles[gid])
		out = append(out, DuplicateGroup{GalleryID: gid, Files: cp})
	}
	return out
}

func (idx *Index) statusLocked() map[string]any {
	dupCount := 0
	for _, files := range idx.idToFiles {
		if len(files) >= 2 {
			dupCount++
		}
	}
	_, err := os.Stat(idx.libraryDir)
	return map[string]any{
		"library_dir":         idx.libraryDir,
		"exists":              err == nil,
		"total_zips":          idx.totalZips,
		"indexed_ids":         len(idx.idToFiles),
		"duplicate_id_count":  dupCount,
		"last_scan_at":        idx.lastScanAt,
	}
}

func (idx *Index) Status() map[string]any {
	idx.EnsureFresh()
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.statusLocked()
}
