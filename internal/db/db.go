package db

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/pbkdf2"

	"hitomi-docker/internal/config"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    username TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS favorites (
    gallery_id INTEGER PRIMARY KEY,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS favorite_tags (
    tag TEXT PRIMARY KEY,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS read_later (
    gallery_id INTEGER PRIMARY KEY,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS history (
    gallery_id INTEGER PRIMARY KEY,
    last_page INTEGER NOT NULL DEFAULT 0,
    total_pages INTEGER NOT NULL DEFAULT 0,
    viewed_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS downloads (
    gallery_id INTEGER PRIMARY KEY,
    title TEXT NOT NULL DEFAULT '',
    folder_name TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'queued',
    total_files INTEGER NOT NULL DEFAULT 0,
    done_files INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ad_hashes (
    md5 TEXT PRIMARY KEY,
    note TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS move_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    folder_name TEXT NOT NULL,
    gallery_id INTEGER,
    final_zip_name TEXT NOT NULL DEFAULT '',
    file_count INTEGER NOT NULL DEFAULT 0,
    removed_ads INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS search_presets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    field TEXT NOT NULL,
    name TEXT NOT NULL,
    value TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS lrr_archives (
    arcid TEXT PRIMARY KEY,
    filename TEXT NOT NULL,
    gallery_id INTEGER,
    title TEXT NOT NULL,
    tags TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL DEFAULT '',
    pagecount INTEGER NOT NULL DEFAULT 0,
    progress INTEGER NOT NULL DEFAULT 0,
    isnew INTEGER NOT NULL DEFAULT 0,
    date_added INTEGER NOT NULL DEFAULT 0,
    lastread INTEGER NOT NULL DEFAULT 0,
    thumbhash TEXT NOT NULL DEFAULT '',
    toc_json TEXT NOT NULL DEFAULT '[]',
    file_size INTEGER NOT NULL DEFAULT 0,
    file_mtime INTEGER NOT NULL DEFAULT 0,
    first_image_sha512 TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_lrr_gallery_id ON lrr_archives(gallery_id);
CREATE INDEX IF NOT EXISTS idx_lrr_date_added ON lrr_archives(date_added DESC);
CREATE INDEX IF NOT EXISTS idx_lrr_lastread ON lrr_archives(lastread DESC);
CREATE INDEX IF NOT EXISTS idx_lrr_filename ON lrr_archives(filename);

CREATE TABLE IF NOT EXISTS lrr_categories (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    search TEXT NOT NULL DEFAULT '',
    archives_json TEXT NOT NULL DEFAULT '[]',
    pinned INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL DEFAULT 0
);
`

func HashPassword(password string) string {
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	dk := pbkdf2.Key([]byte(password), salt, 200000, 32, sha256.New)
	return fmt.Sprintf("pbkdf2_sha256$200000$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(dk))
}

func VerifyPassword(password, stored string) bool {
	parts := strings.SplitN(stored, "$", 4)
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iters, err := strconv.Atoi(parts[1])
	if err != nil || iters <= 0 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[3])
	if err != nil {
		return false
	}
	dk := pbkdf2.Key([]byte(password), salt, iters, len(expected), sha256.New)
	return subtle.ConstantTimeCompare(dk, expected) == 1
}

func RandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func RandomURLSafe(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
}

type SearchPreset struct {
	ID        int64  `json:"id"`
	Field     string `json:"field"`
	Name      string `json:"name"`
	Value     string `json:"value"`
	IsDefault int    `json:"is_default"`
	CreatedAt int64  `json:"created_at"`
}

type AdHash struct {
	MD5       string `json:"md5"`
	Note      string `json:"note"`
	CreatedAt int64  `json:"created_at"`
}

type HistoryRow struct {
	GalleryID  int   `json:"gallery_id"`
	LastPage   int   `json:"last_page"`
	TotalPages int   `json:"total_pages"`
	ViewedAt   int64 `json:"viewed_at"`
}

type DownloadRow struct {
	GalleryID    int    `json:"gallery_id"`
	Title        string `json:"title"`
	FolderName   string `json:"folder_name"`
	Status       string `json:"status"`
	TotalFiles   int    `json:"total_files"`
	DoneFiles    int    `json:"done_files"`
	ErrorMessage string `json:"error_message"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

type MoveLogRow struct {
	ID           int64  `json:"id"`
	FolderName   string `json:"folder_name"`
	GalleryID    *int   `json:"gallery_id"`
	FinalZipName string `json:"final_zip_name"`
	FileCount    int    `json:"file_count"`
	RemovedAds   int    `json:"removed_ads"`
	Status       string `json:"status"`
	Message      string `json:"message"`
	CreatedAt    int64  `json:"created_at"`
}

type LRRArchive struct {
	ArcID            string `json:"arcid"`
	Filename         string `json:"filename"`
	GalleryID        *int   `json:"gallery_id"`
	Title            string `json:"title"`
	Tags             string `json:"tags"`
	Summary          string `json:"summary"`
	PageCount        int    `json:"pagecount"`
	Progress         int    `json:"progress"`
	IsNew            int    `json:"isnew"`
	DateAdded        int64  `json:"date_added"`
	LastRead         int64  `json:"lastread"`
	ThumbHash        string `json:"thumbhash"`
	TocJSON          string `json:"toc_json"`
	FileSize         int64  `json:"file_size"`
	FileMtime        int64  `json:"file_mtime"`
	FirstImageSHA512 string `json:"first_image_sha512"`
}

type LRRCategory struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Search       string   `json:"search"`
	ArchivesJSON string   `json:"archives_json"`
	Archives     []string `json:"archives"`
	Pinned       int      `json:"pinned"`
	CreatedAt    int64    `json:"created_at"`
}

type Database struct {
	mu              sync.Mutex
	cfg             *config.Config
	db              *sql.DB
	defaultSettings map[string]string
}

func New(cfg *config.Config) *Database {
	defaults := map[string]string{
		"default_language":      cfg.DefaultLanguage,
		"include_artist_prefix": "true",
		"use_japanese_title":    "false",
		"skip_duplicates":       "true",
		"reader_mode":           "webtoon",
		"webtoon_scroll_mode":   "smooth",
		"view_mode":             "card",
		"download_format":       "webp",
		"lanraragi_url":         "",
		"lanraragi_api_key":     "",
		"auto_index_sync":       "true",
		"default_exclude_tags":  "",
		"show_preview":          "true",
		"show_tags":             "true",
		"translate_tags":        "true",
		"exclude_webtoon":       "false",
		"lrr_api_key":           "",
		"lrr_view_mode":         "table",
		"saved_search_filters":  "{}",
		"saved_lrr_filters":     "{}",
		"auth_secret":           "",
		"download_concurrency":  strconv.Itoa(cfg.DownloadConcurrency),
		"zip_workers":           strconv.Itoa(cfg.ZipWorkers),
		"index_sync_interval":   strconv.Itoa(cfg.IndexSyncIntervalSeconds),
	}
	return &Database{
		cfg:             cfg,
		defaultSettings: defaults,
	}
}

func (d *Database) Init() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(d.cfg.DBPath), 0o755); err != nil {
		return err
	}
	dsn := fmt.Sprintf("file:%s?_busy_timeout=30000&_journal_mode=WAL&_foreign_keys=ON&_synchronous=NORMAL", d.cfg.DBPath)
	conn, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return err
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	// Keep SQLite memory footprint tiny
	_, _ = conn.Exec("PRAGMA cache_size=-2000")
	_, _ = conn.Exec("PRAGMA mmap_size=0")
	_, _ = conn.Exec("PRAGMA temp_store=FILE")

	if _, err := conn.Exec(schemaSQL); err != nil {
		_ = conn.Close()
		return err
	}

	// Idempotent migration for first_image_sha512
	hasCol := false
	if rows, err := conn.Query("PRAGMA table_info(lrr_archives)"); err == nil {
		for rows.Next() {
			var cid int
			var name, ctype string
			var notnull int
			var dflt sql.NullString
			var pk int
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == "first_image_sha512" {
				hasCol = true
			}
		}
		_ = rows.Close()
	}
	if !hasCol {
		_, _ = conn.Exec("ALTER TABLE lrr_archives ADD COLUMN first_image_sha512 TEXT NOT NULL DEFAULT ''")
	}
	_, _ = conn.Exec("CREATE INDEX IF NOT EXISTS idx_lrr_first_sha512 ON lrr_archives(first_image_sha512)")

	// Seed default settings
	for k, v := range d.defaultSettings {
		_, _ = conn.Exec("INSERT OR IGNORE INTO settings (key, value) VALUES (?, ?)", k, v)
	}

	// Ensure auth_secret
	var curSec string
	_ = conn.QueryRow("SELECT value FROM settings WHERE key = 'auth_secret'").Scan(&curSec)
	if d.cfg.AuthSecret != "" {
		_, _ = conn.Exec("INSERT INTO settings (key, value) VALUES ('auth_secret', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", d.cfg.AuthSecret)
	} else if curSec == "" {
		_, _ = conn.Exec("INSERT INTO settings (key, value) VALUES ('auth_secret', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", RandomHex(32))
	}

	// Ensure lrr_api_key
	var curKey string
	_ = conn.QueryRow("SELECT value FROM settings WHERE key = 'lrr_api_key'").Scan(&curKey)
	if d.cfg.LRRAPIKey != "" {
		_, _ = conn.Exec("INSERT INTO settings (key, value) VALUES ('lrr_api_key', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", d.cfg.LRRAPIKey)
	} else if curKey == "" {
		_, _ = conn.Exec("INSERT INTO settings (key, value) VALUES ('lrr_api_key', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", RandomURLSafe(24))
	}

	now := time.Now().Unix()

	// Seed initial admin if env vars provided and no user exists
	var userCount int
	_ = conn.QueryRow("SELECT COUNT(*) FROM users").Scan(&userCount)
	if userCount == 0 && d.cfg.AdminID != "" && d.cfg.AdminPW != "" {
		_, _ = conn.Exec(
			"INSERT INTO users (username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?)",
			d.cfg.AdminID, HashPassword(d.cfg.AdminPW), now, now,
		)
	}

	_, _ = conn.Exec("UPDATE downloads SET status = 'failed', error_message = '서버 재시작으로 중단됨' WHERE status = 'downloading'")
	_, _ = conn.Exec("DELETE FROM sessions WHERE expires_at < ?", now)

	d.db = conn
	return nil
}

func (d *Database) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.db != nil {
		err := d.db.Close()
		d.db = nil
		return err
	}
	return nil
}

func (d *Database) ShrinkMemory() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.db != nil {
		_, _ = d.db.Exec("PRAGMA shrink_memory")
	}
}

// --- Settings ---

func (d *Database) GetSettings() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]string, len(d.defaultSettings))
	for k, v := range d.defaultSettings {
		out[k] = v
	}
	rows, err := d.db.Query("SELECT key, value FROM settings")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err == nil {
			out[k] = v
		}
	}
	return out
}

