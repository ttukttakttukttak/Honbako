package hitomi

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/vmihailenco/msgpack/v5"

	"hitomi-docker/internal/config"
	"hitomi-docker/internal/mem"
)

const indexSchemaSQL = `
CREATE TABLE IF NOT EXISTS galleries (
    id INTEGER PRIMARY KEY,
    is_forbidden INTEGER NOT NULL DEFAULT 0,
    title TEXT NOT NULL DEFAULT '',
    title_lower TEXT NOT NULL DEFAULT '',
    type TEXT NOT NULL DEFAULT '',
    language TEXT NOT NULL DEFAULT '',
    artists TEXT NOT NULL DEFAULT '|',
    groups TEXT NOT NULL DEFAULT '|',
    series TEXT NOT NULL DEFAULT '|',
    characters TEXT NOT NULL DEFAULT '|',
    tags TEXT NOT NULL DEFAULT '|',
    artists_json TEXT NOT NULL DEFAULT '[]',
    groups_json TEXT NOT NULL DEFAULT '[]',
    series_json TEXT NOT NULL DEFAULT '[]',
    characters_json TEXT NOT NULL DEFAULT '[]',
    tags_json TEXT NOT NULL DEFAULT '[]',
    page_count INTEGER NOT NULL DEFAULT 0,
    date_ts INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_g_src_lang_id ON galleries(is_forbidden, language, id DESC);
CREATE INDEX IF NOT EXISTS idx_g_src_id ON galleries(is_forbidden, id DESC);
CREATE INDEX IF NOT EXISTS idx_g_src_date ON galleries(is_forbidden, date_ts DESC, id DESC);

CREATE TABLE IF NOT EXISTS sync_meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
`

const insertGallerySQL = `
INSERT OR REPLACE INTO galleries (
    id, is_forbidden, title, title_lower, type, language,
    artists, groups, series, characters, tags,
    artists_json, groups_json, series_json, characters_json, tags_json,
    page_count, date_ts
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`

var typeAliases = map[string]string{
	"gamecg":    "gamecg",
	"game cg":   "gamecg",
	"manga":     "manga",
	"doujinshi": "doujinshi",
	"artistcg":  "artistcg",
	"artist cg": "artistcg",
	"anime":     "anime",
	"imageset":  "imageset",
	"image set": "imageset",
}

var (
	reTZShort  = regexp.MustCompile(`[+-]\d{2}$`)
	reCommaSep = regexp.MustCompile(`[,;]+`)
)

func pipeWrap(items []string) string {
	if len(items) == 0 {
		return "|"
	}
	cleaned := make([]string, 0, len(items))
	for _, x := range items {
		s := strings.ToLower(strings.TrimSpace(x))
		if s != "" {
			cleaned = append(cleaned, s)
		}
	}
	if len(cleaned) == 0 {
		return "|"
	}
	return "|" + strings.Join(cleaned, "|") + "|"
}

