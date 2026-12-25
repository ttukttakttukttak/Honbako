package lrr

import (
	"archive/zip"
	"container/list"
	"crypto/sha1"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"hitomi-docker/internal/config"
	"hitomi-docker/internal/db"
	"hitomi-docker/internal/hitomi"
	"hitomi-docker/internal/library"
)

const CatFavoritesID = "SET_0000000000"

var (
	imageExts = []string{".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".avif"}

	dateAddedRe     = regexp.MustCompile(`(?:^|,)\s*date_added:(\d+)`)
	pagesTagRe      = regexp.MustCompile(`(?:^|,)\s*pages:(\d+)`)
	sourceIDRe      = regexp.MustCompile(`(?i)/(?:galleries|reader|manga|doujinshi|cg)/(?:[^/,]*-)?(\d+)\.html`)
	genericGIDURLRe = regexp.MustCompile(`(?i)/(?:galleries|reader|g)/(\d+)(?:\.html|/|$)`)
	arcID40Re       = regexp.MustCompile(`\b([0-9a-fA-F]{40})\b`)
	bracePrefixRe   = regexp.MustCompile(`^\{\d+\}\s*`)

	placeholderPNG, _ = hex.DecodeString(
		"89504e470d0a1a0a0000000d49484452000000010000000108060000001f15c489" +
			"0000000d49444154789c63606060f80f000104010066a9e6a50000000049454e44ae426082",
	)
)

func IsFavoritesCatID(catID string) bool {
	return catID == CatFavoritesID || catID == "CAT_FAVORITES"
}

func isImageName(name string) bool {
	low := strings.ToLower(name)
	for _, ext := range imageExts {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

func normalizeStem(s string) string {
	return strings.TrimSpace(norm.NFC.String(s))
}

// ComputeLRRArcID implements the exact LANraragi archive ID: SHA-1 of the first 512,000 bytes.
func ComputeLRRArcID(zipPath string) (string, error) {
	f, err := os.Open(zipPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.CopyN(h, f, 512000); err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ComputeFileSHA512(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha512.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ComputeZipFirstImageSHA512(zipPath, arcid string) string {
	pages := ListZipPages(zipPath, arcid)
	if len(pages) == 0 {
		return ""
	}
	data, _, err := ReadZipPage(zipPath, pages[0])
	if err != nil {
		return ""
	}
	sum := sha512.Sum512(data)
	return hex.EncodeToString(sum[:])
}

// naturalLess compares two strings with numeric chunks ordered numerically.
func naturalLess(a, b string) bool {
	al := strings.ToLower(a)
	bl := strings.ToLower(b)
	ia, ib := 0, 0
	na, nb := len(al), len(bl)
	for ia < na && ib < nb {
		da := al[ia] >= '0' && al[ia] <= '9'
		db := bl[ib] >= '0' && bl[ib] <= '9'
		if da && db {
			ja := ia
			for ja < na && al[ja] >= '0' && al[ja] <= '9' {
				ja++
			}
			jb := ib
			for jb < nb && bl[jb] >= '0' && bl[jb] <= '9' {
				jb++
			}
			sa := strings.TrimLeft(al[ia:ja], "0")
			sb := strings.TrimLeft(bl[ib:jb], "0")
			if len(sa) != len(sb) {
				return len(sa) < len(sb)
			}
			if sa != sb {
				return sa < sb
			}
			if (ja - ia) != (jb - ib) {
				return (ja - ia) < (jb - ib)
			}
			ia = ja
			ib = jb
			continue
		}
		if al[ia] != bl[ib] {
			return al[ia] < bl[ib]
		}
		ia++
		ib++
	}
	return na < nb
}

type zipPagesCacheKey struct {
	id    string
	mtime int64
}

type zipPagesCacheItem struct {
	key   zipPagesCacheKey
	pages []string
}

type zipPagesCache struct {
	mu      sync.Mutex
	maxSize int
	ll      *list.List
	items   map[zipPagesCacheKey]*list.Element
}

func newZipPagesCache(maxSize int) *zipPagesCache {
	return &zipPagesCache{
		maxSize: maxSize,
		ll:      list.New(),
		items:   make(map[zipPagesCacheKey]*list.Element, maxSize),
	}
}

func (c *zipPagesCache) get(k zipPagesCacheKey) ([]string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(*zipPagesCacheItem).pages, true
	}
	return nil, false
}

func (c *zipPagesCache) set(k zipPagesCacheKey, pages []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		el.Value.(*zipPagesCacheItem).pages = pages
		c.ll.MoveToFront(el)
		return
	}
	el := c.ll.PushFront(&zipPagesCacheItem{key: k, pages: pages})
	c.items[k] = el
	for c.ll.Len() > c.maxSize {
		tail := c.ll.Back()
		if tail == nil {
			break
		}
		c.ll.Remove(tail)
		delete(c.items, tail.Value.(*zipPagesCacheItem).key)
	}
}

var pagesCache = newZipPagesCache(300)

func ListZipPages(zipPath, arcid string) []string {
	st, err := os.Stat(zipPath)
	if err != nil {
		return nil
	}
	id := arcid
	if id == "" {
		id = zipPath
	}
	key := zipPagesCacheKey{id: id, mtime: st.ModTime().Unix()}
	if cached, ok := pagesCache.get(key); ok {
		return cached
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil
	}
	defer zr.Close()
	pages := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := f.Name
		if strings.Contains(name, "__MACOSX/") || strings.HasPrefix(filepath.Base(name), ".") {
			continue
		}
		if isImageName(name) {
			pages = append(pages, name)
		}
	}
	sort.Slice(pages, func(i, j int) bool { return naturalLess(pages[i], pages[j]) })
	pagesCache.set(key, pages)
	return pages
}

func mediaTypeForExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	}
	if mt := mime.TypeByExtension(ext); mt != "" {
		return mt
	}
	return "application/octet-stream"
}

var ErrPageNotFound = errors.New("page not found inside zip")

func ReadZipPage(zipPath, entryPath string) ([]byte, string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, "", err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name == entryPath {
			rc, err := f.Open()
			if err != nil {
				return nil, "", err
			}
			data, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				return nil, "", err
			}
			return data, mediaTypeForExt(entryPath), nil
		}
	}
	return nil, "", ErrPageNotFound
}