func (d *Database) GetSetting(key, def string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var val string
	err := d.db.QueryRow("SELECT value FROM settings WHERE key = ?", key).Scan(&val)
	if err == nil {
		return val
	}
	if dv, ok := d.defaultSettings[key]; ok {
		return dv
	}
	return def
}

func (d *Database) SetSettings(updates map[string]string) map[string]string {
	d.mu.Lock()
	tx, err := d.db.Begin()
	if err == nil {
		for k, v := range updates {
			if _, ok := d.defaultSettings[k]; ok {
				_, _ = tx.Exec(
					"INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value",
					k, v,
				)
			}
		}
		_ = tx.Commit()
	}
	d.mu.Unlock()
	return d.GetSettings()
}

func (d *Database) GetAuthSecret() string {
	if d.cfg.AuthSecret != "" {
		return d.cfg.AuthSecret
	}
	sec := d.GetSetting("auth_secret", "")
	if sec == "" {
		sec = RandomHex(32)
		d.SetSettings(map[string]string{"auth_secret": sec})
	}
	return sec
}

func (d *Database) GetLRRAPIKey() string {
	if d.cfg.LRRAPIKey != "" {
		return d.cfg.LRRAPIKey
	}
	return d.GetSetting("lrr_api_key", "")
}

func (d *Database) RegenerateLRRAPIKey() string {
	k := RandomURLSafe(24)
	d.SetSettings(map[string]string{"lrr_api_key": k})
	return k
}

func (d *Database) SetLRRAPIKey(newKey string) string {
	k := strings.TrimSpace(newKey)
	d.SetSettings(map[string]string{"lrr_api_key": k})
	return k
}