func parseDateToTS(val any) int64 {
	if val == nil {
		return 0
	}
	switch x := val.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	}
	s := strings.TrimSpace(fmt.Sprint(val))
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	sTry := s
	if reTZShort.MatchString(sTry) {
		sTry += "00"
	}
	for _, layout := range []string{"2006-01-02 15:04:05-0700", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, sTry); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func anySliceToStrings(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if it != nil {
			s := fmt.Sprint(it)
			if s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func packRecordToArgs(rec map[string]any, isForbidden int) ([]any, bool) {
	gid := anyToInt(rec["id"])
	if gid <= 0 {
		return nil, false
	}
	title := anyToStr(rec["n"])
	if title == "" {
		title = anyToStr(rec["title"])
	}
	gtype := strings.ToLower(strings.TrimSpace(anyToStr(rec["type"])))
	lang := strings.ToLower(strings.TrimSpace(anyToStr(rec["l"])))
	if lang == "" {
		lang = strings.ToLower(strings.TrimSpace(anyToStr(rec["language"])))
	}
	artists := anySliceToStrings(rec["a"])
	if len(artists) == 0 {
		artists = anySliceToStrings(rec["artists"])
	}
	groups := anySliceToStrings(rec["g"])
	if len(groups) == 0 {
		groups = anySliceToStrings(rec["groups"])
	}
	series := anySliceToStrings(rec["p"])
	if len(series) == 0 {
		series = anySliceToStrings(rec["parodys"])
	}
	if len(series) == 0 {
		series = anySliceToStrings(rec["series"])
	}
	chars := anySliceToStrings(rec["c"])
	if len(chars) == 0 {
		chars = anySliceToStrings(rec["characters"])
	}
	tags := anySliceToStrings(rec["t"])
	if len(tags) == 0 {
		tags = anySliceToStrings(rec["tags"])
	}
	pg := anyToInt(rec["pg"])
	if pg == 0 {
		pg = anyToInt(rec["page_count"])
	}
	dateVal := rec["d"]
	if dateVal == nil {
		dateVal = rec["date"]
	}
	dateTS := parseDateToTS(dateVal)

	aj, _ := json.Marshal(artists)
	gj, _ := json.Marshal(groups)
	sj, _ := json.Marshal(series)
	cj, _ := json.Marshal(chars)
	tj, _ := json.Marshal(tags)

	return []any{
		gid, isForbidden, title, strings.ToLower(title), gtype, lang,
		pipeWrap(artists), pipeWrap(groups), pipeWrap(series), pipeWrap(chars), pipeWrap(tags),
		string(aj), string(gj), string(sj), string(cj), string(tj),
		pg, dateTS,
	}, true
}

func galleryInfoToArgs(info map[string]any) ([]any, bool) {
	gid := anyToInt(info["id"])
	if gid <= 0 {
		return nil, false
	}
	title := anyToStr(info["title"])
	gtype := strings.ToLower(strings.TrimSpace(anyToStr(info["type"])))
	lang := strings.ToLower(strings.TrimSpace(anyToStr(info["language"])))
	artists := extractNamedList(info["artists"], "artist")
	groups := extractNamedList(info["groups"], "group")
	series := extractNamedList(info["parodys"], "parody")
	chars := extractNamedList(info["characters"], "character")
	tags := []string{}
	if rawTags, ok := info["tags"].([]any); ok {
		for _, it := range rawTags {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			name := anyToStr(m["tag"])
			if name == "" {
				continue
			}
			if isTruthy(m["female"]) {
				tags = append(tags, "female:"+name)
			} else if isTruthy(m["male"]) {
				tags = append(tags, "male:"+name)
			} else {
				tags = append(tags, name)
			}
		}
	}
	files, _ := info["files"].([]any)
	dateTS := parseDateToTS(info["date"])

	aj, _ := json.Marshal(artists)
	gj, _ := json.Marshal(groups)
	sj, _ := json.Marshal(series)
	cj, _ := json.Marshal(chars)
	tj, _ := json.Marshal(tags)

	return []any{
		gid, 0, title, strings.ToLower(title), gtype, lang,
		pipeWrap(artists), pipeWrap(groups), pipeWrap(series), pipeWrap(chars), pipeWrap(tags),
		string(aj), string(gj), string(sj), string(cj), string(tj),
		len(files), dateTS,
	}, true
}

type fieldTerm struct {
	neg bool
	val string
}

func splitFieldClauses(raw string) [][]fieldTerm {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if strings.ContainsAny(s, ",;") {
		parts := reCommaSep.Split(s, -1)
		var clauses [][]fieldTerm
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			var orTerms []fieldTerm
			for _, op := range strings.Split(part, "|") {
				op = strings.TrimSpace(op)
				if op == "" {
					continue
				}
				neg := strings.HasPrefix(op, "-")
				if neg {
					op = op[1:]
				}
				val := strings.ToLower(strings.ReplaceAll(strings.Trim(strings.TrimSpace(op), `"`), "_", " "))
				if val != "" {
					orTerms = append(orTerms, fieldTerm{neg: neg, val: val})
				}
			}
			if len(orTerms) > 0 {
				clauses = append(clauses, orTerms)
			}
		}
		return clauses
	}

	groups := ParseOrGroups(s)
	var clauses [][]fieldTerm
	for _, grp := range groups {
		var orTerms []fieldTerm
		for _, tok := range grp {
			neg := strings.HasPrefix(tok, "-")
			val := tok
			if neg {
				val = val[1:]
			}
			val = strings.ToLower(strings.ReplaceAll(strings.Trim(strings.TrimSpace(val), `"`), "_", " "))
			if val != "" {
				orTerms = append(orTerms, fieldTerm{neg: neg, val: val})
			}
		}
		if len(orTerms) > 0 {
			clauses = append(clauses, orTerms)
		}
	}
	return clauses
}

func MergeDefaultExcludeTags(userTags, defaultExclude, userQ string) (string, int) {
	rawDef := strings.TrimSpace(defaultExclude)
	if rawDef == "" {
		return strings.TrimSpace(userTags), 0
	}
	defClauses := splitFieldClauses(rawDef)
	if len(defClauses) == 0 {
		return strings.TrimSpace(userTags), 0
	}
	posTerms := make(map[string]bool)
	existingNeg := make(map[string]bool)
	for _, cl := range splitFieldClauses(userTags) {
		for _, ft := range cl {
			if ft.val == "" {
				continue
			}
			if !ft.neg {
				posTerms[ft.val] = true
				if idx := strings.IndexByte(ft.val, ':'); idx >= 0 {
					posTerms[strings.TrimSpace(ft.val[idx+1:])] = true
				}
			} else {
				existingNeg[ft.val] = true
			}
		}
	}
	for _, grp := range ParseOrGroups(userQ) {
		for _, tok := range grp {
			neg, ns, val := NormalizeTagTerm(tok)
			if !neg && val != "" {
				posTerms[val] = true
				if ns == "female" || ns == "male" {
					posTerms[ns+":"+val] = true
				}
			}
		}
	}

	var toAdd []string
	seen := make(map[string]bool)
	for _, cl := range defClauses {
		for _, ft := range cl {
			val := ft.val
			if val == "" {
				continue
			}
			bare := val
			if idx := strings.IndexByte(val, ':'); idx >= 0 {
				bare = strings.TrimSpace(val[idx+1:])
			}
			if posTerms[val] || posTerms[bare] || existingNeg[val] || seen[val] {
				continue
			}
			seen[val] = true
			toAdd = append(toAdd, "-"+val)
		}
	}
	if len(toAdd) == 0 {
		return strings.TrimSpace(userTags), 0
	}
	base := strings.TrimSpace(userTags)
	if base != "" {
		return base + ", " + strings.Join(toAdd, ", "), len(toAdd)
	}
	return strings.Join(toAdd, ", "), len(toAdd)
}

type IndexBounds struct {
	NormalCount     int   `json:"normal_count"`
	ForbiddenCount  int   `json:"forbidden_count"`
	TotalCount      int   `json:"total_count"`
	MinID           int   `json:"min_id"`
	MaxID           int   `json:"max_id"`
	LastSyncAt      int64 `json:"last_sync_at"`
	LastBootstrapAt int64 `json:"last_bootstrap_at"`
}

type LocalQueryParams struct {
	Q                  string
	Source             string
	MinID              *int
	MaxID              *int
	Types              []string
	Title              string
	Artist             string
	Group              string
	Series             string
	Character          string
	Tags               string
	Language           string
	Sort               string
	ExcludeWebtoon     bool
	FavoriteArtistTags []string
	OwnedIDs           map[int]struct{}
	OwnedFilter        string
	Page               int
	PerPage            int
}

type LocalIndex struct {
	cfg         *config.Config
	tagDict     *TagDictionary
	statusMu    sync.Mutex
	syncMu      sync.Mutex
	syncRunning bool
	state       map[string]any
	boundsMu    sync.Mutex
	boundsCache *IndexBounds
}

func NewLocalIndex(cfg *config.Config, td *TagDictionary) *LocalIndex {
	return &LocalIndex{
		cfg:     cfg,
		tagDict: td,
		state: map[string]any{
			"running":       false,
			"phase":         "idle",
			"imported_rows": 0,
			"done_files":    0,
			"total_files":   0,
			"new_fetched":   0,
			"new_total":     0,
			"error":         "",
		},
	}
}

func (li *LocalIndex) openConn() (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(li.cfg.HitomiIndexDBPath), 0o755); err != nil {
		return nil, err
	}
	dsn := fmt.Sprintf("file:%s?_busy_timeout=60000&_journal_mode=WAL&_synchronous=NORMAL", li.cfg.HitomiIndexDBPath)
	conn, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, err
	}
	conn.SetMaxOpenConns(1)
	// Strict low-RAM SQLite limits for 1.8GB DB
	_, _ = conn.Exec("PRAGMA cache_size=-4000")
	_, _ = conn.Exec("PRAGMA mmap_size=0")
	_, _ = conn.Exec("PRAGMA temp_store=FILE")
	return conn, nil
}