func GetOrCreateThumbnail(cfg *config.Config, arcid, zipPath string) ([]byte, string) {
	if arcid == "" || arcid == strings.Repeat("0", 40) {
		return placeholderPNG, "image/png"
	}
	prefix := arcid
	if len(prefix) > 2 {
		prefix = prefix[:2]
	}
	exts := []string{".jpg", ".webp", ".png", ".jpeg", ".avif"}
	for _, base := range []string{cfg.LRRThumbDir, cfg.LRRLocalThumbDir} {
		if base == "" {
			continue
		}
		for _, ext := range exts {
			cand := filepath.Join(base, prefix, arcid+ext)
			if data, err := os.ReadFile(cand); err == nil && len(data) > 0 {
				return data, mediaTypeForExt(cand)
			}
		}
	}

	if zipPath != "" {
		pages := ListZipPages(zipPath, arcid)
		if len(pages) > 0 {
			if data, mt, err := ReadZipPage(zipPath, pages[0]); err == nil && len(data) > 0 {
				ext := strings.ToLower(filepath.Ext(pages[0]))
				switch ext {
				case ".jpg", ".jpeg", ".webp", ".png", ".avif", ".gif":
				default:
					ext = ".jpg"
				}
				outDir := filepath.Join(cfg.LRRLocalThumbDir, prefix)
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					tmp := filepath.Join(outDir, "."+arcid+".tmp")
					if err := os.WriteFile(tmp, data, 0o644); err == nil {
						_ = os.Rename(tmp, filepath.Join(outDir, arcid+ext))
					}
				}
				return data, mt
			}
		}
	}
	return placeholderPNG, "image/png"
}

func parseBackupDateAdded(tags string, fallback int64) int64 {
	if m := dateAddedRe.FindStringSubmatch(tags); len(m) >= 2 {
		if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return v
		}
	}
	return fallback
}

func parseBackupPages(tags string, fallback int) int {
	if m := pagesTagRe.FindStringSubmatch(tags); len(m) >= 2 {
		if v, err := strconv.Atoi(m[1]); err == nil {
			return v
		}
	}
	return fallback
}

func ParseBackupGID(filename, tags string) (int, bool) {
	if gid, ok := library.ExtractGalleryIDFromZip(filename); ok {
		return gid, true
	}
	if m := sourceIDRe.FindStringSubmatch(tags); len(m) >= 2 {
		if v, err := strconv.Atoi(m[1]); err == nil {
			return v, true
		}
	}
	return 0, false
}