// --- Users & Sessions ---

func (d *Database) HasAnyUser() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	var cnt int
	_ = d.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&cnt)
	return cnt > 0
}

func (d *Database) CreateInitialAdmin(username, password string) *User {
	uname := strings.TrimSpace(username)
	if uname == "" || password == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var cnt int
	_ = d.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&cnt)
	if cnt > 0 {
		return nil
	}
	now := time.Now().Unix()
	res, err := d.db.Exec(
		"INSERT INTO users (username, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?)",
		uname, HashPassword(password), now, now,
	)
	if err != nil {
		return nil
	}
	id, _ := res.LastInsertId()
	return &User{ID: id, Username: uname}
}

func (d *Database) GetUserByUsername(username string) *User {
	d.mu.Lock()
	defer d.mu.Unlock()
	var u User
	err := d.db.QueryRow(
		"SELECT id, username, password_hash FROM users WHERE username = ?",
		strings.TrimSpace(username),
	).Scan(&u.ID, &u.Username, &u.PasswordHash)
	if err != nil {
		return nil
	}
	return &u
}

func (d *Database) CreateSessionRecord(tokenHash string, userID int64, expiresAt int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.Exec(
		"INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)",
		tokenHash, userID, time.Now().Unix(), expiresAt,
	)
	return err
}

func (d *Database) GetSessionUser(tokenHash string) *User {
	d.mu.Lock()
	defer d.mu.Unlock()
	var u User
	var expiresAt int64
	err := d.db.QueryRow(`
		SELECT u.id, u.username, s.expires_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?
	`, tokenHash).Scan(&u.ID, &u.Username, &expiresAt)
	if err != nil {
		return nil
	}
	if expiresAt < time.Now().Unix() {
		_, _ = d.db.Exec("DELETE FROM sessions WHERE token_hash = ?", tokenHash)
		return nil
	}
	return &u
}

func (d *Database) DeleteSession(tokenHash string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM sessions WHERE token_hash = ?", tokenHash)
}

func (d *Database) ChangePassword(userID int64, currentPW, newPW, keepTokenHash string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	var stored string
	if err := d.db.QueryRow("SELECT password_hash FROM users WHERE id = ?", userID).Scan(&stored); err != nil {
		return false
	}
	if !VerifyPassword(currentPW, stored) {
		return false
	}
	now := time.Now().Unix()
	_, err := d.db.Exec(
		"UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?",
		HashPassword(newPW), now, userID,
	)
	if err != nil {
		return false
	}
	if keepTokenHash != "" {
		_, _ = d.db.Exec("DELETE FROM sessions WHERE user_id = ? AND token_hash != ?", userID, keepTokenHash)
	}
	return true
}

// --- Search Presets ---

func (d *Database) ListPresets(field string) []SearchPreset {
	d.mu.Lock()
	defer d.mu.Unlock()
	var rows *sql.Rows
	var err error
	if strings.TrimSpace(field) != "" {
		rows, err = d.db.Query(
			"SELECT id, field, name, value, is_default, created_at FROM search_presets WHERE field = ? ORDER BY is_default DESC, id DESC",
			strings.ToLower(strings.TrimSpace(field)),
		)
	} else {
		rows, err = d.db.Query(
			"SELECT id, field, name, value, is_default, created_at FROM search_presets ORDER BY field ASC, is_default DESC, id DESC",
		)
	}
	if err != nil {
		return []SearchPreset{}
	}
	defer rows.Close()
	out := []SearchPreset{}
	for rows.Next() {
		var p SearchPreset
		if err := rows.Scan(&p.ID, &p.Field, &p.Name, &p.Value, &p.IsDefault, &p.CreatedAt); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func (d *Database) AddPreset(field, name, value string, isDefault bool) SearchPreset {
	d.mu.Lock()
	defer d.mu.Unlock()
	fNorm := strings.ToLower(strings.TrimSpace(field))
	now := time.Now().Unix()
	if isDefault {
		_, _ = d.db.Exec("UPDATE search_presets SET is_default = 0 WHERE field = ?", fNorm)
	}
	defInt := 0
	if isDefault {
		defInt = 1
	}
	res, _ := d.db.Exec(
		"INSERT INTO search_presets (field, name, value, is_default, created_at) VALUES (?, ?, ?, ?, ?)",
		fNorm, strings.TrimSpace(name), strings.TrimSpace(value), defInt, now,
	)
	id, _ := res.LastInsertId()
	return SearchPreset{
		ID:        id,
		Field:     fNorm,
		Name:      strings.TrimSpace(name),
		Value:     strings.TrimSpace(value),
		IsDefault: defInt,
		CreatedAt: now,
	}
}

func (d *Database) DeletePreset(presetID int64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("DELETE FROM search_presets WHERE id = ?", presetID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// --- Ad Hashes ---

func (d *Database) GetAdHashSet() map[string]struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]struct{})
	rows, err := d.db.Query("SELECT md5 FROM ad_hashes")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err == nil {
			out[strings.ToLower(h)] = struct{}{}
		}
	}
	return out
}

func (d *Database) ListAdHashes() []AdHash {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []AdHash{}
	rows, err := d.db.Query("SELECT md5, note, created_at FROM ad_hashes ORDER BY created_at DESC, md5 ASC")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a AdHash
		if err := rows.Scan(&a.MD5, &a.Note, &a.CreatedAt); err == nil {
			out = append(out, a)
		}
	}
	return out
}

func (d *Database) AddAdHash(md5Hex, note string) AdHash {
	d.mu.Lock()
	defer d.mu.Unlock()
	m := strings.ToLower(strings.TrimSpace(md5Hex))
	now := time.Now().Unix()
	_, _ = d.db.Exec(`
		INSERT INTO ad_hashes (md5, note, created_at) VALUES (?, ?, ?)
		ON CONFLICT(md5) DO UPDATE SET note = CASE WHEN excluded.note != '' THEN excluded.note ELSE ad_hashes.note END
	`, m, strings.TrimSpace(note), now)
	var a AdHash
	_ = d.db.QueryRow("SELECT md5, note, created_at FROM ad_hashes WHERE md5 = ?", m).Scan(&a.MD5, &a.Note, &a.CreatedAt)
	return a
}

