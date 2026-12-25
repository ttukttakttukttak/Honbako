package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	AppDir                   string
	DataDir                  string
	StagingDir               string
	LibraryDir               string
	HitomiDataDir            string
	LRRThumbDir              string
	LRRLocalThumbDir         string
	ThumbCacheDir            string
	DBPath                   string
	HitomiIndexDBPath        string
	LRRBackupImportPath      string
	TagsKoPath               string
	StaticDir                string
	AdminID                  string
	AdminPW                  string
	AuthSecret               string
	LRRAPIKey                string
	DefaultLanguage          string
	DownloadConcurrency      int
	DownloadGalleryWorkers   int
	ZipWorkers               int
	ThumbCacheMaxBytes       int64
	IndexSyncIntervalSeconds int
	SessionCookieName        string
	SessionTTLSeconds        int64
	ListenAddr               string

	// Upstream CDN / index host settings (configured via .env or docker-compose.yaml)
	UpstreamDomain         string
	UpstreamTagIndexDomain string
	UpstreamMediaDomain    string
	UpstreamReferer        string
	UpstreamSourceBase     string
}

func envStr(name, def string) string {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	return v
}

func envInt(name string, def int) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if len(paths) > 0 {
		return paths[0]
	}
	return ""
}

func Load() *Config {
	appDir := envStr("APP_DIR", "/app")
	dataDir := envStr("DATA_DIR", "/app/data")
	stagingDir := envStr("STAGING_DIR", "/mnt/staging")
	libraryDir := envStr("LIBRARY_DIR", "/mnt/library")
	hitomiDataDir := envStr("HITOMI_DATA_DIR", "/mnt/hitomi_data")
	lrrThumbDir := envStr("LRR_THUMB_DIR", "/mnt/lrr_thumb")

	defaultLang := strings.ToLower(envStr("DEFAULT_LANGUAGE", "korean"))
	if defaultLang == "" {
		defaultLang = "korean"
	}

	tagsKoPath := envStr("TAGS_KO_PATH", firstExisting(
		filepath.Join(appDir, "app", "data", "tags_ko.json"),
		filepath.Join(appDir, "data", "tags_ko.json"),
		"app/data/tags_ko.json",
	))
	staticDir := envStr("STATIC_DIR", firstExisting(
		filepath.Join(appDir, "app", "static"),
		filepath.Join(appDir, "static"),
		"app/static",
	))

	syncInterval := envInt("INDEX_SYNC_INTERVAL_SECONDS", 3600)
	if syncInterval < 300 {
		syncInterval = 300
	}

	return &Config{
		AppDir:                   appDir,
		DataDir:                  dataDir,
		StagingDir:               stagingDir,
		LibraryDir:               libraryDir,
		HitomiDataDir:            hitomiDataDir,
		LRRThumbDir:              lrrThumbDir,
		LRRLocalThumbDir:         filepath.Join(dataDir, "lrr_thumbs"),
		ThumbCacheDir:            filepath.Join(dataDir, "thumb_cache"),
		DBPath:                   filepath.Join(dataDir, "app.db"),
		HitomiIndexDBPath:        filepath.Join(dataDir, "hitomi_index.db"),
		LRRBackupImportPath:      envStr("LRR_BACKUP_IMPORT_PATH", filepath.Join(dataDir, "lrr_backup.json")),
		TagsKoPath:               tagsKoPath,
		StaticDir:                staticDir,
		AdminID:                  strings.TrimSpace(os.Getenv("ADMIN_ID")),
		AdminPW:                  strings.TrimSpace(os.Getenv("ADMIN_PW")),
		AuthSecret:               strings.TrimSpace(os.Getenv("AUTH_SECRET")),
		LRRAPIKey:                strings.TrimSpace(os.Getenv("LRR_API_KEY")),
		DefaultLanguage:          defaultLang,
		DownloadConcurrency:      clamp(envInt("DOWNLOAD_CONCURRENCY", 6), 1, 16),
		DownloadGalleryWorkers:   clamp(envInt("DOWNLOAD_GALLERY_WORKERS", 2), 1, 6),
		ZipWorkers:               clamp(envInt("ZIP_WORKERS", 8), 1, 16),
		ThumbCacheMaxBytes:       int64(envInt("THUMB_CACHE_MAX_MB", 500)) * 1024 * 1024,
		IndexSyncIntervalSeconds: syncInterval,
		SessionCookieName:        "hv_session",
		SessionTTLSeconds:        30 * 24 * 3600,
		ListenAddr:               envStr("LISTEN_ADDR", ":8000"),

		UpstreamDomain:         envStr("UPSTREAM_DOMAIN", "ltn.gold-usergeneratedcontent.net"),
		UpstreamTagIndexDomain: envStr("UPSTREAM_TAG_INDEX_DOMAIN", "tagindex.hitomi.la"),
		UpstreamMediaDomain:    envStr("UPSTREAM_MEDIA_DOMAIN", "gold-usergeneratedcontent.net"),
		UpstreamReferer:        envStr("UPSTREAM_REFERER", "https://hitomi.la/"),
		UpstreamSourceBase:     strings.TrimRight(envStr("UPSTREAM_SOURCE_BASE", "https://hitomi.la"), "/"),
	}
}