func ImportLRRBackup(backupData map[string]any, libraryDir string, database *db.Database) map[string]int {
	stemToFile := make(map[string]string)
	gidToFile := make(map[int]string)
	type fstat struct {
		size  int64
		mtime int64
	}
	fileStats := make(map[string]fstat)

	if entries, err := os.ReadDir(libraryDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".zip") {
				continue
			}
			stem := normalizeStem(name[:len(name)-4])
			stemToFile[stem] = name
			if gid, ok := library.ExtractGalleryIDFromZip(name); ok {
				if _, exists := gidToFile[gid]; !exists {
					gidToFile[gid] = name
				}
			}
			if info, err := e.Info(); err == nil {
				fileStats[name] = fstat{size: info.Size(), mtime: info.ModTime().Unix()}
			}
		}
	}

	var rows []db.LRRArchive
	matchedFiles := 0
	if rawArcs, ok := backupData["archives"].([]any); ok {
		for _, item := range rawArcs {
			a, ok := item.(map[string]any)
			if !ok {
				continue
			}
			arcid := strings.TrimSpace(strVal(a["arcid"]))
			if arcid == "" {
				continue
			}
			rawFname := strings.TrimSpace(strVal(a["filename"]))
			tags := strVal(a["tags"])
			var gidPtr *int
			if gid, ok := ParseBackupGID(rawFname, tags); ok {
				g := gid
				gidPtr = &g
			}
			stemRaw := rawFname
			if strings.HasSuffix(strings.ToLower(stemRaw), ".zip") {
				stemRaw = stemRaw[:len(stemRaw)-4]
			}
			stem := normalizeStem(stemRaw)

			matchedName := stemToFile[stem]
			if matchedName == "" && gidPtr != nil {
				matchedName = gidToFile[*gidPtr]
			}
			if matchedName != "" {
				matchedFiles++
			}
			finalFname := matchedName
			if finalFname == "" {
				if strings.HasSuffix(strings.ToLower(rawFname), ".zip") {
					finalFname = rawFname
				} else {
					finalFname = rawFname + ".zip"
				}
			}
			fs := fileStats[finalFname]
			dateAdded := parseBackupDateAdded(tags, fs.mtime)
			pagecount := parseBackupPages(tags, 0)
			tocJSON := "[]"
			if tocArr, ok := a["toc"].([]any); ok {
				if b, err := json.Marshal(tocArr); err == nil {
					tocJSON = string(b)
				}
			}
			title := strings.TrimSpace(strVal(a["title"]))
			if title == "" {
				title = stem
			}
			if title == "" && len(finalFname) > 4 {
				title = finalFname[:len(finalFname)-4]
			}
			progress, _ := intVal(a["progress"])
			lastread, _ := intVal(a["lastread"])
			isnew := 0
			if b, ok := a["isnew"].(bool); ok && b {
				isnew = 1
			} else if n, ok := intVal(a["isnew"]); ok && n != 0 {
				isnew = 1
			}

			rows = append(rows, db.LRRArchive{
				ArcID:     arcid,
				Filename:  finalFname,
				GalleryID: gidPtr,
				Title:     title,
				Tags:      tags,
				Summary:   strVal(a["summary"]),
				PageCount: pagecount,
				Progress:  progress,
				IsNew:     isnew,
				DateAdded: dateAdded,
				LastRead:  int64(lastread),
				ThumbHash: strVal(a["thumbhash"]),
				TocJSON:   tocJSON,
				FileSize:  fs.size,
				FileMtime: fs.mtime,
			})
		}
	}

	database.BulkUpsertLRRArchives(rows)

	catCount := 0
	if rawCats, ok := backupData["categories"].([]any); ok {
		for _, item := range rawCats {
			c, ok := item.(map[string]any)
			if !ok {
				continue
			}
			cid := strings.TrimSpace(strVal(c["catid"]))
			if cid == "" {
				cid = strings.TrimSpace(strVal(c["id"]))
			}
			name := strings.TrimSpace(strVal(c["name"]))
			if cid == "" || name == "" {
				continue
			}
			var arcs []string
			if arr, ok := c["archives"].([]any); ok {
				for _, x := range arr {
					s := strings.TrimSpace(strVal(x))
					if s != "" {
						arcs = append(arcs, s)
					}
				}
			}
			pinned, _ := intVal(c["pinned"])
			database.UpsertLRRCategory(cid, name, strVal(c["search"]), arcs, pinned)
			catCount++
		}
	}

	return map[string]int{
		"imported_archives":   len(rows),
		"matched_files":       matchedFiles,
		"imported_categories": catCount,
	}
}