func (d *Database) DeleteAdHash(md5Hex string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("DELETE FROM ad_hashes WHERE md5 = ?", strings.ToLower(strings.TrimSpace(md5Hex)))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// --- Favorites / Favorite Tags / Read Later / History ---

func (d *Database) GetFavoriteIDs() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []int{}
	rows, err := d.db.Query("SELECT gallery_id FROM favorites ORDER BY created_at DESC, gallery_id DESC")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err == nil {
			out = append(out, id)
		}
	}
	return out
}

func (d *Database) GetFavoriteIDSet() map[int]struct{} {
	ids := d.GetFavoriteIDs()
	out := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out
}

func (d *Database) AddFavorite(gid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec(
		"INSERT INTO favorites (gallery_id, created_at) VALUES (?, ?) ON CONFLICT(gallery_id) DO UPDATE SET created_at = excluded.created_at",
		gid, time.Now().Unix(),
	)
}

func (d *Database) RemoveFavorite(gid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM favorites WHERE gallery_id = ?", gid)
}

func (d *Database) ClearFavorites() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("DELETE FROM favorites")
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

func (d *Database) GetFavoriteTags() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []string{}
	rows, err := d.db.Query("SELECT tag FROM favorite_tags ORDER BY created_at DESC, tag ASC")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err == nil {
			out = append(out, t)
		}
	}
	return out
}

func (d *Database) AddFavoriteTag(tag string) {
	t := strings.ToLower(strings.TrimSpace(tag))
	if t == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("INSERT OR IGNORE INTO favorite_tags (tag, created_at) VALUES (?, ?)", t, time.Now().Unix())
}

func (d *Database) RemoveFavoriteTag(tag string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM favorite_tags WHERE tag = ?", strings.ToLower(strings.TrimSpace(tag)))
}

func (d *Database) ImportPupilBackup(favorites []int, favoriteTags []string) (int64, int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().Unix()
	var addedFav, addedTag int64
	tx, err := d.db.Begin()
	if err != nil {
		return 0, 0
	}
	total := len(favorites)
	for idx, gid := range favorites {
		if gid <= 0 {
			continue
		}
		ts := now
		if total < 10000000 {
			ts = now - int64(idx)
		}
		if res, err := tx.Exec("INSERT OR IGNORE INTO favorites (gallery_id, created_at) VALUES (?, ?)", gid, ts); err == nil {
			n, _ := res.RowsAffected()
			addedFav += n
		}
	}
	for _, tag := range favoriteTags {
		t := strings.ToLower(strings.TrimSpace(tag))
		if t == "" {
			continue
		}
		if res, err := tx.Exec("INSERT OR IGNORE INTO favorite_tags (tag, created_at) VALUES (?, ?)", t, now); err == nil {
			n, _ := res.RowsAffected()
			addedTag += n
		}
	}
	_ = tx.Commit()
	return addedFav, addedTag
}

func (d *Database) ExportPupilBackup() map[string]any {
	favs := d.GetFavoriteIDs()
	sort.Sort(sort.Reverse(sort.IntSlice(favs)))
	tags := d.GetFavoriteTags()
	return map[string]any{
		"favorites":     favs,
		"favorite_tags": tags,
	}
}

func (d *Database) GetReadLaterIDs() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []int{}
	rows, err := d.db.Query("SELECT gallery_id FROM read_later ORDER BY created_at DESC, gallery_id DESC")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err == nil {
			out = append(out, id)
		}
	}
	return out
}

func (d *Database) GetReadLaterSet() map[int]struct{} {
	ids := d.GetReadLaterIDs()
	out := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out
}

func (d *Database) AddReadLater(gid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec(
		"INSERT INTO read_later (gallery_id, created_at) VALUES (?, ?) ON CONFLICT(gallery_id) DO UPDATE SET created_at = excluded.created_at",
		gid, time.Now().Unix(),
	)
}

func (d *Database) RemoveReadLater(gid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM read_later WHERE gallery_id = ?", gid)
}

func (d *Database) GetHistory(limit int) []HistoryRow {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []HistoryRow{}
	rows, err := d.db.Query(
		"SELECT gallery_id, last_page, total_pages, viewed_at FROM history ORDER BY viewed_at DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var h HistoryRow
		if err := rows.Scan(&h.GalleryID, &h.LastPage, &h.TotalPages, &h.ViewedAt); err == nil {
			out = append(out, h)
		}
	}
	return out
}

func (d *Database) RecordHistory(gid, lastPage, totalPages int) {
	if lastPage < 0 {
		lastPage = 0
	}
	if totalPages < 0 {
		totalPages = 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec(`
		INSERT INTO history (gallery_id, last_page, total_pages, viewed_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(gallery_id) DO UPDATE SET
			last_page = excluded.last_page,
			total_pages = CASE WHEN excluded.total_pages > 0 THEN excluded.total_pages ELSE history.total_pages END,
			viewed_at = excluded.viewed_at
	`, gid, lastPage, totalPages, time.Now().Unix())
}

func (d *Database) RemoveHistory(gid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM history WHERE gallery_id = ?", gid)
}

func (d *Database) ClearHistory() {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM history")
}

// --- Downloads ---

func (d *Database) UpsertDownload(gid int, title, folderName, status string, totalFiles, doneFiles int, errMsg string) {
	now := time.Now().Unix()
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec(`
		INSERT INTO downloads (gallery_id, title, folder_name, status, total_files, done_files, error_message, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(gallery_id) DO UPDATE SET
			title = CASE WHEN excluded.title != '' THEN excluded.title ELSE downloads.title END,
			folder_name = CASE WHEN excluded.folder_name != '' THEN excluded.folder_name ELSE downloads.folder_name END,
			status = excluded.status,
			total_files = excluded.total_files,
			done_files = excluded.done_files,
			error_message = excluded.error_message,
			updated_at = excluded.updated_at
	`, gid, title, folderName, status, totalFiles, doneFiles, errMsg, now, now)
}

func (d *Database) ListDownloads(limit int) []DownloadRow {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []DownloadRow{}
	rows, err := d.db.Query(
		"SELECT gallery_id, title, folder_name, status, total_files, done_files, error_message, created_at, updated_at FROM downloads ORDER BY updated_at DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r DownloadRow
		if err := rows.Scan(&r.GalleryID, &r.Title, &r.FolderName, &r.Status, &r.TotalFiles, &r.DoneFiles, &r.ErrorMessage, &r.CreatedAt, &r.UpdatedAt); err == nil {
			out = append(out, r)
		}
	}
	return out
}

func (d *Database) GetDownloadMap() map[int]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[int]string)
	rows, err := d.db.Query("SELECT gallery_id, status FROM downloads")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var gid int
		var st string
		if err := rows.Scan(&gid, &st); err == nil {
			out[gid] = st
		}
	}
	return out
}

