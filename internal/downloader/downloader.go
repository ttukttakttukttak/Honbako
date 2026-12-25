package downloader

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"hitomi-docker/internal/config"
	"hitomi-docker/internal/db"
	"hitomi-docker/internal/hitomi"
	"hitomi-docker/internal/library"
	"hitomi-docker/internal/mem"
)

var (
	ctrlCharsRe = regexp.MustCompile(`[\x00-\x1f\x7f]`)
	multiSpace  = regexp.MustCompile(`\s+`)
	fullwidth   = strings.NewReplacer(
		"/", "／",
		`\`, "＼",
		":", "：",
		"*", "＊",
		"?", "？",
		`"`, "＂",
		"<", "＜",
		">", "＞",
		"|", "｜",
	)
)

func cleanSegment(text string) string {
	s := ctrlCharsRe.ReplaceAllString(text, "")
	s = fullwidth.Replace(s)
	s = strings.TrimSpace(multiSpace.ReplaceAllString(s, " "))
	s = strings.TrimRight(s, ". ")
	return s
}

func titleCaseWords(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if len(w) > 0 {
			r := []rune(w)
			r[0] = []rune(strings.ToUpper(string(r[0])))[0]
			if len(r) > 1 {
				rest := []rune(strings.ToLower(string(r[1:])))
				r = append(r[:1], rest...)
			}
			words[i] = string(r)
		}
	}
	return strings.Join(words, " ")
}

func SanitizeFolderName(title string, artists []string, galleryID int, includeArtistPrefix, useJapaneseTitle bool, japaneseTitle string, maxLen int) string {
	if maxLen <= 0 {
		maxLen = 100
	}
	chosen := title
	if useJapaneseTitle && strings.TrimSpace(japaneseTitle) != "" {
		chosen = strings.TrimSpace(japaneseTitle)
	}
	cleanTitle := cleanSegment(chosen)
	if cleanTitle == "" {
		cleanTitle = fmt.Sprintf("gallery_%d", galleryID)
	}

	prefix := ""
	if includeArtistPrefix && len(artists) > 0 {
		var cleaned []string
		for _, a := range artists {
			if len(cleaned) >= 3 {
				break
			}
			if strings.TrimSpace(a) != "" {
				cleaned = append(cleaned, titleCaseWords(cleanSegment(a)))
			}
		}
		if len(cleaned) > 0 {
			prefix = fmt.Sprintf("[%s] ", strings.Join(cleaned, ", "))
		}
	}

	base := prefix + cleanTitle
	runes := []rune(base)
	if len(runes) > maxLen {
		base = strings.TrimRight(string(runes[:maxLen]), ". ")
	}
	return fmt.Sprintf("%s (%d)", base, galleryID)
}

type activeState struct {
	GalleryID  int
	Status     string
	Title      string
	FolderName string
	TotalFiles int
	DoneFiles  int
}

type Manager struct {
	cfg    *config.Config
	db     *db.Database
	client *hitomi.Client
	lib    *library.Index

	mu          sync.Mutex
	queue       chan int
	running     bool
	cancelCtx   context.Context
	cancelFunc  context.CancelFunc
	wg          sync.WaitGroup
	activeTasks map[int]*activeState
	cancelled   map[int]struct{}
	pendingSet  map[int]struct{}
}

func NewManager(cfg *config.Config, database *db.Database, client *hitomi.Client, lib *library.Index) *Manager {
	return &Manager{
		cfg:         cfg,
		db:          database,
		client:      client,
		lib:         lib,
		activeTasks: make(map[int]*activeState),
		cancelled:   make(map[int]struct{}),
		pendingSet:  make(map[int]struct{}),
	}
}

func (m *Manager) Start() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.queue = make(chan int, 2048)
	m.cancelCtx, m.cancelFunc = context.WithCancel(context.Background())
	workers := m.cfg.DownloadGalleryWorkers
	if workers < 1 {
		workers = 1
	}
	m.mu.Unlock()

	for i := 0; i < workers; i++ {
		m.wg.Add(1)
		go m.workerLoop()
	}
}

func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	m.running = false
	if m.cancelFunc != nil {
		m.cancelFunc()
	}
	q := m.queue
	m.mu.Unlock()

	if q != nil {
		close(q)
	}
	m.wg.Wait()

	m.mu.Lock()
	m.activeTasks = make(map[int]*activeState)
	m.pendingSet = make(map[int]struct{})
	m.mu.Unlock()
}