func (li *LocalIndex) Init() error {
	conn, err := li.openConn()
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Exec(indexSchemaSQL)
	li.invalidateBounds()
	return err
}

func (li *LocalIndex) invalidateBounds() {
	li.boundsMu.Lock()
	li.boundsCache = nil
	li.boundsMu.Unlock()
}

func (li *LocalIndex) setState(kv map[string]any) {
	li.statusMu.Lock()
	for k, v := range kv {
		li.state[k] = v
	}
	li.statusMu.Unlock()
}

func getMeta(conn *sql.DB, key, def string) string {
	var val string
	if err := conn.QueryRow("SELECT value FROM sync_meta WHERE key = ?", key).Scan(&val); err == nil {
		return val
	}
	return def
}

func setMeta(conn *sql.DB, key, val string) {
	_, _ = conn.Exec(
		"INSERT INTO sync_meta (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		key, val,
	)
}

func (li *LocalIndex) GetBounds(force bool) IndexBounds {
	li.boundsMu.Lock()
	if !force && li.boundsCache != nil {
		b := *li.boundsCache
		li.boundsMu.Unlock()
		return b
	}
	li.boundsMu.Unlock()

	conn, err := li.openConn()
	if err != nil {
		return IndexBounds{}
	}
	defer conn.Close()

	var normalCnt, forbCnt int
	var minID, maxID sql.NullInt64
	_ = conn.QueryRow("SELECT COUNT(*) FROM galleries WHERE is_forbidden = 0").Scan(&normalCnt)
	_ = conn.QueryRow("SELECT COUNT(*) FROM galleries WHERE is_forbidden = 1").Scan(&forbCnt)
	_ = conn.QueryRow("SELECT MIN(id), MAX(id) FROM galleries WHERE is_forbidden = 0").Scan(&minID, &maxID)
	lastSync, _ := strconv.ParseInt(getMeta(conn, "last_sync_at", "0"), 10, 64)
	lastBoot, _ := strconv.ParseInt(getMeta(conn, "last_bootstrap_at", "0"), 10, 64)

	b := IndexBounds{
		NormalCount:     normalCnt,
		ForbiddenCount:  forbCnt,
		TotalCount:      normalCnt + forbCnt,
		MinID:           int(minID.Int64),
		MaxID:           int(maxID.Int64),
		LastSyncAt:      lastSync,
		LastBootstrapAt: lastBoot,
	}
	li.boundsMu.Lock()
	li.boundsCache = &b
	li.boundsMu.Unlock()
	return b
}