func (d *Database) DeleteDownload(gid int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec("DELETE FROM downloads WHERE gallery_id = ?", gid)
}

func (d *Database) ClearFinishedDownloads(statuses []string) int64 {
	if len(statuses) == 0 {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	ph := make([]string, len(statuses))
	args := make([]any, len(statuses))
	for i, s := range statuses {
		ph[i] = "?"
		args[i] = s
	}
	res, err := d.db.Exec("DELETE FROM downloads WHERE status IN ("+strings.Join(ph, ",")+")", args...)
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

func (d *Database) ListRetryableDownloadIDs() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []int{}
	rows, err := d.db.Query("SELECT gallery_id FROM downloads WHERE status IN ('failed', 'cancelled') ORDER BY updated_at DESC")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var gid int
		if err := rows.Scan(&gid); err == nil {
			out = append(out, gid)
		}
	}
	return out
}

// --- Move Logs ---

func (d *Database) AddMoveLog(folderName string, galleryID *int, finalZipName string, fileCount, removedAds int, status, message string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var gidVal any
	if galleryID != nil {
		gidVal = *galleryID
	}
	_, _ = d.db.Exec(`
		INSERT INTO move_logs (folder_name, gallery_id, final_zip_name, file_count, removed_ads, status, message, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, folderName, gidVal, finalZipName, fileCount, removedAds, status, message, time.Now().Unix())
}

func (d *Database) ListMoveLogs(limit int) []MoveLogRow {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []MoveLogRow{}
	rows, err := d.db.Query(
		"SELECT id, folder_name, gallery_id, final_zip_name, file_count, removed_ads, status, message, created_at FROM move_logs ORDER BY id DESC LIMIT ?",
		limit,
	)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r MoveLogRow
		var gid sql.NullInt64
		if err := rows.Scan(&r.ID, &r.FolderName, &gid, &r.FinalZipName, &r.FileCount, &r.RemovedAds, &r.Status, &r.Message, &r.CreatedAt); err == nil {
			if gid.Valid {
				v := int(gid.Int64)
				r.GalleryID = &v
			}
			out = append(out, r)
		}
	}
	return out
}

func (d *Database) ClearMoveLogs() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("DELETE FROM move_logs")
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

// --- LANraragi Archives ---

func scanLRRArchive(scan func(dest ...any) error) (LRRArchive, error) {
	var a LRRArchive
	var gid sql.NullInt64
	err := scan(
		&a.ArcID, &a.Filename, &gid, &a.Title, &a.Tags, &a.Summary,
		&a.PageCount, &a.Progress, &a.IsNew, &a.DateAdded, &a.LastRead,
		&a.ThumbHash, &a.TocJSON, &a.FileSize, &a.FileMtime, &a.FirstImageSHA512,
	)
	if err == nil && gid.Valid {
		v := int(gid.Int64)
		a.GalleryID = &v
	}
	return a, err
}

const lrrSelectCols = `arcid, filename, gallery_id, title, tags, summary, pagecount, progress, isnew, date_added, lastread, thumbhash, toc_json, file_size, file_mtime, first_image_sha512`

func (d *Database) CountLRRArchives() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	var cnt int
	_ = d.db.QueryRow("SELECT COUNT(*) FROM lrr_archives").Scan(&cnt)
	return cnt
}

func (d *Database) GetLRRArchive(arcid string) *LRRArchive {
	d.mu.Lock()
	defer d.mu.Unlock()
	row := d.db.QueryRow("SELECT "+lrrSelectCols+" FROM lrr_archives WHERE arcid = ?", arcid)
	a, err := scanLRRArchive(row.Scan)
	if err != nil {
		return nil
	}
	return &a
}

func (d *Database) GetAllLRRArchives() []LRRArchive {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []LRRArchive{}
	rows, err := d.db.Query("SELECT " + lrrSelectCols + " FROM lrr_archives")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		if a, err := scanLRRArchive(rows.Scan); err == nil {
			out = append(out, a)
		}
	}
	return out
}

const upsertLRRSQL = `
INSERT INTO lrr_archives (
	arcid, filename, gallery_id, title, tags, summary,
	pagecount, progress, isnew, date_added, lastread,
	thumbhash, toc_json, file_size, file_mtime, first_image_sha512
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(arcid) DO UPDATE SET
	filename = excluded.filename,
	gallery_id = COALESCE(excluded.gallery_id, lrr_archives.gallery_id),
	title = excluded.title,
	tags = excluded.tags,
	summary = excluded.summary,
	pagecount = CASE WHEN excluded.pagecount > 0 THEN excluded.pagecount ELSE lrr_archives.pagecount END,
	date_added = CASE WHEN excluded.date_added > 0 THEN excluded.date_added ELSE lrr_archives.date_added END,
	thumbhash = CASE WHEN excluded.thumbhash != '' THEN excluded.thumbhash ELSE lrr_archives.thumbhash END,
	toc_json = excluded.toc_json,
	file_size = CASE WHEN excluded.file_size > 0 THEN excluded.file_size ELSE lrr_archives.file_size END,
	file_mtime = CASE WHEN excluded.file_mtime > 0 THEN excluded.file_mtime ELSE lrr_archives.file_mtime END,
	first_image_sha512 = CASE WHEN excluded.first_image_sha512 != '' THEN excluded.first_image_sha512 ELSE lrr_archives.first_image_sha512 END
`

func lrrArgs(it LRRArchive) []any {
	var gid any
	if it.GalleryID != nil {
		gid = *it.GalleryID
	}
	toc := it.TocJSON
	if toc == "" {
		toc = "[]"
	}
	return []any{
		it.ArcID, it.Filename, gid, it.Title, it.Tags, it.Summary,
		it.PageCount, it.Progress, it.IsNew, it.DateAdded, it.LastRead,
		it.ThumbHash, toc, it.FileSize, it.FileMtime, it.FirstImageSHA512,
	}
}

func (d *Database) UpsertLRRArchive(item LRRArchive) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.db.Exec(upsertLRRSQL, lrrArgs(item)...)
}

func (d *Database) BulkUpsertLRRArchives(items []LRRArchive) {
	if len(items) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare(upsertLRRSQL)
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for _, it := range items {
		_, _ = stmt.Exec(lrrArgs(it)...)
	}
	_ = stmt.Close()
	_ = tx.Commit()
}

func (d *Database) BulkSetLRRFirstImageSHA512(pairs [][2]string) {
	if len(pairs) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare("UPDATE lrr_archives SET first_image_sha512 = ? WHERE arcid = ?")
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for _, p := range pairs {
		_, _ = stmt.Exec(p[0], p[1])
	}
	_ = stmt.Close()
	_ = tx.Commit()
}

type UnhashedArchive struct {
	ArcID    string
	Filename string
}

func (d *Database) GetUnhashedLRRArchives(force bool) []UnhashedArchive {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := "SELECT arcid, filename FROM lrr_archives WHERE first_image_sha512 = ''"
	if force {
		q = "SELECT arcid, filename FROM lrr_archives"
	}
	rows, err := d.db.Query(q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []UnhashedArchive
	for rows.Next() {
		var u UnhashedArchive
		if err := rows.Scan(&u.ArcID, &u.Filename); err == nil {
			out = append(out, u)
		}
	}
	return out
}

func (d *Database) GetLRRHashStats() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	var total, hashed, dupGroups int
	_ = d.db.QueryRow("SELECT COUNT(*) FROM lrr_archives").Scan(&total)
	_ = d.db.QueryRow("SELECT COUNT(*) FROM lrr_archives WHERE first_image_sha512 != ''").Scan(&hashed)
	_ = d.db.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT first_image_sha512 FROM lrr_archives
			WHERE first_image_sha512 != ''
			GROUP BY first_image_sha512 HAVING COUNT(*) >= 2
		)
	`).Scan(&dupGroups)
	unhashed := total - hashed
	if unhashed < 0 {
		unhashed = 0
	}
	return map[string]int{
		"total":            total,
		"hashed":           hashed,
		"unhashed":         unhashed,
		"duplicate_groups": dupGroups,
	}
}

func (d *Database) GetLRRHashDuplicates() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.db.Query(`
		SELECT first_image_sha512, COUNT(*) AS cnt
		FROM lrr_archives WHERE first_image_sha512 != ''
		GROUP BY first_image_sha512 HAVING COUNT(*) >= 2
		ORDER BY cnt DESC, first_image_sha512 ASC
	`)
	if err != nil {
		return []map[string]any{}
	}
	type shaCnt struct {
		sha string
		cnt int
	}
	var groups []shaCnt
	for rows.Next() {
		var sc shaCnt
		if err := rows.Scan(&sc.sha, &sc.cnt); err == nil {
			groups = append(groups, sc)
		}
	}
	_ = rows.Close()

	out := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		arows, err := d.db.Query(`
			SELECT arcid, filename, gallery_id, title, pagecount, file_size, date_added
			FROM lrr_archives WHERE first_image_sha512 = ?
			ORDER BY filename ASC
		`, g.sha)
		if err != nil {
			continue
		}
		arcs := []map[string]any{}
		for arows.Next() {
			var arcid, fname, title string
			var gid sql.NullInt64
			var pc int
			var fsize, da int64
			if err := arows.Scan(&arcid, &fname, &gid, &title, &pc, &fsize, &da); err == nil {
				var gidVal any
				if gid.Valid {
					gidVal = int(gid.Int64)
				}
				arcs = append(arcs, map[string]any{
					"arcid":      arcid,
					"filename":   fname,
					"gallery_id": gidVal,
					"title":      title,
					"pagecount":  pc,
					"file_size":  fsize,
					"date_added": da,
				})
			}
		}
		_ = arows.Close()
		out = append(out, map[string]any{
			"sha512":   g.sha,
			"count":    g.cnt,
			"archives": arcs,
		})
	}
	return out
}