func BuildLRRTagsFromMeta(cfg *config.Config, td *hitomi.TagDictionary, meta map[string]any, galleryID *int, pageCount int, dateAdded int64) string {
	parts := []string{
		fmt.Sprintf("date_added:%d", dateAdded),
		fmt.Sprintf("pages:%04d", pageCount),
	}
	translate := func(name string) string {
		if td != nil {
			if ko := td.Translate(name); ko != "" {
				return ko
			}
		}
		return name
	}
	if meta != nil {
		if rawTags, ok := meta["tags"]; ok {
			switch ts := rawTags.(type) {
			case []map[string]string:
				for _, t := range ts {
					ns := t["namespace"]
					name := t["tag"]
					ko := t["ko"]
					if ko == "" {
						ko = translate(name)
					}
					switch ns {
					case "female":
						parts = append(parts, "♀ "+ko)
					case "male":
						parts = append(parts, "♂ "+ko)
					default:
						parts = append(parts, ko)
					}
				}
			case []any:
				for _, item := range ts {
					switch t := item.(type) {
					case map[string]any:
						ns := strVal(t["namespace"])
						name := strVal(t["tag"])
						ko := strVal(t["ko"])
						if ko == "" {
							ko = translate(name)
						}
						switch ns {
						case "female":
							parts = append(parts, "♀ "+ko)
						case "male":
							parts = append(parts, "♂ "+ko)
						default:
							parts = append(parts, ko)
						}
					case string:
						if strings.HasPrefix(t, "female:") {
							parts = append(parts, "♀ "+translate(t[7:]))
						} else if strings.HasPrefix(t, "male:") {
							parts = append(parts, "♂ "+translate(t[5:]))
						} else {
							parts = append(parts, translate(t))
						}
					}
				}
			}
		}

		appendPrefixed := func(key, prefix string) {
			if v, ok := meta[key]; ok {
				switch arr := v.(type) {
				case []string:
					for _, s := range arr {
						if s != "" {
							parts = append(parts, prefix+s)
						}
					}
				case []any:
					for _, item := range arr {
						if s := strVal(item); s != "" {
							parts = append(parts, prefix+s)
						}
					}
				}
			}
		}
		appendPrefixed("series", "parody:")
		appendPrefixed("artists", "artist:")
		appendPrefixed("groups", "group:")
		appendPrefixed("characters", "character:")

		if tp := strVal(meta["type"]); tp != "" {
			tMap := map[string]string{
				"doujinshi": "동인지",
				"manga":     "망가",
				"artistcg":  "아티스트CG",
				"gamecg":    "게임CG",
				"imageset":  "이미지셋",
				"anime":     "애니",
			}
			tKo := tMap[strings.ToLower(tp)]
			if tKo == "" {
				tKo = tp
			}
			parts = append(parts, "type:"+tKo)
		}
		if lang := strVal(meta["language"]); lang != "" {
			lMap := map[string]string{
				"korean":   "한국어",
				"japanese": "일본어",
				"english":  "영어",
				"chinese":  "중국어",
			}
			lKo := lMap[strings.ToLower(lang)]
			if lKo == "" {
				lKo = lang
			}
			parts = append(parts, "language:"+lKo)
		}
	}
	if galleryID != nil && *galleryID > 0 && cfg != nil && cfg.UpstreamSourceBase != "" {
		parts = append(parts, fmt.Sprintf("source:%s/galleries/%d.html", cfg.UpstreamSourceBase, *galleryID))
	}
	return strings.Join(parts, ",")
}

func RegisterMovedZipInLRR(cfg *config.Config, td *hitomi.TagDictionary, zipPath string, galleryID *int, fileCount int, database *db.Database, hitomiIdx *hitomi.LocalIndex) (db.LRRArchive, error) {
	arcid, err := ComputeLRRArcID(zipPath)
	if err != nil {
		return db.LRRArchive{}, err
	}
	st, err := os.Stat(zipPath)
	if err != nil {
		return db.LRRArchive{}, err
	}
	now := time.Now().Unix()
	var meta map[string]any
	if hitomiIdx != nil && galleryID != nil && *galleryID > 0 {
		meta = hitomiIdx.GetGalleryMeta(*galleryID)
	}
	fname := filepath.Base(zipPath)
	stem := fname
	if strings.HasSuffix(strings.ToLower(stem), ".zip") {
		stem = stem[:len(stem)-4]
	}
	title := strings.TrimSpace(bracePrefixRe.ReplaceAllString(stem, ""))
	if title == "" {
		title = stem
	}
	tags := BuildLRRTagsFromMeta(cfg, td, meta, galleryID, fileCount, now)
	item := db.LRRArchive{
		ArcID:            arcid,
		Filename:         fname,
		GalleryID:        galleryID,
		Title:            title,
		Tags:             tags,
		Summary:          "",
		PageCount:        fileCount,
		Progress:         0,
		IsNew:            1,
		DateAdded:        now,
		LastRead:         0,
		ThumbHash:        "",
		TocJSON:          "[]",
		FileSize:         st.Size(),
		FileMtime:        st.ModTime().Unix(),
		FirstImageSHA512: ComputeZipFirstImageSHA512(zipPath, arcid),
	}
	database.UpsertLRRArchive(item)
	_, _ = GetOrCreateThumbnail(cfg, arcid, zipPath)
	return item, nil
}