func (m *Manager) Enqueue(galleryID int) map[string]any {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		m.Start()
		m.mu.Lock()
	}
	if _, exists := m.pendingSet[galleryID]; exists {
		m.mu.Unlock()
		return map[string]any{"gallery_id": galleryID, "status": "already_queued"}
	}
	delete(m.cancelled, galleryID)
	m.pendingSet[galleryID] = struct{}{}
	q := m.queue
	m.mu.Unlock()

	m.db.UpsertDownload(galleryID, "", "", "queued", 0, 0, "")
	select {
	case q <- galleryID:
	default:
		// Fallback goroutine if queue buffer is full
		go func() { q <- galleryID }()
	}
	return map[string]any{"gallery_id": galleryID, "status": "queued"}
}

func (m *Manager) Cancel(galleryID int) bool {
	m.mu.Lock()
	m.cancelled[galleryID] = struct{}{}
	delete(m.pendingSet, galleryID)
	if act, ok := m.activeTasks[galleryID]; ok {
		act.Status = "cancelled"
	}
	m.mu.Unlock()
	m.db.UpsertDownload(galleryID, "", "", "cancelled", 0, 0, "사용자 취소")
	return true
}

func (m *Manager) isCancelled(galleryID int) bool {
	m.mu.Lock()
	_, ok := m.cancelled[galleryID]
	m.mu.Unlock()
	return ok
}

func (m *Manager) RetryFailed() []int {
	gids := m.db.ListRetryableDownloadIDs()
	retried := []int{}
	for _, gid := range gids {
		res := m.Enqueue(gid)
		if res["status"] == "queued" {
			retried = append(retried, gid)
		}
	}
	return retried
}

func (m *Manager) ListStatus() map[string]any {
	rows := m.db.ListDownloads(150)
	m.mu.Lock()
	activeCount := 0
	for i := range rows {
		gid := rows[i].GalleryID
		if act, ok := m.activeTasks[gid]; ok {
			rows[i].Status = act.Status
			rows[i].DoneFiles = act.DoneFiles
			rows[i].TotalFiles = act.TotalFiles
			if act.FolderName != "" {
				rows[i].FolderName = act.FolderName
			}
			if act.Title != "" {
				rows[i].Title = act.Title
			}
		}
		if rows[i].Status == "queued" || rows[i].Status == "downloading" {
			activeCount++
		}
	}
	m.mu.Unlock()
	return map[string]any{
		"items":        rows,
		"active_count": activeCount,
	}
}

func (m *Manager) workerLoop() {
	defer m.wg.Done()
	for gid := range m.queue {
		if m.cancelCtx.Err() != nil {
			break
		}
		if m.isCancelled(gid) {
			m.mu.Lock()
			delete(m.pendingSet, gid)
			m.mu.Unlock()
			m.db.UpsertDownload(gid, "", "", "cancelled", 0, 0, "사용자 취소")
			continue
		}

		if err := m.downloadGallery(m.cancelCtx, gid); err != nil && m.cancelCtx.Err() == nil {
			m.db.UpsertDownload(gid, "", "", "failed", 0, 0, err.Error())
		}

		m.mu.Lock()
		delete(m.pendingSet, gid)
		delete(m.activeTasks, gid)
		idle := len(m.activeTasks) == 0
		m.mu.Unlock()
		if idle {
			mem.ReleaseMemory()
		}
	}
}