func (d *Database) FindLRRArchivesBySHA512(sha512Hex string) []map[string]any {
	h := strings.ToLower(strings.TrimSpace(sha512Hex))
	if h == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, err := d.db.Query(`
		SELECT arcid, filename, gallery_id, title, pagecount, file_size
		FROM lrr_archives WHERE first_image_sha512 = ? ORDER BY filename ASC
	`, h)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var arcid, fname, title string
		var gid sql.NullInt64
		var pc int
		var fsize int64
		if err := rows.Scan(&arcid, &fname, &gid, &title, &pc, &fsize); err == nil {
			var gidVal any
			if gid.Valid {
				gidVal = int(gid.Int64)
			}
			out = append(out, map[string]any{
				"arcid":      arcid,
				"filename":   fname,
				"gallery_id": gidVal,
				"title":      title,
				"pagecount":  pc,
				"file_size":  fsize,
			})
		}
	}
	return out
}

func (d *Database) UpdateLRRMetadata(arcid string, title, tags, summary *string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	var curTitle, curTags, curSummary string
	if err := d.db.QueryRow("SELECT title, tags, summary FROM lrr_archives WHERE arcid = ?", arcid).Scan(&curTitle, &curTags, &curSummary); err != nil {
		return false
	}
	if title != nil {
		curTitle = *title
	}
	if tags != nil {
		curTags = *tags
	}
	if summary != nil {
		curSummary = *summary
	}
	_, err := d.db.Exec("UPDATE lrr_archives SET title = ?, tags = ?, summary = ? WHERE arcid = ?", curTitle, curTags, curSummary, arcid)
	return err == nil
}