func (li *LocalIndex) Status() map[string]any {
	bounds := li.GetBounds(false)
	li.statusMu.Lock()
	out := make(map[string]any, len(li.state)+10)
	for k, v := range li.state {
		out[k] = v
	}
	li.statusMu.Unlock()

	out["normal_count"] = bounds.NormalCount
	out["forbidden_count"] = bounds.ForbiddenCount
	out["total_count"] = bounds.TotalCount
	out["min_id"] = bounds.MinID
	out["max_id"] = bounds.MaxID
	out["last_sync_at"] = bounds.LastSyncAt
	out["last_bootstrap_at"] = bounds.LastBootstrapAt
	out["ready"] = bounds.NormalCount > 0
	out["hitomi_data_dir"] = li.cfg.HitomiDataDir
	_, err := os.Stat(li.cfg.HitomiDataDir)
	out["hitomi_data_exists"] = err == nil
	return out
}

func (li *LocalIndex) IsRunning() bool {
	li.statusMu.Lock()
	defer li.statusMu.Unlock()
	v, _ := li.state["running"].(bool)
	return v
}

func (li *LocalIndex) scanGalleryRow(scan func(dest ...any) error) (map[string]any, error) {
	var id, isForbidden, pageCount int
	var title, titleLower, gtype, lang string
	var artistsP, groupsP, seriesP, charsP, tagsP string
	var artistsJ, groupsJ, seriesJ, charsJ, tagsJ string
	var dateTS int64
	err := scan(
		&id, &isForbidden, &title, &titleLower, &gtype, &lang,
		&artistsP, &groupsP, &seriesP, &charsP, &tagsP,
		&artistsJ, &groupsJ, &seriesJ, &charsJ, &tagsJ,
		&pageCount, &dateTS,
	)
	if err != nil {
		return nil, err
	}
	var artists, groups, series, chars, rawTags []string
	_ = json.Unmarshal([]byte(artistsJ), &artists)
	_ = json.Unmarshal([]byte(groupsJ), &groups)
	_ = json.Unmarshal([]byte(seriesJ), &series)
	_ = json.Unmarshal([]byte(charsJ), &chars)
	_ = json.Unmarshal([]byte(tagsJ), &rawTags)
	if artists == nil {
		artists = []string{}
	}
	if groups == nil {
		groups = []string{}
	}
	if series == nil {
		series = []string{}
	}
	if chars == nil {
		chars = []string{}
	}

	tagsOut := make([]map[string]string, 0, len(rawTags))
	for _, s := range rawTags {
		ns := "tag"
		name := s
		if strings.HasPrefix(s, "female:") {
			ns = "female"
			name = s[7:]
		} else if strings.HasPrefix(s, "male:") {
			ns = "male"
			name = s[5:]
		}
		tagsOut = append(tagsOut, map[string]string{
			"namespace": ns,
			"tag":       name,
			"full":      s,
			"ko":        li.tagDict.Translate(name),
		})
	}

	dateStr := ""
	if dateTS > 0 {
		dateStr = time.Unix(dateTS, 0).Format("2006-01-02 15:04")
	}
	return map[string]any{
		"id":                 id,
		"title":              title,
		"japanese_title":     "",
		"language":           lang,
		"language_localname": lang,
		"type":               gtype,
		"date":               dateStr,
		"date_ts":            dateTS,
		"artists":            artists,
		"groups":             groups,
		"series":             series,
		"characters":         chars,
		"tags":               tagsOut,
		"page_count":         pageCount,
		"cover_url":          fmt.Sprintf("/api/proxy/gallery/%d/cover", id),
		"is_forbidden":       isForbidden != 0,
	}, nil
}

const galleryCols = `id, is_forbidden, title, title_lower, type, language, artists, groups, series, characters, tags, artists_json, groups_json, series_json, characters_json, tags_json, page_count, date_ts`

func (li *LocalIndex) GetGalleryMeta(galleryID int) map[string]any {
	conn, err := li.openConn()
	if err != nil {
		return nil
	}
	defer conn.Close()
	row := conn.QueryRow("SELECT "+galleryCols+" FROM galleries WHERE id = ?", galleryID)
	m, err := li.scanGalleryRow(row.Scan)
	if err != nil {
		return nil
	}
	return m
}

func (li *LocalIndex) koToEnCandidates(term string) []string {
	nsPrefix := ""
	body := term
	if idx := strings.IndexByte(term, ':'); idx >= 0 {
		left := term[:idx]
		if left == "female" || left == "male" || left == "tag" {
			if left != "tag" {
				nsPrefix = left + ":"
			}
			body = strings.TrimSpace(term[idx+1:])
		}
	}
	if !HasHangul(body) {
		return []string{nsPrefix + body}
	}
	hits := li.tagDict.SearchKorean(body, 5)
	var cands []string
	for _, h := range hits {
		if strings.ToLower(h.Ko) == body {
			cands = append(cands, strings.ToLower(h.Tag))
		}
	}
	if len(cands) == 0 {
		for _, h := range hits {
			cands = append(cands, strings.ToLower(h.Tag))
		}
	}
	if len(cands) == 0 {
		return []string{nsPrefix + body}
	}
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = nsPrefix + c
	}
	return out
}