func (m *Manager) downloadGallery(ctx context.Context, galleryID int) error {
	state := &activeState{
		GalleryID: galleryID,
		Status:    "downloading",
	}
	m.mu.Lock()
	m.activeTasks[galleryID] = state
	m.mu.Unlock()
	m.db.UpsertDownload(galleryID, "", "", "downloading", 0, 0, "")

	info, err := m.client.GetGalleryInfo(ctx, galleryID, false)
	if err != nil {
		return err
	}
	filesRaw, _ := info["files"].([]any)
	if len(filesRaw) == 0 {
		return fmt.Errorf("다운로드할 이미지가 없습니다.")
	}

	settings := m.db.GetSettings()
	includeArtist := strings.ToLower(settings["include_artist_prefix"]) == "true"
	useJP := strings.ToLower(settings["use_japanese_title"]) == "true"
	preferredFmt := strings.ToLower(settings["download_format"])
	if preferredFmt != "webp" && preferredFmt != "avif" {
		preferredFmt = "webp"
	}

	var artists []string
	if rawArtists, ok := info["artists"].([]any); ok {
		for _, a := range rawArtists {
			if am, ok := a.(map[string]any); ok {
				if name, ok := am["artist"].(string); ok && name != "" {
					artists = append(artists, name)
				}
			}
		}
	}
	title, _ := info["title"].(string)
	if title == "" {
		title = fmt.Sprintf("gallery_%d", galleryID)
	}
	jpTitle, _ := info["japanese_title"].(string)

	folderName := SanitizeFolderName(title, artists, galleryID, includeArtist, useJP, jpTitle, 100)
	targetDir := filepath.Join(m.cfg.StagingDir, folderName)
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return err
	}

	total := len(filesRaw)
	m.mu.Lock()
	state.Title = title
	state.FolderName = folderName
	state.TotalFiles = total
	m.mu.Unlock()
	m.db.UpsertDownload(galleryID, title, folderName, "downloading", total, 0, "")

	pad := len(strconv.Itoa(total))
	if pad < 3 {
		pad = 3
	}
	conc := m.cfg.DownloadConcurrency
	if v, err := strconv.Atoi(settings["download_concurrency"]); err == nil {
		if v < 1 {
			v = 1
		}
		if v > 16 {
			v = 16
		}
		conc = v
	}

	allExts := []string{"webp", "avif", "jpg", "jpeg", "png", "gif"}
	priority := make([]string, 0, len(allExts))
	priority = append(priority, preferredFmt)
	for _, e := range allExts {
		if e != preferredFmt {
			priority = append(priority, e)
		}
	}
	prioIdx := func(ext string) int {
		for i, e := range priority {
			if e == ext {
				return i
			}
		}
		return 99
	}

	sem := make(chan struct{}, conc)
	var doneMu sync.Mutex
	done := 0
	var errs []string
	var wg sync.WaitGroup

	for idx, raw := range filesRaw {
		fobj, _ := raw.(map[string]any)
		wg.Add(1)
		go func(i int, fo map[string]any) {
			defer wg.Done()
			if m.isCancelled(galleryID) || ctx.Err() != nil {
				return
			}
			sem <- struct{}{}
			defer func() { <-sem }()

			if m.isCancelled(galleryID) || ctx.Err() != nil {
				return
			}
			fhash, _ := fo["hash"].(string)
			if fhash == "" {
				doneMu.Lock()
				errs = append(errs, fmt.Sprintf("p%d: 해시 없음", i+1))
				doneMu.Unlock()
				return
			}

			stem := fmt.Sprintf("%0*d", pad, i+1)
			type existingFile struct {
				ext  string
				path string
			}
			var existing []existingFile
			for _, e := range allExts {
				fp := filepath.Join(targetDir, stem+"."+e)
				st, err := os.Stat(fp)
				if err != nil {
					continue
				}
				if st.Size() > 0 {
					existing = append(existing, existingFile{ext: e, path: fp})
				} else {
					_ = os.Remove(fp)
				}
			}

			saved := false
			lastErr := ""
			if len(existing) > 0 {
				sort.Slice(existing, func(a, b int) bool { return prioIdx(existing[a].ext) < prioIdx(existing[b].ext) })
				for _, extra := range existing[1:] {
					_ = os.Remove(extra.path)
				}
				saved = true
			} else {
				exts := []string{"webp", "avif"}
				if preferredFmt == "avif" {
					exts = []string{"avif", "webp"}
				}
				for _, refresh := range []bool{false, true} {
					gg, err := m.client.GetGg(ctx, refresh)
					if err != nil {
						lastErr = err.Error()
						continue
					}
					for _, ext := range exts {
						finalPath := filepath.Join(targetDir, stem+"."+ext)
						u, err := m.client.BuildImageURL(gg, fhash, ext)
						if err != nil {
							lastErr = err.Error()
							continue
						}
						partPath := filepath.Join(targetDir, fmt.Sprintf(".%s.%s.part", stem, ext))
						written, derr := m.client.DownloadToFile(ctx, u, partPath, 3)
						if derr != nil || written <= 0 {
							_ = os.Remove(partPath)
							if derr != nil {
								lastErr = derr.Error()
							}
							continue
						}
						if err := os.Rename(partPath, finalPath); err != nil {
							_ = os.Remove(partPath)
							lastErr = err.Error()
							continue
						}
						for _, otherExt := range allExts {
							if otherExt != ext {
								_ = os.Remove(filepath.Join(targetDir, stem+"."+otherExt))
							}
						}
						saved = true
						break
					}
					if saved {
						break
					}
				}
			}

			doneMu.Lock()
			if !saved {
				errs = append(errs, fmt.Sprintf("p%d: %s", i+1, lastErr))
			}
			done++
			curDone := done
			doneMu.Unlock()

			m.mu.Lock()
			state.DoneFiles = curDone
			m.mu.Unlock()
			if curDone == total || curDone%5 == 0 {
				m.db.UpsertDownload(galleryID, title, folderName, "downloading", total, curDone, "")
			}
		}(idx, fobj)
	}
	wg.Wait()

	if m.isCancelled(galleryID) {
		m.db.UpsertDownload(galleryID, title, folderName, "cancelled", total, done, "사용자 취소")
		return nil
	}
	if len(errs) > 0 {
		m.db.UpsertDownload(galleryID, title, folderName, "failed", total, done, fmt.Sprintf("%d장 실패: %s", len(errs), errs[0]))
		return nil
	}
	m.db.UpsertDownload(galleryID, title, folderName, "completed", total, total, "")
	return nil
}