func SyncLibraryWithLRR(cfg *config.Config, td *hitomi.TagDictionary, libraryDir string, database *db.Database, hitomiIdx *hitomi.LocalIndex) map[string]int {
	entries, err := os.ReadDir(libraryDir)
	if err != nil {
		return map[string]int{"added": 0, "removed": 0, "total": database.CountLRRArchives()}
	}

	existingRows := database.GetAllLRRArchives()
	byFilename := make(map[string]db.LRRArchive, len(existingRows))
	for _, r := range existingRows {
		byFilename[normalizeStem(r.Filename)] = r
	}

	type diskFile struct {
		path  string
		name  string
		size  int64
		mtime int64
	}
	diskFiles := make(map[string]diskFile)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".zip") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		diskFiles[normalizeStem(name)] = diskFile{
			path:  filepath.Join(libraryDir, name),
			name:  name,
			size:  info.Size(),
			mtime: info.ModTime().Unix(),
		}
	}

	var removedIDs []string
	for fname, r := range byFilename {
		if _, ok := diskFiles[fname]; !ok {
			removedIDs = append(removedIDs, r.ArcID)
		}
	}
	if len(removedIDs) > 0 {
		database.DeleteLRRArchivesBulk(removedIDs)
	}

	var addedItems []db.LRRArchive
	now := time.Now().Unix()
	for normName, df := range diskFiles {
		if _, exists := byFilename[normName]; exists {
			continue
		}
		arcid, err := ComputeLRRArcID(df.path)
		if err != nil {
			continue
		}
		if database.GetLRRArchive(arcid) != nil {
			continue
		}
		var gidPtr *int
		if gid, ok := library.ExtractGalleryIDFromZip(df.name); ok {
			g := gid
			gidPtr = &g
		}
		pages := ListZipPages(df.path, arcid)
		var meta map[string]any
		if hitomiIdx != nil && gidPtr != nil {
			meta = hitomiIdx.GetGalleryMeta(*gidPtr)
		}
		stem := df.name
		if strings.HasSuffix(strings.ToLower(stem), ".zip") {
			stem = stem[:len(stem)-4]
		}
		title := strings.TrimSpace(bracePrefixRe.ReplaceAllString(stem, ""))
		if title == "" {
			title = stem
		}
		da := df.mtime
		if da <= 0 {
			da = now
		}
		tags := BuildLRRTagsFromMeta(cfg, td, meta, gidPtr, len(pages), da)
		addedItems = append(addedItems, db.LRRArchive{
			ArcID:            arcid,
			Filename:         df.name,
			GalleryID:        gidPtr,
			Title:            title,
			Tags:             tags,
			Summary:          "",
			PageCount:        len(pages),
			Progress:         0,
			IsNew:            1,
			DateAdded:        da,
			LastRead:         0,
			ThumbHash:        "",
			TocJSON:          "[]",
			FileSize:         df.size,
			FileMtime:        df.mtime,
			FirstImageSHA512: ComputeZipFirstImageSHA512(df.path, arcid),
		})
	}
	if len(addedItems) > 0 {
		database.BulkUpsertLRRArchives(addedItems)
	}

	return map[string]int{
		"added":   len(addedItems),
		"removed": len(removedIDs),
		"total":   database.CountLRRArchives(),
	}
}

func extractTagValue(tags, nsPrefix string) string {
	prefixL := strings.ToLower(nsPrefix)
	for _, part := range strings.Split(tags, ",") {
		p := strings.TrimSpace(part)
		if strings.HasPrefix(strings.ToLower(p), prefixL) {
			return strings.TrimSpace(p[len(prefixL):])
		}
	}
	return ""
}

type filterToken struct {
	neg bool
	tok string
}

func parseLRRFilterTokens(query string) []filterToken {
	s := strings.TrimSpace(query)
	if s == "" {
		return nil
	}
	var tokens []filterToken
	for _, raw := range strings.Split(s, ",") {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		neg := strings.HasPrefix(t, "-")
		if neg {
			t = strings.TrimSpace(t[1:])
		}
		if len(t) >= 2 && strings.HasPrefix(t, `"`) && strings.HasSuffix(t, `"`) {
			t = strings.TrimSpace(t[1 : len(t)-1])
		}
		if t != "" {
			tokens = append(tokens, filterToken{neg: neg, tok: strings.ToLower(t)})
		}
	}
	return tokens
}

func matchesLRRTokens(arc db.LRRArchive, tokens []filterToken) bool {
	if len(tokens) == 0 {
		return true
	}
	hay := strings.ToLower(arc.Title) + " , " + strings.ToLower(arc.Tags) + " , " + strings.ToLower(arc.Filename)
	for _, ft := range tokens {
		hit := strings.Contains(hay, ft.tok)
		if ft.neg && hit {
			return false
		}
		if !ft.neg && !hit {
			return false
		}
	}
	return true
}

func IsArchiveUntagged(tags string) bool {
	for _, p := range strings.Split(tags, ",") {
		t := strings.ToLower(strings.TrimSpace(p))
		if t == "" || strings.HasPrefix(t, "date_added:") || strings.HasPrefix(t, "pages:") || strings.HasPrefix(t, "source:") {
			continue
		}
		return false
	}
	return true
}

