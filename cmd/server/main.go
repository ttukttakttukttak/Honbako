package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"hitomi-docker/internal/auth"
	"hitomi-docker/internal/config"
	"hitomi-docker/internal/db"
	"hitomi-docker/internal/downloader"
	"hitomi-docker/internal/hitomi"
	"hitomi-docker/internal/library"
	"hitomi-docker/internal/lrr"
	"hitomi-docker/internal/mem"
	"hitomi-docker/internal/packager"
	"hitomi-docker/internal/server"
)

func main() {
	cfg := config.Load()

	database := db.New(cfg)
	if err := database.Init(); err != nil {
		log.Fatalf("[startup] DB init failed: %v", err)
	}
	defer database.Close()

	td := hitomi.NewTagDictionary(cfg.TagsKoPath)
	td.Load()

	hitomiClient := hitomi.NewClient(cfg, td)
	defer hitomiClient.Close()

	hitomiIdx := hitomi.NewLocalIndex(cfg, td)
	if err := hitomiIdx.Init(); err != nil {
		log.Fatalf("[startup] Hitomi index init failed: %v", err)
	}

	lib := library.NewIndex(cfg.LibraryDir)
	lib.Scan(true)

	authMgr := auth.NewManager(cfg, database)
	dlMgr := downloader.NewManager(cfg, database, hitomiClient, lib)
	dlMgr.Start()

	moveMgr := packager.NewMoveJobManager(cfg, database, lib, td, hitomiIdx)
	hashScanner := lrr.NewCoverHashScanner()

	srv := server.New(cfg, database, authMgr, td, hitomiClient, hitomiIdx, lib, dlMgr, moveMgr, hashScanner)

	bgCtx, bgCancel := context.WithCancel(context.Background())
	defer bgCancel()

	// Background bootstrap & LRR sync
	go func() {
		// 1. Auto-import LANraragi backup JSON if present and DB empty
		if database.CountLRRArchives() == 0 {
			if raw, err := os.ReadFile(cfg.LRRBackupImportPath); err == nil {
				var data map[string]any
				if err := json.Unmarshal(raw, &data); err == nil {
					res := lrr.ImportLRRBackup(data, cfg.LibraryDir, database)
					log.Printf("[startup] Imported LRR backup: %v", res)
				} else {
					log.Printf("[startup] LRR backup parse failed: %v", err)
				}
			}
		}

		// 2. Bootstrap local Hitomi index from /mnt/hitomi_data if not completed yet
		if hitomiIdx.GetBounds(false).LastBootstrapAt == 0 {
			if _, err := os.Stat(cfg.HitomiDataDir); err == nil {
				resIdx := hitomiIdx.BootstrapFromHitomiData(false)
				log.Printf("[startup] Hitomi index bootstrap: %v", resIdx)
			}
		}

		// 3. Reconcile /mnt/library with lrr_archives
		resSync := lrr.SyncLibraryWithLRR(cfg, td, cfg.LibraryDir, database, hitomiIdx)
		log.Printf("[startup] LRR library sync: %v", resSync)
		mem.ReleaseMemory()
	}()

	// Aligned incremental index sync loop (e.g. every hour on the hour :00)
	go func() {
		nextAlignedWait := func() time.Duration {
			intervalSec := cfg.IndexSyncIntervalSeconds
			if v, err := strconv.Atoi(database.GetSetting("index_sync_interval", strconv.Itoa(cfg.IndexSyncIntervalSeconds))); err == nil && v >= 300 {
				intervalSec = v
			}
			interval := time.Duration(intervalSec) * time.Second
			now := time.Now()
			dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
			next := dayStart.Add(((now.Sub(dayStart) / interval) + 1) * interval)
			wait := time.Until(next)
			if wait <= 0 {
				wait = interval
			}
			return wait
		}

		// 컨테이너 기동 20초 후 1회 실행 (기동 직후 실행을 원치 않으면 아래 select 블록 제거)
		select {
		case <-bgCtx.Done():
			return
		case <-time.After(20 * time.Second):
		}

		for {
			autoOn := strings.ToLower(database.GetSetting("auto_index_sync", "true")) == "true"
			if autoOn && hitomiIdx.GetBounds(false).NormalCount > 0 && !hitomiIdx.IsRunning() {
				res := hitomiIdx.SyncIncremental(bgCtx, hitomiClient, 0)
				log.Printf("[auto-sync] Hitomi index incremental sync: %v", res)
			}
			select {
			case <-bgCtx.Done():
				return
			case <-time.After(nextAlignedWait()):
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("[startup] Honbako Go server listening on %s", cfg.ListenAddr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-sigCh:
		log.Printf("[shutdown] Received signal %v, shutting down...", sig)
	case err := <-errCh:
		log.Fatalf("[server] Fatal error: %v", err)
	}

	bgCancel()
	dlMgr.Stop()
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutCancel()
	_ = httpSrv.Shutdown(shutCtx)
	log.Printf("[shutdown] Cleanly stopped.")
}