func (li *LocalIndex) BootstrapFromHitomiData(force bool) map[string]any {
	dataDir := li.cfg.HitomiDataDir
	st, err := os.Stat(dataDir)
	if err != nil || !st.IsDir() {
		return map[string]any{"status": "skipped", "reason": "hitomi_data dir missing"}
	}
	_ = li.Init()
	if !force && li.GetBounds(false).LastBootstrapAt > 0 {
		return map[string]any{"status": "already_populated"}
	}

	packFiles, _ := filepath.Glob(filepath.Join(dataDir, "galleries*_pack.json"))
	sort.Strings(packFiles)
	recentFile := filepath.Join(dataDir, ".hds_runtime", "hitomi_recent_pack.json")
	hasRecent := false
	if _, err := os.Stat(recentFile); err == nil {
		hasRecent = true
	}
	forbFiles, _ := filepath.Glob(filepath.Join(dataDir, "galleries*_forbidden.json"))
	sort.Strings(forbFiles)
	totalFiles := len(packFiles) + len(forbFiles)
	if hasRecent {
		totalFiles++
	}
	if totalFiles == 0 {
		return map[string]any{"status": "skipped", "reason": "no data files"}
	}

	li.setState(map[string]any{
		"running": true, "phase": "bootstrapping", "imported_rows": 0,
		"done_files": 0, "total_files": totalFiles, "error": "",
	})

	conn, err := li.openConn()
	if err != nil {
		li.setState(map[string]any{"running": false, "phase": "error", "error": err.Error()})
		return map[string]any{"status": "error", "error": err.Error()}
	}
	defer func() {
		_, _ = conn.Exec("PRAGMA shrink_memory")
		_ = conn.Close()
		mem.ReleaseMemory()
	}()

	flushBatch := func(batch [][]any) error {
		if len(batch) == 0 {
			return nil
		}
		tx, err := conn.Begin()
		if err != nil {
			return err
		}
		stmt, err := tx.Prepare(insertGallerySQL)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		for _, args := range batch {
			_, _ = stmt.Exec(args...)
		}
		_ = stmt.Close()
		return tx.Commit()
	}

	imported := 0
	doneFiles := 0

	for _, p := range packFiles {
		raw, err := os.ReadFile(p)
		if err == nil {
			var items []map[string]any
			if msgpack.Unmarshal(raw, &items) == nil {
				raw = nil
				batch := make([][]any, 0, 10000)
				for _, rec := range items {
					if args, ok := packRecordToArgs(rec, 0); ok {
						batch = append(batch, args)
						if len(batch) >= 10000 {
							_ = flushBatch(batch)
							imported += len(batch)
							batch = batch[:0]
							li.setState(map[string]any{"imported_rows": imported})
						}
					}
				}
				if len(batch) > 0 {
					_ = flushBatch(batch)
					imported += len(batch)
				}
			}
		}
		doneFiles++
		li.setState(map[string]any{"imported_rows": imported, "done_files": doneFiles})
		mem.ReleaseMemory()
	}

	if hasRecent {
		if raw, err := os.ReadFile(recentFile); err == nil {
			var items []map[string]any
			if json.Unmarshal(raw, &items) == nil {
				var batch [][]any
				for _, rec := range items {
					if args, ok := packRecordToArgs(rec, 0); ok {
						batch = append(batch, args)
					}
				}
				if len(batch) > 0 {
					_ = flushBatch(batch)
					imported += len(batch)
				}
			}
		}
		doneFiles++
		li.setState(map[string]any{"imported_rows": imported, "done_files": doneFiles})
	}

	for _, p := range forbFiles {
		if raw, err := os.ReadFile(p); err == nil {
			var items []map[string]any
			if json.Unmarshal(raw, &items) == nil {
				var batch [][]any
				for _, rec := range items {
					if args, ok := packRecordToArgs(rec, 1); ok {
						batch = append(batch, args)
					}
				}
				if len(batch) > 0 {
					_ = flushBatch(batch)
					imported += len(batch)
				}
			}
		}
		doneFiles++
		li.setState(map[string]any{"imported_rows": imported, "done_files": doneFiles})
	}

	setMeta(conn, "last_bootstrap_at", strconv.FormatInt(time.Now().Unix(), 10))
	li.invalidateBounds()
	li.setState(map[string]any{"running": false, "phase": "idle", "error": ""})
	return map[string]any{"status": "completed", "imported_rows": imported}
}