func (d *Database) SetLRRIsNew(arcid string, isnew int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	v := 0
	if isnew != 0 {
		v = 1
	}
	res, err := d.db.Exec("UPDATE lrr_archives SET isnew = ? WHERE arcid = ?", v, arcid)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (d *Database) ClearAllLRRIsNew() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("UPDATE lrr_archives SET isnew = 0 WHERE isnew != 0")
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

func (d *Database) GetLRRArcIDByGalleryIDs(gids []int) map[int]string {
	out := make(map[int]string)
	if len(gids) == 0 {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := 0; i < len(gids); i += 500 {
		end := i + 500
		if end > len(gids) {
			end = len(gids)
		}
		chunk := gids[i:end]
		ph := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for j, g := range chunk {
			ph[j] = "?"
			args[j] = g
		}
		rows, err := d.db.Query(
			"SELECT gallery_id, arcid FROM lrr_archives WHERE gallery_id IN ("+strings.Join(ph, ",")+") ORDER BY date_added DESC",
			args...,
		)
		if err != nil {
			continue
		}
		for rows.Next() {
			var gid int
			var arcid string
			if err := rows.Scan(&gid, &arcid); err == nil {
				if _, exists := out[gid]; !exists {
					out[gid] = arcid
				}
			}
		}
		_ = rows.Close()
	}
	return out
}

func (d *Database) GetLRRArchivesByGalleryIDs(gids []int) map[int]LRRArchive {
	out := make(map[int]LRRArchive)
	if len(gids) == 0 {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := 0; i < len(gids); i += 500 {
		end := i + 500
		if end > len(gids) {
			end = len(gids)
		}
		chunk := gids[i:end]
		ph := make([]string, len(chunk))
		args := make([]any, len(chunk))
		for j, g := range chunk {
			ph[j] = "?"
			args[j] = g
		}
		rows, err := d.db.Query(
			"SELECT "+lrrSelectCols+" FROM lrr_archives WHERE gallery_id IN ("+strings.Join(ph, ",")+") ORDER BY date_added DESC",
			args...,
		)
		if err != nil {
			continue
		}
		for rows.Next() {
			if a, err := scanLRRArchive(rows.Scan); err == nil && a.GalleryID != nil {
				if _, exists := out[*a.GalleryID]; !exists {
					out[*a.GalleryID] = a
				}
			}
		}
		_ = rows.Close()
	}
	return out
}

func (d *Database) UpdateLRRProgress(arcid string, page int) bool {
	if page < 0 {
		page = 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec(
		"UPDATE lrr_archives SET progress = ?, lastread = ?, isnew = 0 WHERE arcid = ?",
		page, time.Now().Unix(), arcid,
	)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (d *Database) DeleteLRRArchive(arcid string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("DELETE FROM lrr_archives WHERE arcid = ?", arcid)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (d *Database) DeleteLRRArchivesBulk(arcids []string) {
	if len(arcids) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.Begin()
	if err != nil {
		return
	}
	stmt, err := tx.Prepare("DELETE FROM lrr_archives WHERE arcid = ?")
	if err != nil {
		_ = tx.Rollback()
		return
	}
	for _, a := range arcids {
		_, _ = stmt.Exec(a)
	}
	_ = stmt.Close()
	_ = tx.Commit()
}

// --- LANraragi Categories ---

func (d *Database) ListLRRCategories() []LRRCategory {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []LRRCategory{}
	rows, err := d.db.Query("SELECT id, name, search, archives_json, pinned, created_at FROM lrr_categories ORDER BY pinned DESC, created_at ASC, name ASC")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c LRRCategory
		if err := rows.Scan(&c.ID, &c.Name, &c.Search, &c.ArchivesJSON, &c.Pinned, &c.CreatedAt); err == nil {
			if err := json.Unmarshal([]byte(c.ArchivesJSON), &c.Archives); err != nil || c.Archives == nil {
				c.Archives = []string{}
			}
			out = append(out, c)
		}
	}
	return out
}

func (d *Database) GetLRRCategory(catID string) *LRRCategory {
	d.mu.Lock()
	defer d.mu.Unlock()
	var c LRRCategory
	err := d.db.QueryRow(
		"SELECT id, name, search, archives_json, pinned, created_at FROM lrr_categories WHERE id = ?",
		catID,
	).Scan(&c.ID, &c.Name, &c.Search, &c.ArchivesJSON, &c.Pinned, &c.CreatedAt)
	if err != nil {
		return nil
	}
	if err := json.Unmarshal([]byte(c.ArchivesJSON), &c.Archives); err != nil || c.Archives == nil {
		c.Archives = []string{}
	}
	return &c
}

func (d *Database) UpsertLRRCategory(catID, name, search string, archives []string, pinned int) *LRRCategory {
	if archives == nil {
		archives = []string{}
	}
	b, _ := json.Marshal(archives)
	p := 0
	if pinned != 0 {
		p = 1
	}
	d.mu.Lock()
	_, _ = d.db.Exec(`
		INSERT INTO lrr_categories (id, name, search, archives_json, pinned, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			search = excluded.search,
			archives_json = excluded.archives_json,
			pinned = excluded.pinned
	`, catID, strings.TrimSpace(name), strings.TrimSpace(search), string(b), p, time.Now().Unix())
	d.mu.Unlock()
	return d.GetLRRCategory(catID)
}

func (d *Database) DeleteLRRCategory(catID string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.Exec("DELETE FROM lrr_categories WHERE id = ?", catID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// --- Statistics ---

type kvCount struct {
	Key   string
	Count int
}

func topN(m map[string]int, n int, prefix string) []map[string]any {
	arr := make([]kvCount, 0, len(m))
	for k, v := range m {
		arr = append(arr, kvCount{Key: k, Count: v})
	}
	sort.Slice(arr, func(i, j int) bool {
		if arr[i].Count != arr[j].Count {
			return arr[i].Count > arr[j].Count
		}
		return arr[i].Key < arr[j].Key
	})
	if len(arr) > n {
		arr = arr[:n]
	}
	out := make([]map[string]any, 0, len(arr))
	for _, kv := range arr {
		flt := kv.Key
		if prefix != "" {
			flt = prefix + kv.Key
		}
		out = append(out, map[string]any{
			"name":   kv.Key,
			"count":  kv.Count,
			"filter": flt,
		})
	}
	return out
}

func (d *Database) GetStats() map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()

	var totalArcs, totalPages, completed, inProgress, isNew, totalPagesRead, hashed int
	var totalBytes int64
	_ = d.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(pagecount), 0),
			COALESCE(SUM(file_size), 0),
			COALESCE(SUM(CASE WHEN progress > 0 AND pagecount > 0 AND progress >= pagecount THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN progress > 0 AND (pagecount = 0 OR progress < pagecount) THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN isnew = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(progress), 0),
			COALESCE(SUM(CASE WHEN first_image_sha512 != '' THEN 1 ELSE 0 END), 0)
		FROM lrr_archives
	`).Scan(&totalArcs, &totalPages, &totalBytes, &completed, &inProgress, &isNew, &totalPagesRead, &hashed)

	dlByStatus := make(map[string]int)
	if rows, err := d.db.Query("SELECT status, COUNT(*) FROM downloads GROUP BY status"); err == nil {
		for rows.Next() {
			var st string
			var cnt int
			if err := rows.Scan(&st, &cnt); err == nil {
				dlByStatus[st] = cnt
			}
		}
		_ = rows.Close()
	}

	var totalMoves, movedOK, skippedDup, removedAds int
	_ = d.db.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'moved' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'skipped_duplicate' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(removed_ads), 0)
		FROM move_logs
	`).Scan(&totalMoves, &movedOK, &skippedDup, &removedAds)

	var favCnt, favTagCnt, rlCnt, histCnt, adHashCnt, catCnt, dupGroups int
	_ = d.db.QueryRow("SELECT COUNT(*) FROM favorites").Scan(&favCnt)
	_ = d.db.QueryRow("SELECT COUNT(*) FROM favorite_tags").Scan(&favTagCnt)
	_ = d.db.QueryRow("SELECT COUNT(*) FROM read_later").Scan(&rlCnt)
	_ = d.db.QueryRow("SELECT COUNT(*) FROM history").Scan(&histCnt)
	_ = d.db.QueryRow("SELECT COUNT(*) FROM ad_hashes").Scan(&adHashCnt)
	_ = d.db.QueryRow("SELECT COUNT(*) FROM lrr_categories").Scan(&catCnt)
	_ = d.db.QueryRow(`
		SELECT COUNT(*) FROM (
			SELECT first_image_sha512 FROM lrr_archives
			WHERE first_image_sha512 != ''
			GROUP BY first_image_sha512 HAVING COUNT(*) >= 2
		)
	`).Scan(&dupGroups)

	artists := make(map[string]int)
	groups := make(map[string]int)
	parodies := make(map[string]int)
	tags := make(map[string]int)
	types := make(map[string]int)
	languages := make(map[string]int)
	monthly := make(map[string]int)
	buckets := [5]int{}

	if rows, err := d.db.Query("SELECT tags, pagecount, date_added FROM lrr_archives"); err == nil {
		for rows.Next() {
			var rawTags string
			var pc int
			var da int64
			if err := rows.Scan(&rawTags, &pc, &da); err != nil {
				continue
			}
			if pc > 0 {
				switch {
				case pc <= 20:
					buckets[0]++
				case pc <= 50:
					buckets[1]++
				case pc <= 100:
					buckets[2]++
				case pc <= 200:
					buckets[3]++
				default:
					buckets[4]++
				}
			}
			if da > 0 {
				ym := time.Unix(da, 0).Format("2006-01")
				monthly[ym]++
			}
			if rawTags == "" {
				continue
			}
			for _, part := range strings.Split(rawTags, ",") {
				t := strings.TrimSpace(part)
				if t == "" {
					continue
				}
				tl := strings.ToLower(t)
				if strings.HasPrefix(tl, "date_added:") || strings.HasPrefix(tl, "pages:") || strings.HasPrefix(tl, "source:") {
					continue
				}
				switch {
				case strings.HasPrefix(tl, "artist:"):
					if v := strings.TrimSpace(t[7:]); v != "" {
						artists[v]++
					}
				case strings.HasPrefix(tl, "group:"):
					if v := strings.TrimSpace(t[6:]); v != "" {
						groups[v]++
					}
				case strings.HasPrefix(tl, "parody:"):
					if v := strings.TrimSpace(t[7:]); v != "" {
						parodies[v]++
					}
				case strings.HasPrefix(tl, "type:"):
					if v := strings.TrimSpace(t[5:]); v != "" {
						types[v]++
					}
				case strings.HasPrefix(tl, "language:"):
					if v := strings.TrimSpace(t[9:]); v != "" {
						languages[v]++
					}
				case strings.HasPrefix(tl, "character:"):
					continue
				default:
					tags[t]++
				}
			}
		}
		_ = rows.Close()
	}

	months := make([]string, 0, len(monthly))
	for m := range monthly {
		months = append(months, m)
	}
	sort.Strings(months)
	if len(months) > 12 {
		months = months[len(months)-12:]
	}
	monthlyOut := make([]map[string]any, 0, len(months))
	for _, m := range months {
		monthlyOut = append(monthlyOut, map[string]any{"month": m, "count": monthly[m]})
	}

	dlTotal := 0
	for _, v := range dlByStatus {
		dlTotal += v
	}

	avgPages := 0.0
	if totalArcs > 0 {
		avgPages = math.Round(float64(totalPages)/float64(totalArcs)*10) / 10
	}

	return map[string]any{
		"library": map[string]any{
			"total":                 totalArcs,
			"total_pages":           totalPages,
			"avg_pages":             avgPages,
			"total_bytes":           totalBytes,
			"completed":             completed,
			"in_progress":           inProgress,
			"is_new":                isNew,
			"total_pages_read":      totalPagesRead,
			"hashed":                hashed,
			"hash_duplicate_groups": dupGroups,
			"categories":            catCnt,
		},
		"activity": map[string]any{
			"favorites":     favCnt,
			"favorite_tags": favTagCnt,
			"read_later":    rlCnt,
			"history":       histCnt,
			"ad_hashes":     adHashCnt,
		},
		"downloads": map[string]any{
			"by_status": dlByStatus,
			"total":     dlTotal,
			"active":    dlByStatus["queued"] + dlByStatus["downloading"],
			"completed": dlByStatus["completed"] + dlByStatus["moved"],
			"failed":    dlByStatus["failed"] + dlByStatus["cancelled"],
		},
		"moves": map[string]any{
			"total":             totalMoves,
			"moved":             movedOK,
			"skipped_duplicate": skippedDup,
			"removed_ads":       removedAds,
		},
		"top_artists":   topN(artists, 15, "artist:"),
		"top_groups":    topN(groups, 10, "group:"),
		"top_parodies":  topN(parodies, 15, "parody:"),
		"top_tags":      topN(tags, 20, ""),
		"types":         topN(types, 10, "type:"),
		"languages":     topN(languages, 10, "language:"),
		"monthly_added": monthlyOut,
		"page_buckets": []map[string]any{
			{"label": "1 ~ 20p", "count": buckets[0]},
			{"label": "21 ~ 50p", "count": buckets[1]},
			{"label": "51 ~ 100p", "count": buckets[2]},
			{"label": "101 ~ 200p", "count": buckets[3]},
			{"label": "201p+", "count": buckets[4]},
		},
	}
}
