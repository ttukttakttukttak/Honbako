package config

import "testing"

func TestLoadEnvOverridesAndClamping(t *testing.T) {
	t.Setenv("UPSTREAM_DOMAIN", "cdn.example.com")
	t.Setenv("UPSTREAM_TAG_INDEX_DOMAIN", "tags.example.com")
	t.Setenv("UPSTREAM_MEDIA_DOMAIN", "media.example.com")
	t.Setenv("UPSTREAM_REFERER", "https://example.com/")
	t.Setenv("UPSTREAM_SOURCE_BASE", "https://example.com///")
	t.Setenv("INDEX_SYNC_INTERVAL_SECONDS", "60")
	t.Setenv("DOWNLOAD_CONCURRENCY", "999")

	cfg := Load()

	if cfg.UpstreamDomain != "cdn.example.com" {
		t.Errorf("UpstreamDomain = %q, want override", cfg.UpstreamDomain)
	}
	if cfg.UpstreamTagIndexDomain != "tags.example.com" {
		t.Errorf("UpstreamTagIndexDomain = %q, want override", cfg.UpstreamTagIndexDomain)
	}
	if cfg.UpstreamMediaDomain != "media.example.com" {
		t.Errorf("UpstreamMediaDomain = %q, want override", cfg.UpstreamMediaDomain)
	}
	if cfg.UpstreamReferer != "https://example.com/" {
		t.Errorf("UpstreamReferer = %q, want override", cfg.UpstreamReferer)
	}
	if cfg.UpstreamSourceBase != "https://example.com" {
		t.Errorf("UpstreamSourceBase = %q, want trimmed", cfg.UpstreamSourceBase)
	}
	if cfg.IndexSyncIntervalSeconds != 300 {
		t.Errorf("IndexSyncIntervalSeconds = %d, want floor 300", cfg.IndexSyncIntervalSeconds)
	}
	if cfg.DownloadConcurrency != 16 {
		t.Errorf("DownloadConcurrency = %d, want clamped 16", cfg.DownloadConcurrency)
	}
}