func (li *LocalIndex) SyncIncremental(ctx context.Context, client *Client, maxPerRun int) map[string]any {
	li.syncMu.Lock()
	if li.syncRunning {
		li.syncMu.Unlock()
		return map[string]any{"status": "already_running"}
	}
	li.syncRunning = true
	li.syncMu.Unlock()

	defer func() {
		li.syncMu.Lock()
		li.syncRunning = false
		li.syncMu.Unlock()
		mem.ReleaseMemory()
	}()

	if maxPerRun <= 0 {
		maxPerRun = 2500
	}
	_ = li.Init()

	conn, err := li.openConn()
	if err != nil {
		return map[string]any{"status": "error", "error": err.Error()}
	}
	var maxKo, maxAll sql.NullInt64
	_ = conn.QueryRow("SELECT MAX(id) FROM galleries WHERE is_forbidden = 0 AND language = 'korean'").Scan(&maxKo)
	_ = conn.QueryRow("SELECT MAX(id) FROM galleries WHERE is_forbidden = 0").Scan(&maxAll)
	_ = conn.Close()

	li.setState(map[string]any{"running": true, "phase": "syncing", "new_fetched": 0, "new_total": 0, "error": ""})

	// Fetch nozomi with noCache=true so huge index-all.nozomi is never retained in RAM!
	koIDs, err := client.FetchNozomi(ctx, "all", "index", "korean", "date_added", true, true)
	if err != nil {
		li.setState(map[string]any{"running": false, "phase": "error", "error": err.Error()})
		return map[string]any{"status": "error", "error": err.Error()}
	}
	allIDs, err := client.FetchNozomi(ctx, "all", "index", "all", "date_added", true, true)
	if err != nil {
		li.setState(map[string]any{"running": false, "phase": "error", "error": err.Error()})
		return map[string]any{"status": "error", "error": err.Error()}
	}

	seen := make(map[int32]struct{})
	var targets []int
	addList := func(ids []int32, maxID int32) {
		limit := len(ids)
		if maxID == 0 && limit > 500 {
			limit = 500
		}
		for i := 0; i < limit && len(targets) < maxPerRun; i++ {
			gid := ids[i]
			if maxID > 0 && gid <= maxID {
				continue
			}
			if _, ok := seen[gid]; !ok {
				seen[gid] = struct{}{}
				targets = append(targets, int(gid))
			}
		}
	}
	addList(koIDs, int32(maxKo.Int64))
	koIDs = nil
	addList(allIDs, int32(maxAll.Int64))
	allIDs = nil
	seen = nil

	li.setState(map[string]any{"new_total": len(targets), "new_fetched": 0})

	if len(targets) > 0 {
		sem := make(chan struct{}, 20)
		var wg sync.WaitGroup
		var batchMu sync.Mutex
		var batch [][]any
		fetched := 0

		flush := func(rows [][]any) {
			if len(rows) == 0 {
				return
			}
			c, err := li.openConn()
			if err != nil {
				return
			}
			defer c.Close()
			tx, err := c.Begin()
			if err != nil {
				return
			}
			stmt, err := tx.Prepare(insertGallerySQL)
			if err != nil {
				_ = tx.Rollback()
				return
			}
			for _, r := range rows {
				_, _ = stmt.Exec(r...)
			}
			_ = stmt.Close()
			_ = tx.Commit()
		}

		for _, gid := range targets {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				var row []any
				if info, err := client.GetGalleryInfo(ctx, id, false); err == nil {
					if args, ok := galleryInfoToArgs(info); ok {
						row = args
					}
				}
				batchMu.Lock()
				if row != nil {
					batch = append(batch, row)
				}
				fetched++
				var toFlush [][]any
				if len(batch) >= 100 {
					toFlush = batch
					batch = nil
				}
				curFetched := fetched
				batchMu.Unlock()

				if len(toFlush) > 0 {
					flush(toFlush)
				}
				if curFetched%25 == 0 || curFetched == len(targets) {
					li.setState(map[string]any{"new_fetched": curFetched})
				}
			}(gid)
		}
		wg.Wait()
		if len(batch) > 0 {
			flush(batch)
		}
	}

	if c, err := li.openConn(); err == nil {
		setMeta(c, "last_sync_at", strconv.FormatInt(time.Now().Unix(), 10))
		_, _ = c.Exec("PRAGMA shrink_memory")
		_ = c.Close()
	}
	li.invalidateBounds()
	li.setState(map[string]any{"running": false, "phase": "idle", "error": ""})
	return map[string]any{"status": "completed", "new_count": len(targets)}
}