type ArchiveDTO struct {
	ArcID        string `json:"arcid"`
	Title        string `json:"title"`
	Tags         string `json:"tags"`
	Summary      string `json:"summary"`
	IsNew        bool   `json:"isnew"`
	PageCount    int    `json:"pagecount"`
	Progress     int    `json:"progress"`
	LastReadTime int64  `json:"lastreadtime"`
	Extension    string `json:"extension"`
	Toc          []any  `json:"toc"`
	DateAdded    int64  `json:"date_added"`
	GalleryID    *int   `json:"gallery_id"`
	Filename     string `json:"filename"`
	Artist       string `json:"artist"`
}

func FormatArchiveDTO(arc db.LRRArchive) ArchiveDTO {
	var toc []any
	if err := json.Unmarshal([]byte(arc.TocJSON), &toc); err != nil || toc == nil {
		toc = []any{}
	}
	return ArchiveDTO{
		ArcID:        arc.ArcID,
		Title:        arc.Title,
		Tags:         arc.Tags,
		Summary:      arc.Summary,
		IsNew:        arc.IsNew != 0,
		PageCount:    arc.PageCount,
		Progress:     arc.Progress,
		LastReadTime: arc.LastRead,
		Extension:    "zip",
		Toc:          toc,
		DateAdded:    arc.DateAdded,
		GalleryID:    arc.GalleryID,
		Filename:     arc.Filename,
		Artist:       extractTagValue(arc.Tags, "artist:"),
	}
}

type SearchOptions struct {
	Filter        string
	CategoryID    string
	Start         int
	Length        int
	SortBy        string
	Order         string
	NewOnly       bool
	UntaggedOnly  bool
	HideCompleted bool
	RandomCount   int
}

type SearchResult struct {
	Data            []ArchiveDTO `json:"data"`
	RecordsFiltered int          `json:"recordsFiltered"`
	RecordsTotal    int          `json:"recordsTotal"`
}

func SearchLRRArchives(database *db.Database, opts SearchOptions) SearchResult {
	allArcs := database.GetAllLRRArchives()
	totalRecords := len(allArcs)
	filtered := allArcs

	if opts.CategoryID != "" {
		if IsFavoritesCatID(opts.CategoryID) {
			favSet := database.GetFavoriteIDSet()
			next := make([]db.LRRArchive, 0, len(filtered))
			for _, a := range filtered {
				if a.GalleryID != nil {
					if _, ok := favSet[*a.GalleryID]; ok {
						next = append(next, a)
					}
				}
			}
			filtered = next
		} else {
			cat := database.GetLRRCategory(opts.CategoryID)
			if cat != nil {
				catArcSet := make(map[string]struct{}, len(cat.Archives))
				for _, id := range cat.Archives {
					catArcSet[id] = struct{}{}
				}
				catSearch := strings.TrimSpace(cat.Search)
				catTokens := parseLRRFilterTokens(catSearch)
				next := make([]db.LRRArchive, 0, len(filtered))
				for _, a := range filtered {
					_, inSet := catArcSet[a.ArcID]
					if catSearch != "" {
						if inSet || matchesLRRTokens(a, catTokens) {
							next = append(next, a)
						}
					} else if inSet {
						next = append(next, a)
					}
				}
				filtered = next
			} else {
				filtered = nil
			}
		}
	}

	if opts.NewOnly {
		next := make([]db.LRRArchive, 0, len(filtered))
		for _, a := range filtered {
			if a.IsNew != 0 {
				next = append(next, a)
			}
		}
		filtered = next
	}

	if opts.UntaggedOnly {
		next := make([]db.LRRArchive, 0, len(filtered))
		for _, a := range filtered {
			if IsArchiveUntagged(a.Tags) {
				next = append(next, a)
			}
		}
		filtered = next
	}

	if opts.HideCompleted {
		next := make([]db.LRRArchive, 0, len(filtered))
		for _, a := range filtered {
			if !(a.PageCount > 0 && a.Progress >= a.PageCount) {
				next = append(next, a)
			}
		}
		filtered = next
	}

	if tokens := parseLRRFilterTokens(opts.Filter); len(tokens) > 0 {
		next := make([]db.LRRArchive, 0, len(filtered))
		for _, a := range filtered {
			if matchesLRRTokens(a, tokens) {
				next = append(next, a)
			}
		}
		filtered = next
	}

	recordsFiltered := len(filtered)

	if opts.RandomCount > 0 {
		n := opts.RandomCount
		if n > len(filtered) {
			n = len(filtered)
		}
		perm := rand.Perm(len(filtered))
		out := make([]ArchiveDTO, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, FormatArchiveDTO(filtered[perm[i]]))
		}
		return SearchResult{
			Data:            out,
			RecordsFiltered: recordsFiltered,
			RecordsTotal:    totalRecords,
		}
	}

	sb := strings.ToLower(strings.TrimSpace(opts.SortBy))
	if sb == "" {
		sb = "date_added"
	}
	rev := strings.ToLower(strings.TrimSpace(opts.Order)) != "asc"

	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		var less bool
		switch sb {
		case "title":
			less = strings.ToLower(a.Title) < strings.ToLower(b.Title)
		case "lastread":
			less = a.LastRead < b.LastRead
		case "artist":
			va := strings.ToLower(extractTagValue(a.Tags, "artist:"))
			if va == "" {
				va = "zzz"
			}
			vb := strings.ToLower(extractTagValue(b.Tags, "artist:"))
			if vb == "" {
				vb = "zzz"
			}
			less = va < vb
		case "pages":
			less = a.PageCount < b.PageCount
		case "date_added":
			if a.DateAdded != b.DateAdded {
				less = a.DateAdded < b.DateAdded
			} else {
				less = a.Title < b.Title
			}
		default:
			prefix := sb + ":"
			less = strings.ToLower(extractTagValue(a.Tags, prefix)) < strings.ToLower(extractTagValue(b.Tags, prefix))
		}
		if rev {
			return !less
		}
		return less
	})

	start := opts.Start
	if start < 0 {
		start = 0
	}
	var pageSlice []db.LRRArchive
	if start < len(filtered) {
		if opts.Length < 0 {
			pageSlice = filtered[start:]
		} else {
			end := start + opts.Length
			if end > len(filtered) {
				end = len(filtered)
			}
			pageSlice = filtered[start:end]
		}
	}

	out := make([]ArchiveDTO, 0, len(pageSlice))
	for _, a := range pageSlice {
		out = append(out, FormatArchiveDTO(a))
	}
	return SearchResult{
		Data:            out,
		RecordsFiltered: recordsFiltered,
		RecordsTotal:    totalRecords,
	}
}