func (li *LocalIndex) QueryLocal(ctx context.Context, p LocalQueryParams, client *Client) map[string]any {
	bounds := li.GetBounds(false)
	forbFlag := 0
	if p.Source == "forbidden" {
		forbFlag = 1
	}
	where := []string{"is_forbidden = ?"}
	params := []any{forbFlag}

	directID, hasDirect := ParseGalleryIDFromQuery(p.Q)
	if hasDirect {
		where = []string{"id = ?"}
		params = []any{directID}
	} else {
		if p.MinID != nil && *p.MinID > 0 {
			where = append(where, "id >= ?")
			params = append(params, *p.MinID)
		}
		if p.MaxID != nil && *p.MaxID > 0 {
			where = append(where, "id <= ?")
			params = append(params, *p.MaxID)
		}
		if p.Language != "" && strings.ToLower(p.Language) != "all" {
			where = append(where, "language = ?")
			params = append(params, strings.ToLower(strings.TrimSpace(p.Language)))
		}
		if len(p.Types) > 0 {
			var normTypes []string
			for _, t := range p.Types {
				tl := strings.ToLower(strings.TrimSpace(t))
				if tl == "" {
					continue
				}
				if alias, ok := typeAliases[tl]; ok {
					tl = alias
				}
				normTypes = append(normTypes, tl)
			}
			if len(normTypes) > 0 && len(normTypes) < 6 {
				ph := make([]string, len(normTypes))
				for i, nt := range normTypes {
					ph[i] = "?"
					params = append(params, nt)
				}
				where = append(where, "type IN ("+strings.Join(ph, ",")+")")
			}
		}
		if p.ExcludeWebtoon {
			where = append(where, "tags NOT LIKE '%|webtoon|%'")
		}

		applyField := func(col, rawVal string, pipeExact, koMap bool) {
			for _, clause := range splitFieldClauses(rawVal) {
				var orSQL []string
				for _, ft := range clause {
					cands := []string{ft.val}
					if koMap {
						cands = li.koToEnCandidates(ft.val)
					}
					var subSQL []string
					for _, c := range cands {
						if pipeExact {
							if strings.HasPrefix(c, "female:") || strings.HasPrefix(c, "male:") {
								subSQL = append(subSQL, col+" LIKE ?")
								params = append(params, "%|"+c+"|%")
							} else {
								subSQL = append(subSQL, fmt.Sprintf("(%s LIKE ? OR %s LIKE ? OR %s LIKE ?)", col, col, col))
								params = append(params, "%|"+c+"|%", "%|female:"+c+"|%", "%|male:"+c+"|%")
							}
						} else {
							subSQL = append(subSQL, col+" LIKE ?")
							params = append(params, "%"+c+"%")
						}
					}
					expr := "(" + strings.Join(subSQL, " OR ") + ")"
					if ft.neg {
						orSQL = append(orSQL, "NOT "+expr)
					} else {
						orSQL = append(orSQL, expr)
					}
				}
				if len(orSQL) > 0 {
					where = append(where, "("+strings.Join(orSQL, " OR ")+")")
				}
			}
		}

		applyField("title_lower", p.Title, false, false)
		applyField("artists", p.Artist, false, false)
		applyField("groups", p.Group, false, false)
		applyField("series", p.Series, false, false)
		applyField("characters", p.Character, false, false)
		applyField("tags", p.Tags, true, true)

		if strings.TrimSpace(p.Q) != "" {
			for _, grp := range ParseOrGroups(p.Q) {
				var orSQL []string
				for _, tok := range grp {
					neg, ns, val := NormalizeTagTerm(tok)
					if val == "" && ns == "" {
						continue
					}
					var expr string
					switch {
					case ns == "favorite" && val == "artists":
						var favSQL []string
						for _, ft := range p.FavoriteArtistTags {
							_, fns, fval := NormalizeTagTerm(ft)
							if fns == "artist" && fval != "" {
								favSQL = append(favSQL, "artists LIKE ?")
								params = append(params, "%|"+fval+"|%")
							} else if fns == "group" && fval != "" {
								favSQL = append(favSQL, "groups LIKE ?")
								params = append(params, "%|"+fval+"|%")
							}
						}
						if len(favSQL) > 0 {
							expr = "(" + strings.Join(favSQL, " OR ") + ")"
						} else {
							expr = "0=1"
						}
					case ns == "artist":
						expr = "artists LIKE ?"
						params = append(params, "%"+val+"%")
					case ns == "group":
						expr = "groups LIKE ?"
						params = append(params, "%"+val+"%")
					case ns == "series":
						expr = "series LIKE ?"
						params = append(params, "%"+val+"%")
					case ns == "character":
						expr = "characters LIKE ?"
						params = append(params, "%"+val+"%")
					case ns == "type":
						t := val
						if a, ok := typeAliases[t]; ok {
							t = a
						}
						expr = "type = ?"
						params = append(params, t)
					case ns == "language":
						expr = "language = ?"
						params = append(params, val)
					case ns == "female" || ns == "male":
						cands := li.koToEnCandidates(val)
						var parts []string
						for _, c := range cands {
							parts = append(parts, "tags LIKE ?")
							params = append(params, "%|"+ns+":"+c+"|%")
						}
						expr = "(" + strings.Join(parts, " OR ") + ")"
					case ns == "tag":
						cands := li.koToEnCandidates(val)
						var parts []string
						for _, c := range cands {
							parts = append(parts, "(tags LIKE ? OR tags LIKE ? OR tags LIKE ?)")
							params = append(params, "%|"+c+"|%", "%|female:"+c+"|%", "%|male:"+c+"|%")
						}
						expr = "(" + strings.Join(parts, " OR ") + ")"
					default:
						cands := li.koToEnCandidates(val)
						sub := []string{"title_lower LIKE ?", "artists LIKE ?", "groups LIKE ?", "series LIKE ?"}
						params = append(params, "%"+val+"%", "%"+val+"%", "%"+val+"%", "%"+val+"%")
						for _, c := range cands {
							sub = append(sub, "tags LIKE ?")
							params = append(params, "%"+c+"%")
						}
						expr = "(" + strings.Join(sub, " OR ") + ")"
					}
					if neg {
						orSQL = append(orSQL, "NOT "+expr)
					} else {
						orSQL = append(orSQL, expr)
					}
				}
				if len(orSQL) > 0 {
					where = append(where, "("+strings.Join(orSQL, " OR ")+")")
				}
			}
		}
	}

	whereSQL := strings.Join(where, " AND ")
	conn, err := li.openConn()
	if err != nil {
		return map[string]any{
			"total": 0, "page": p.Page, "per_page": p.PerPage, "total_pages": 0,
			"items": []map[string]any{}, "min_id_bound": bounds.MinID, "max_id_bound": bounds.MaxID,
			"index_ready": true, "last_sync_at": bounds.LastSyncAt, "source": p.Source,
		}
	}
	defer conn.Close()

	// Popular sort modes
	if !hasDirect && (p.Sort == "popular_today" || p.Sort == "popular_week" || p.Sort == "popular_month" || p.Sort == "popular_year") {
		langNZ := strings.ToLower(strings.TrimSpace(p.Language))
		if langNZ == "" {
			langNZ = "all"
		}
		popIDs, _ := client.FetchNozomi(ctx, "all", "index", langNZ, p.Sort, false, false)
		baseWhereCount := 1
		if p.Language != "" && strings.ToLower(p.Language) != "all" {
			baseWhereCount = 2
		}
		var ordered []int
		if p.OwnedFilter == "hide" || p.OwnedFilter == "only" || len(where) > baseWhereCount {
			matched := make(map[int32]struct{})
			if rows, err := conn.Query("SELECT id FROM galleries WHERE "+whereSQL, params...); err == nil {
				for rows.Next() {
					var id int32
					if rows.Scan(&id) == nil {
						matched[id] = struct{}{}
					}
				}
				_ = rows.Close()
			}
			for _, id := range popIDs {
				if _, ok := matched[id]; ok {
					ordered = append(ordered, int(id))
				}
			}
		} else {
			ordered = make([]int, len(popIDs))
			for i, id := range popIDs {
				ordered[i] = int(id)
			}
		}
		if p.OwnedIDs != nil && (p.OwnedFilter == "hide" || p.OwnedFilter == "only") {
			filtered := ordered[:0]
			for _, g := range ordered {
				_, owned := p.OwnedIDs[g]
				if (p.OwnedFilter == "hide" && !owned) || (p.OwnedFilter == "only" && owned) {
					filtered = append(filtered, g)
				}
			}
			ordered = filtered
		}
		total := len(ordered)
		start := (p.Page - 1) * p.PerPage
		if start > total {
			start = total
		}
		end := start + p.PerPage
		if end > total {
			end = total
		}
		pageIDs := ordered[start:end]
		items := li.fetchRowsByIDsOrdered(conn, pageIDs)
		totalPages := 0
		if total > 0 {
			totalPages = (total + p.PerPage - 1) / p.PerPage
		}
		return map[string]any{
			"total": total, "page": p.Page, "per_page": p.PerPage, "total_pages": totalPages,
			"items": items, "min_id_bound": bounds.MinID, "max_id_bound": bounds.MaxID,
			"index_ready": true, "last_sync_at": bounds.LastSyncAt, "source": p.Source,
		}
	}

	orderSQL := "id DESC"
	switch p.Sort {
	case "date_published":
		orderSQL = "date_ts DESC, id DESC"
	case "oldest":
		orderSQL = "id ASC"
	case "random":
		orderSQL = "RANDOM()"
	}

	var total int
	var items []map[string]any

	if p.OwnedIDs != nil && (p.OwnedFilter == "hide" || p.OwnedFilter == "only") {
		if p.OwnedFilter == "only" && len(p.OwnedIDs) == 0 {
			total = 0
			items = []map[string]any{}
		} else {
			var matched []int
			if rows, err := conn.Query("SELECT id FROM galleries WHERE "+whereSQL+" ORDER BY "+orderSQL, params...); err == nil {
				for rows.Next() {
					var id int
					if rows.Scan(&id) == nil {
						_, owned := p.OwnedIDs[id]
						if (p.OwnedFilter == "hide" && !owned) || (p.OwnedFilter == "only" && owned) {
							matched = append(matched, id)
						}
					}
				}
				_ = rows.Close()
			}
			total = len(matched)
			start := (p.Page - 1) * p.PerPage
			if start > total {
				start = total
			}
			end := start + p.PerPage
			if end > total {
				end = total
			}
			items = li.fetchRowsByIDsOrdered(conn, matched[start:end])
		}
	} else {
		_ = conn.QueryRow("SELECT COUNT(*) FROM galleries WHERE "+whereSQL, params...).Scan(&total)
		offset := (p.Page - 1) * p.PerPage
		qArgs := append(append([]any(nil), params...), p.PerPage, offset)
		items = []map[string]any{}
		if rows, err := conn.Query("SELECT "+galleryCols+" FROM galleries WHERE "+whereSQL+" ORDER BY "+orderSQL+" LIMIT ? OFFSET ?", qArgs...); err == nil {
			for rows.Next() {
				if m, err := li.scanGalleryRow(rows.Scan); err == nil {
					items = append(items, m)
				}
			}
			_ = rows.Close()
		}
	}

	totalPages := 0
	if total > 0 {
		totalPages = (total + p.PerPage - 1) / p.PerPage
	}
	return map[string]any{
		"total": total, "page": p.Page, "per_page": p.PerPage, "total_pages": totalPages,
		"items": items, "min_id_bound": bounds.MinID, "max_id_bound": bounds.MaxID,
		"index_ready": true, "last_sync_at": bounds.LastSyncAt, "source": p.Source,
	}
}

func (li *LocalIndex) fetchRowsByIDsOrdered(conn *sql.DB, ids []int) []map[string]any {
	if len(ids) == 0 {
		return []map[string]any{}
	}
	ph := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args[i] = id
	}
	rmap := make(map[int]map[string]any, len(ids))
	if rows, err := conn.Query("SELECT "+galleryCols+" FROM galleries WHERE id IN ("+strings.Join(ph, ",")+")", args...); err == nil {
		for rows.Next() {
			if m, err := li.scanGalleryRow(rows.Scan); err == nil {
				if id, ok := m["id"].(int); ok {
					rmap[id] = m
				}
			}
		}
		_ = rows.Close()
	}
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		if m, ok := rmap[id]; ok {
			out = append(out, m)
		}
	}
	return out
}