func ExportLRRBackup(database *db.Database) map[string]any {
	allArcs := database.GetAllLRRArchives()
	arcs := make([]map[string]any, 0, len(allArcs))
	for _, a := range allArcs {
		stem := a.Filename
		if strings.HasSuffix(strings.ToLower(stem), ".zip") {
			stem = stem[:len(stem)-4]
		}
		var toc any
		var tocArr []any
		if err := json.Unmarshal([]byte(a.TocJSON), &tocArr); err == nil && len(tocArr) > 0 {
			toc = tocArr
		}
		arcs = append(arcs, map[string]any{
			"arcid":     a.ArcID,
			"filename":  stem,
			"stamps":    "[]",
			"summary":   a.Summary,
			"tags":      a.Tags,
			"thumbhash": a.ThumbHash,
			"title":     a.Title,
			"toc":       toc,
		})
	}
	rawCats := database.ListLRRCategories()
	cats := make([]map[string]any, 0, len(rawCats))
	for _, c := range rawCats {
		cats = append(cats, map[string]any{
			"catid":    c.ID,
			"name":     c.Name,
			"search":   c.Search,
			"archives": c.Archives,
			"pinned":   c.Pinned,
		})
	}
	return map[string]any{
		"categories": cats,
		"archives":   arcs,
	}
}

func LRRArchiveToGalleryCard(td *hitomi.TagDictionary, arc db.LRRArchive) map[string]any {
	gid := 0
	if arc.GalleryID != nil {
		gid = *arc.GalleryID
	}
	artists := []string{}
	groups := []string{}
	series := []string{}
	characters := []string{}
	tagsOut := []map[string]string{}
	lang := ""
	gtype := "doujinshi"
	translate := func(name string) string {
		if td != nil {
			if ko := td.Translate(name); ko != "" {
				return ko
			}
		}
		return name
	}

	for _, raw := range strings.Split(arc.Tags, ",") {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		tl := strings.ToLower(t)
		if strings.HasPrefix(tl, "date_added:") || strings.HasPrefix(tl, "pages:") || strings.HasPrefix(tl, "source:") {
			continue
		}
		switch {
		case strings.HasPrefix(tl, "artist:"):
			artists = append(artists, strings.TrimSpace(t[7:]))
		case strings.HasPrefix(tl, "group:"):
			groups = append(groups, strings.TrimSpace(t[6:]))
		case strings.HasPrefix(tl, "parody:"):
			series = append(series, strings.TrimSpace(t[7:]))
		case strings.HasPrefix(tl, "character:"):
			characters = append(characters, strings.TrimSpace(t[10:]))
		case strings.HasPrefix(tl, "language:"):
			lang = strings.TrimSpace(t[9:])
		case strings.HasPrefix(tl, "type:"):
			gtype = strings.TrimSpace(t[5:])
		case strings.HasPrefix(t, "♀"):
			name := strings.TrimSpace(strings.TrimPrefix(t, "♀"))
			tagsOut = append(tagsOut, map[string]string{"namespace": "female", "tag": name, "ko": name})
		case strings.HasPrefix(t, "♂"):
			name := strings.TrimSpace(strings.TrimPrefix(t, "♂"))
			tagsOut = append(tagsOut, map[string]string{"namespace": "male", "tag": name, "ko": name})
		case strings.HasPrefix(tl, "female:"):
			name := strings.TrimSpace(t[7:])
			tagsOut = append(tagsOut, map[string]string{"namespace": "female", "tag": name, "ko": translate(name)})
		case strings.HasPrefix(tl, "male:"):
			name := strings.TrimSpace(t[5:])
			tagsOut = append(tagsOut, map[string]string{"namespace": "male", "tag": name, "ko": translate(name)})
		default:
			tagsOut = append(tagsOut, map[string]string{"namespace": "tag", "tag": t, "ko": translate(t)})
		}
	}
	title := arc.Title
	if title == "" {
		title = fmt.Sprintf("#%d", gid)
	}
	return map[string]any{
		"id":          gid,
		"title":       title,
		"type":        gtype,
		"language":    lang,
		"page_count":  arc.PageCount,
		"artists":     artists,
		"groups":      groups,
		"series":      series,
		"characters":  characters,
		"tags":        tagsOut,
		"cover_url":   fmt.Sprintf("/api/archives/%s/thumbnail", arc.ArcID),
		"owned_arcid": arc.ArcID,
	}
}

// CoverHashScanner incrementally computes SHA-512 of the first image inside each library ZIP.
type CoverHashScanner struct {
	mu         sync.Mutex
	running    bool
	total      int
	done       int
	errors     int
	startedAt  int64
	finishedAt int64
}

func NewCoverHashScanner() *CoverHashScanner {
	return &CoverHashScanner{}
}

func (s *CoverHashScanner) Status(database *db.Database) map[string]any {
	s.mu.Lock()
	out := map[string]any{
		"running":     s.running,
		"total":       s.total,
		"done":        s.done,
		"errors":      s.errors,
		"started_at":  s.startedAt,
		"finished_at": s.finishedAt,
	}
	s.mu.Unlock()
	out["stats"] = database.GetLRRHashStats()
	return out
}

func (s *CoverHashScanner) StartScan(libraryDir string, database *db.Database, force bool, maxWorkers int) map[string]any {
	if maxWorkers <= 0 {
		maxWorkers = 4
	}
	s.mu.Lock()
	if s.running {
		out := map[string]any{
			"running":     s.running,
			"total":       s.total,
			"done":        s.done,
			"errors":      s.errors,
			"started_at":  s.startedAt,
			"finished_at": s.finishedAt,
		}
		s.mu.Unlock()
		return out
	}
	targets := database.GetUnhashedLRRArchives(force)
	s.running = true
	s.total = len(targets)
	s.done = 0
	s.errors = 0
	s.startedAt = time.Now().Unix()
	s.finishedAt = 0
	s.mu.Unlock()

	go s.run(targets, libraryDir, database, maxWorkers)
	return s.Status(database)
}

func (s *CoverHashScanner) run(targets []db.UnhashedArchive, libraryDir string, database *db.Database, maxWorkers int) {
	defer func() {
		s.mu.Lock()
		s.running = false
		s.finishedAt = time.Now().Unix()
		s.mu.Unlock()
	}()

	jobs := make(chan db.UnhashedArchive, len(targets))
	for _, t := range targets {
		jobs <- t
	}
	close(jobs)

	type res struct {
		sha   string
		arcid string
		ok    bool
	}
	results := make(chan res, maxWorkers*2)
	var wg sync.WaitGroup
	for i := 0; i < maxWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range jobs {
				zpath := filepath.Join(libraryDir, item.Filename)
				if _, err := os.Stat(zpath); err != nil && !strings.HasSuffix(strings.ToLower(item.Filename), ".zip") {
					zpath = filepath.Join(libraryDir, item.Filename+".zip")
				}
				if _, err := os.Stat(zpath); err != nil {
					results <- res{ok: false}
					continue
				}
				sha := ComputeZipFirstImageSHA512(zpath, item.ArcID)
				if sha != "" {
					results <- res{sha: sha, arcid: item.ArcID, ok: true}
				} else {
					results <- res{ok: false}
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	var batch [][2]string
	done := 0
	errCnt := 0
	for r := range results {
		done++
		if r.ok {
			batch = append(batch, [2]string{r.sha, r.arcid})
		} else {
			errCnt++
		}
		if len(batch) >= 100 {
			database.BulkSetLRRFirstImageSHA512(batch)
			batch = batch[:0]
		}
		if done%20 == 0 || done == len(targets) {
			s.mu.Lock()
			s.done = done
			s.errors = errCnt
			s.mu.Unlock()
		}
	}
	if len(batch) > 0 {
		database.BulkSetLRRFirstImageSHA512(batch)
	}
	s.mu.Lock()
	s.done = done
	s.errors = errCnt
	s.mu.Unlock()
}
