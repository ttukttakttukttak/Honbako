package hitomi

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hitomi-docker/internal/config"
)

const (
	GalleriesIndexDir = "galleriesindex"
	MaxNodeSize       = 464
	BTreeOrder        = 16
	UserAgent         = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var validNamespaces = map[string]bool{
	"female": true, "male": true, "artist": true, "group": true,
	"character": true, "series": true, "type": true, "language": true, "tag": true,
}

var sortModes = map[string][2]string{
	"date_added":     {"date", "added"},
	"date_published": {"date", "published"},
	"popular_today":  {"popular", "today"},
	"popular_week":   {"popular", "week"},
	"popular_month":  {"popular", "month"},
	"popular_year":   {"popular", "year"},
	"random":         {"date", "added"},
}

var (
	reMDef        = regexp.MustCompile(`var\s+o\s*=\s*(\d+)`)
	reMOvr        = regexp.MustCompile(`o\s*=\s*(\d+)\s*;\s*break\s*;`)
	reBVal        = regexp.MustCompile(`b\s*:\s*['"]([^'"]+)['"]`)
	reCase        = regexp.MustCompile(`case\s+(\d+)\s*:`)
	reHashTail    = regexp.MustCompile(`(..)(.)$`)
	reDigitsID    = regexp.MustCompile(`^\d{4,9}$`)
	reGalleryURL  = regexp.MustCompile(`/(?:galleries|reader|manga|doujinshi|cg|gamecg|imageset)/(?:[^/?#]*-)?(\d{4,9})\.html`)
	rePipeSpace   = regexp.MustCompile(`\s*\|\s*`)
	reQueryToken  = regexp.MustCompile(`-?"[^"]+"|\S+`)
)

type HitomiError struct {
	Message    string
	StatusCode int
}

func (e *HitomiError) Error() string { return e.Message }

// --- TagDictionary ---

type TagDictionary struct {
	mu     sync.RWMutex
	path   string
	enToKo map[string]string
	loaded bool
}

func NewTagDictionary(path string) *TagDictionary {
	return &TagDictionary{
		path:   path,
		enToKo: make(map[string]string),
	}
}

func (td *TagDictionary) Load() {
	td.mu.Lock()
	defer td.mu.Unlock()
	if td.loaded {
		return
	}
	if data, err := os.ReadFile(td.path); err == nil {
		var raw map[string]string
		if err := json.Unmarshal(data, &raw); err == nil {
			m := make(map[string]string, len(raw))
			for k, v := range raw {
				ks := strings.ToLower(strings.TrimSpace(k))
				vs := strings.TrimSpace(v)
				if ks != "" && vs != "" {
					m[ks] = vs
				}
			}
			td.enToKo = m
		}
	}
	td.loaded = true
}

func (td *TagDictionary) Mapping() map[string]string {
	td.Load()
	td.mu.RLock()
	defer td.mu.RUnlock()
	return td.enToKo
}

func (td *TagDictionary) Translate(tag string) string {
	td.Load()
	t := strings.ToLower(strings.TrimSpace(tag))
	if idx := strings.IndexByte(t, ':'); idx >= 0 {
		ns := t[:idx]
		if ns == "female" || ns == "male" || ns == "tag" {
			t = t[idx+1:]
		}
	}
	t = strings.ReplaceAll(t, "_", " ")
	td.mu.RLock()
	v := td.enToKo[t]
	td.mu.RUnlock()
	return v
}

type TagSuggestItem struct {
	Tag       string `json:"tag"`
	Ko        string `json:"ko"`
	Namespace string `json:"namespace"`
	Count     int    `json:"count"`
	Query     string `json:"query,omitempty"`
}

func (td *TagDictionary) SearchKorean(query string, limit int) []TagSuggestItem {
	td.Load()
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	td.mu.RLock()
	defer td.mu.RUnlock()
	var exact, prefix, contains []TagSuggestItem
	for en, ko := range td.enToKo {
		koL := strings.ToLower(ko)
		if koL == q || en == q {
			exact = append(exact, TagSuggestItem{Tag: en, Ko: ko, Namespace: "tag"})
		} else if strings.HasPrefix(koL, q) || strings.HasPrefix(en, q) {
			prefix = append(prefix, TagSuggestItem{Tag: en, Ko: ko, Namespace: "tag"})
		} else if strings.Contains(koL, q) || strings.Contains(en, q) {
			contains = append(contains, TagSuggestItem{Tag: en, Ko: ko, Namespace: "tag"})
		}
	}
	out := make([]TagSuggestItem, 0, len(exact)+len(prefix)+len(contains))
	out = append(out, exact...)
	out = append(out, prefix...)
	out = append(out, contains...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func HasHangul(s string) bool {
	for _, r := range s {
		if (r >= 0xAC00 && r <= 0xD7A3) || (r >= 0x3130 && r <= 0x318F) {
			return true
		}
	}
	return false
}

// --- gg.js & URL helpers ---

type GgData struct {
	MDefault      int
	MOverride     int
	OverrideCases map[int]struct{}
	B             string
	FetchedAt     time.Time
}

func (g *GgData) M(val int) int {
	if _, ok := g.OverrideCases[val]; ok {
		return g.MOverride
	}
	return g.MDefault
}

func ParseGgJS(ggjs string) (*GgData, error) {
	mDef := reMDef.FindStringSubmatch(ggjs)
	mOvr := reMOvr.FindStringSubmatch(ggjs)
	bMatch := reBVal.FindStringSubmatch(ggjs)
	if len(mDef) < 2 || len(mOvr) < 2 || len(bMatch) < 2 {
		return nil, &HitomiError{Message: "gg.js 파싱에 실패했습니다."}
	}
	defVal, _ := strconv.Atoi(mDef[1])
	ovrVal, _ := strconv.Atoi(mOvr[1])
	cases := make(map[int]struct{})
	for _, m := range reCase.FindAllStringSubmatch(ggjs, -1) {
		if c, err := strconv.Atoi(m[1]); err == nil {
			cases[c] = struct{}{}
		}
	}
	bVal := bMatch[1]
	if !strings.HasSuffix(bVal, "/") {
		bVal += "/"
	}
	return &GgData{
		MDefault:      defVal,
		MOverride:     ovrVal,
		OverrideCases: cases,
		B:             bVal,
		FetchedAt:     time.Now(),
	}, nil
}

func HashGValue(fileHash string) (int, error) {
	h := strings.ToLower(strings.TrimSpace(fileHash))
	m := reHashTail.FindStringSubmatch(h)
	if len(m) < 3 {
		return 0, &HitomiError{Message: "유효하지 않은 이미지 해시: " + fileHash}
	}
	v, err := strconv.ParseInt(m[2]+m[1], 16, 32)
	if err != nil {
		return 0, &HitomiError{Message: "유효하지 않은 이미지 해시: " + fileHash}
	}
	return int(v), nil
}

func RealFullPathFromHash(fileHash string) string {
	h := strings.ToLower(strings.TrimSpace(fileHash))
	if len(h) < 3 {
		return h
	}
	return fmt.Sprintf("%c/%s/%s", h[len(h)-1], h[len(h)-3:len(h)-1], h)
}

func (c *Client) BuildImageURL(gg *GgData, fileHash, ext string) (string, error) {
	if c.cfg.UpstreamMediaDomain == "" {
		return "", &HitomiError{Message: "UPSTREAM_MEDIA_DOMAIN 환경변수가 설정되지 않았습니다."}
	}
	g, err := HashGValue(fileHash)
	if err != nil {
		return "", err
	}
	mVal := gg.M(g)
	prefix := "w"
	if ext == "avif" {
		prefix = "a"
	} else {
		ext = "webp"
	}
	return fmt.Sprintf("https://%s%d.%s/%s%d/%s.%s", prefix, 1+mVal, c.cfg.UpstreamMediaDomain, gg.B, g, fileHash, ext), nil
}

func (c *Client) BuildThumbURL(gg *GgData, fileHash, size string) (string, error) {
	if c.cfg.UpstreamMediaDomain == "" {
		return "", &HitomiError{Message: "UPSTREAM_MEDIA_DOMAIN 환경변수가 설정되지 않았습니다."}
	}
	g, err := HashGValue(fileHash)
	if err != nil {
		return "", err
	}
	mVal := gg.M(g)
	sub := fmt.Sprintf("%ctn", byte('a'+mVal))
	return fmt.Sprintf("https://%s.%s/%s/%s.webp", sub, c.cfg.UpstreamMediaDomain, size, RealFullPathFromHash(fileHash)), nil
}

func ParseGalleryIDFromQuery(query string) (int, bool) {
	q := strings.TrimSpace(query)
	if reDigitsID.MatchString(q) {
		if id, err := strconv.Atoi(q); err == nil {
			return id, true
		}
	}
	if m := reGalleryURL.FindStringSubmatch(q); len(m) >= 2 {
		if id, err := strconv.Atoi(m[1]); err == nil {
			return id, true
		}
	}
	return 0, false
}

func encodeTagIndexChar(ch rune) string {
	switch ch {
	case ' ':
		return "_"
	case '/':
		return "slash"
	case '.':
		return "dot"
	default:
		return string(ch)
	}
}

func (c *Client) NozomiURL(area, tag, language, sortMode string) string {
	sm, ok := sortModes[sortMode]
	if !ok {
		sm = [2]string{"date", "added"}
	}
	tagEnc := strings.ReplaceAll(tag, "/", "")
	dom := c.cfg.UpstreamDomain
	if sortMode != "date_added" && sortMode != "random" {
		if area == "all" {
			return fmt.Sprintf("https://%s/n/%s/%s-%s.nozomi", dom, sm[0], sm[1], language)
		}
		return fmt.Sprintf("https://%s/n/%s/%s/%s/%s-%s.nozomi", dom, area, sm[0], sm[1], tagEnc, language)
	}
	if area == "all" {
		return fmt.Sprintf("https://%s/n/%s-%s.nozomi", dom, tagEnc, language)
	}
	return fmt.Sprintf("https://%s/n/%s/%s-%s.nozomi", dom, area, tagEnc, language)
}

func TokenizeQuery(query string) []string {
	spaced := rePipeSpace.ReplaceAllString(strings.TrimSpace(query), " | ")
	if spaced == "" {
		return nil
	}
	return reQueryToken.FindAllString(spaced, -1)
}

func ParseOrGroups(query string) [][]string {
	raw := TokenizeQuery(query)
	if len(raw) == 0 {
		return nil
	}
	var groups [][]string
	for i := 0; i < len(raw); i++ {
		tok := raw[i]
		if tok == "|" {
			continue
		}
		grp := []string{tok}
		for i+2 < len(raw) && raw[i+1] == "|" && raw[i+2] != "|" {
			grp = append(grp, raw[i+2])
			i += 2
		}
		groups = append(groups, grp)
	}
	return groups
}

func NormalizeTagTerm(term string) (neg bool, ns string, val string) {
	t := strings.TrimSpace(term)
	if strings.HasPrefix(t, "-") {
		neg = true
		t = strings.TrimSpace(t[1:])
	}
	if len(t) >= 2 && strings.HasPrefix(t, `"`) && strings.HasSuffix(t, `"`) {
		t = strings.TrimSpace(t[1 : len(t)-1])
	}
	t = strings.TrimSpace(strings.ReplaceAll(t, "_", " "))
	if idx := strings.IndexByte(t, ':'); idx >= 0 {
		left := strings.ToLower(strings.TrimSpace(t[:idx]))
		right := strings.ToLower(strings.TrimSpace(t[idx+1:]))
		if validNamespaces[left] || left == "favorite" {
			return neg, left, right
		}
	}
	return neg, "", strings.ToLower(t)
}

// --- Compact TTL-LRU Cache ---

type lruEntry[K comparable, V any] struct {
	key K
	val V
	ts  time.Time
}

type ttlLRUCache[K comparable, V any] struct {
	mu      sync.Mutex
	maxSize int
	ttl     time.Duration
	ll      *list.List
	items   map[K]*list.Element
}

func newTTLLRUCache[K comparable, V any](maxSize int, ttl time.Duration) *ttlLRUCache[K, V] {
	return &ttlLRUCache[K, V]{
		maxSize: maxSize,
		ttl:     ttl,
		ll:      list.New(),
		items:   make(map[K]*list.Element),
	}
}

func (c *ttlLRUCache[K, V]) Get(key K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var zero V
	el, ok := c.items[key]
	if !ok {
		return zero, false
	}
	ent := el.Value.(*lruEntry[K, V])
	if time.Since(ent.ts) > c.ttl {
		c.ll.Remove(el)
		delete(c.items, key)
		return zero, false
	}
	c.ll.MoveToFront(el)
	return ent.val, true
}

func (c *ttlLRUCache[K, V]) Set(key K, val V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		ent := el.Value.(*lruEntry[K, V])
		ent.val = val
		ent.ts = time.Now()
		c.ll.MoveToFront(el)
		return
	}
	el := c.ll.PushFront(&lruEntry[K, V]{key: key, val: val, ts: time.Now()})
	c.items[key] = el
	for c.ll.Len() > c.maxSize {
		back := c.ll.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*lruEntry[K, V])
		delete(c.items, ent.key)
		c.ll.Remove(back)
	}
}

func (c *ttlLRUCache[K, V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[K]*list.Element)
}

// --- HitomiClient ---

type Client struct {
	cfg          *config.Config
	tagDict      *TagDictionary
	httpClient   *http.Client
	ggMu         sync.Mutex
	gg           *GgData
	verMu        sync.Mutex
	indexVer     string
	indexVerTS   time.Time
	galleryCache *ttlLRUCache[int, map[string]any]
	nozomiCache  *ttlLRUCache[string, []int32]
	textCache    *ttlLRUCache[string, []int32]
	pruneMu      sync.Mutex
	pruneCounter int
}

func NewClient(cfg *config.Config, td *TagDictionary) *Client {
	tr := &http.Transport{
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     60 * time.Second,
		ForceAttemptHTTP2:   true,
	}
	return &Client{
		cfg:     cfg,
		tagDict: td,
		httpClient: &http.Client{
			Transport: tr,
			Timeout:   25 * time.Second,
		},
		galleryCache: newTTLLRUCache[int, map[string]any](128, 15*time.Minute),
		nozomiCache:  newTTLLRUCache[string, []int32](12, 2*time.Minute),
		textCache:    newTTLLRUCache[string, []int32](32, 2*time.Minute),
	}
}

func (c *Client) Close() {
	c.httpClient.CloseIdleConnections()
}

func (c *Client) ClearCaches() {
	c.galleryCache.Clear()
	c.nozomiCache.Clear()
	c.textCache.Clear()
	c.httpClient.CloseIdleConnections()
}

func (c *Client) getWithRetry(ctx context.Context, rawURL string, extraHeaders map[string]string, revalidate bool, attempts int) ([]byte, error) {
	if attempts <= 0 {
		attempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, &HitomiError{Message: err.Error()}
		}
		if c.cfg.UpstreamReferer != "" {
			req.Header.Set("Referer", c.cfg.UpstreamReferer)
		}
		req.Header.Set("User-Agent", UserAgent)
		if revalidate {
			req.Header.Set("Cache-Control", "no-cache")
		}
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			if attempt < attempts-1 {
				time.Sleep(time.Duration(200*(1<<attempt)) * time.Millisecond)
				continue
			}
			return nil, &HitomiError{Message: fmt.Sprintf("네트워크 요청 실패: %v", lastErr)}
		}
		body, rerr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == 404 {
			return nil, &HitomiError{Message: fmt.Sprintf("찾을 수 없습니다 (%s)", rawURL), StatusCode: 404}
		}
		if resp.StatusCode >= 500 || resp.StatusCode == 429 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if attempt < attempts-1 {
				time.Sleep(time.Duration(250*(1<<attempt)) * time.Millisecond)
				continue
			}
			return nil, &HitomiError{Message: fmt.Sprintf("HTTP %d", resp.StatusCode), StatusCode: resp.StatusCode}
		}
		if resp.StatusCode >= 400 {
			return nil, &HitomiError{Message: fmt.Sprintf("HTTP %d", resp.StatusCode), StatusCode: resp.StatusCode}
		}
		if rerr != nil {
			lastErr = rerr
			if attempt < attempts-1 {
				time.Sleep(time.Duration(200*(1<<attempt)) * time.Millisecond)
				continue
			}
			return nil, &HitomiError{Message: fmt.Sprintf("응답 읽기 실패: %v", rerr)}
		}
		return body, nil
	}
	return nil, &HitomiError{Message: fmt.Sprintf("네트워크 요청 실패: %v", lastErr)}
}

func (c *Client) DownloadToFile(ctx context.Context, rawURL, destPath string, attempts int) (int64, error) {
	if attempts <= 0 {
		attempts = 3
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return 0, &HitomiError{Message: err.Error()}
		}
		if c.cfg.UpstreamReferer != "" {
			req.Header.Set("Referer", c.cfg.UpstreamReferer)
		}
		req.Header.Set("User-Agent", UserAgent)
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = err
			if attempt < attempts-1 {
				time.Sleep(time.Duration(200*(1<<attempt)) * time.Millisecond)
				continue
			}
			return 0, &HitomiError{Message: fmt.Sprintf("네트워크 요청 실패: %v", lastErr)}
		}
		if resp.StatusCode == 404 {
			_ = resp.Body.Close()
			return 0, &HitomiError{Message: fmt.Sprintf("찾을 수 없습니다 (%s)", rawURL), StatusCode: 404}
		}
		if resp.StatusCode >= 500 || resp.StatusCode == 429 {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if attempt < attempts-1 {
				time.Sleep(time.Duration(250*(1<<attempt)) * time.Millisecond)
				continue
			}
			return 0, &HitomiError{Message: fmt.Sprintf("HTTP %d", resp.StatusCode), StatusCode: resp.StatusCode}
		}
		if resp.StatusCode >= 400 {
			_ = resp.Body.Close()
			return 0, &HitomiError{Message: fmt.Sprintf("HTTP %d", resp.StatusCode), StatusCode: resp.StatusCode}
		}

		f, ferr := os.Create(destPath)
		if ferr != nil {
			_ = resp.Body.Close()
			return 0, ferr
		}
		buf := make([]byte, 32*1024)
		written, cerr := io.CopyBuffer(f, resp.Body, buf)
		_ = resp.Body.Close()
		_ = f.Close()
		if cerr != nil {
			_ = os.Remove(destPath)
			lastErr = cerr
			if attempt < attempts-1 {
				time.Sleep(time.Duration(200*(1<<attempt)) * time.Millisecond)
				continue
			}
			return 0, &HitomiError{Message: fmt.Sprintf("다운로드 실패: %v", cerr)}
		}
		return written, nil
	}
	return 0, &HitomiError{Message: fmt.Sprintf("네트워크 요청 실패: %v", lastErr)}
}

func (c *Client) GetGg(ctx context.Context, forceRefresh bool) (*GgData, error) {
	if c.cfg.UpstreamDomain == "" {
		return nil, &HitomiError{Message: "UPSTREAM_DOMAIN 환경변수가 설정되지 않았습니다."}
	}
	c.ggMu.Lock()
	defer c.ggMu.Unlock()
	if !forceRefresh && c.gg != nil && time.Since(c.gg.FetchedAt) < 60*time.Second {
		return c.gg, nil
	}
	body, err := c.getWithRetry(ctx, fmt.Sprintf("https://%s/gg.js", c.cfg.UpstreamDomain), nil, forceRefresh, 3)
	if err != nil {
		return nil, err
	}
	gg, err := ParseGgJS(string(body))
	if err != nil {
		return nil, err
	}
	c.gg = gg
	return gg, nil
}

func (c *Client) GetGalleriesIndexVersion(ctx context.Context, revalidate bool) (string, error) {
	if c.cfg.UpstreamDomain == "" {
		return "", &HitomiError{Message: "UPSTREAM_DOMAIN 환경변수가 설정되지 않았습니다."}
	}
	c.verMu.Lock()
	defer c.verMu.Unlock()
	if !revalidate && c.indexVer != "" && time.Since(c.indexVerTS) < 10*time.Minute {
		return c.indexVer, nil
	}
	u := fmt.Sprintf("https://%s/%s/version?_=%d", c.cfg.UpstreamDomain, GalleriesIndexDir, time.Now().UnixMilli())
	body, err := c.getWithRetry(ctx, u, nil, true, 3)
	if err != nil {
		return "", err
	}
	c.indexVer = strings.TrimSpace(string(body))
	c.indexVerTS = time.Now()
	return c.indexVer, nil
}

func (c *Client) GetGalleryInfo(ctx context.Context, galleryID int, revalidate bool) (map[string]any, error) {
	if c.cfg.UpstreamDomain == "" {
		return nil, &HitomiError{Message: "UPSTREAM_DOMAIN 환경변수가 설정되지 않았습니다."}
	}
	if !revalidate {
		if cached, ok := c.galleryCache.Get(galleryID); ok {
			return cached, nil
		}
	}
	u := fmt.Sprintf("https://%s/galleries/%d.js", c.cfg.UpstreamDomain, galleryID)
	body, err := c.getWithRetry(ctx, u, nil, revalidate, 3)
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(string(body))
	raw = strings.TrimPrefix(raw, "var galleryinfo = ")
	raw = strings.TrimSuffix(raw, ";")
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, &HitomiError{Message: fmt.Sprintf("잘못된 갤러리 응답: %d", galleryID)}
	}
	c.galleryCache.Set(galleryID, data)
	return data, nil
}

func anyToInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		n, _ := x.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func anyToStr(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

func extractNamedList(raw any, field string) []string {
	arr, ok := raw.([]any)
	if !ok {
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			if s := anyToStr(m[field]); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func (c *Client) SummarizeGallery(info map[string]any, includePages bool) map[string]any {
	gid := anyToInt(info["id"])
	files, _ := info["files"].([]any)
	artists := extractNamedList(info["artists"], "artist")
	groups := extractNamedList(info["groups"], "group")
	series := extractNamedList(info["parodys"], "parody")
	characters := extractNamedList(info["characters"], "character")

	tagsOut := []map[string]string{}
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
			ns := "tag"
			full := name
			if isTruthy(m["female"]) {
				ns = "female"
				full = "female:" + name
			} else if isTruthy(m["male"]) {
				ns = "male"
				full = "male:" + name
			}
			tagsOut = append(tagsOut, map[string]string{
				"namespace": ns,
				"tag":       name,
				"full":      full,
				"ko":        c.tagDict.Translate(name),
			})
		}
	}

	out := map[string]any{
		"id":                 gid,
		"title":              anyToStr(info["title"]),
		"japanese_title":     anyToStr(info["japanese_title"]),
		"language":           anyToStr(info["language"]),
		"language_localname": anyToStr(info["language_localname"]),
		"type":               anyToStr(info["type"]),
		"date":               anyToStr(info["date"]),
		"artists":            artists,
		"groups":             groups,
		"series":             series,
		"characters":         characters,
		"tags":               tagsOut,
		"page_count":         len(files),
		"cover_url":          fmt.Sprintf("/api/proxy/gallery/%d/cover", gid),
	}

	if includePages {
		langs := []map[string]any{}
		if rawLangs, ok := info["languages"].([]any); ok {
			for _, it := range rawLangs {
				if m, ok := it.(map[string]any); ok {
					lgid := anyToInt(m["galleryid"])
					if lgid > 0 {
						loc := anyToStr(m["language_localname"])
						if loc == "" {
							loc = anyToStr(m["name"])
						}
						langs = append(langs, map[string]any{
							"galleryid": lgid,
							"name":      anyToStr(m["name"]),
							"localname": loc,
						})
					}
				}
			}
		}
		out["languages"] = langs

		related := []int{}
		if rawRel, ok := info["related"].([]any); ok {
			for _, it := range rawRel {
				if rid := anyToInt(it); rid > 0 {
					related = append(related, rid)
				}
			}
		}
		out["related"] = related

		pages := make([]map[string]any, 0, len(files))
		for idx, it := range files {
			m, _ := it.(map[string]any)
			name := anyToStr(m["name"])
			if name == "" {
				name = fmt.Sprintf("%d.webp", idx+1)
			}
			pages = append(pages, map[string]any{
				"index":     idx,
				"name":      name,
				"width":     anyToInt(m["width"]),
				"height":    anyToInt(m["height"]),
				"thumb_url": fmt.Sprintf("/api/proxy/gallery/%d/thumb/%d", gid, idx),
				"page_url":  fmt.Sprintf("/api/proxy/gallery/%d/page/%d", gid, idx),
			})
		}
		out["pages"] = pages
	}
	return out
}

func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case int:
		return x != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s != "" && s != "0" && s != "false"
	default:
		return false
	}
}

func decodeNozomiIDs(buf []byte) []int32 {
	n := len(buf) / 4
	if n <= 0 {
		return nil
	}
	ids := make([]int32, n)
	for i := 0; i < n; i++ {
		ids[i] = int32(binary.BigEndian.Uint32(buf[i*4 : i*4+4]))
	}
	return ids
}

func (c *Client) FetchNozomi(ctx context.Context, area, tag, language, sortMode string, revalidate, noCache bool) ([]int32, error) {
	if c.cfg.UpstreamDomain == "" {
		return nil, &HitomiError{Message: "UPSTREAM_DOMAIN 환경변수가 설정되지 않았습니다."}
	}
	key := area + "|" + tag + "|" + language + "|" + sortMode
	if !revalidate && !noCache {
		if cached, ok := c.nozomiCache.Get(key); ok {
			return cached, nil
		}
	}
	u := c.NozomiURL(area, tag, language, sortMode)
	body, err := c.getWithRetry(ctx, u, nil, revalidate, 3)
	if err != nil {
		if he, ok := err.(*HitomiError); ok && he.StatusCode == 404 {
			return nil, nil
		}
		return nil, err
	}
	ids := decodeNozomiIDs(body)
	if !noCache && len(ids) <= 500000 {
		c.nozomiCache.Set(key, ids)
	}
	return ids, nil
}

func (c *Client) getRange(ctx context.Context, rawURL string, start, endInclusive int64) ([]byte, error) {
	return c.getWithRetry(ctx, rawURL, map[string]string{
		"Range": fmt.Sprintf("bytes=%d-%d", start, endInclusive),
	}, false, 3)
}

func decodeBTreeNode(data []byte) ([][]byte, [][2]int64, []int64, error) {
	pos := 0
	if len(data) < 4 {
		return nil, nil, nil, &HitomiError{Message: "잘못된 B-tree 노드"}
	}
	numKeys := int(int32(binary.BigEndian.Uint32(data[pos : pos+4])))
	pos += 4
	keys := make([][]byte, 0, numKeys)
	for i := 0; i < numKeys; i++ {
		if pos+4 > len(data) {
			return nil, nil, nil, &HitomiError{Message: "잘못된 B-tree key"}
		}
		ks := int(int32(binary.BigEndian.Uint32(data[pos : pos+4])))
		pos += 4
		if ks <= 0 || ks > 32 || pos+ks > len(data) {
			return nil, nil, nil, &HitomiError{Message: fmt.Sprintf("잘못된 B-tree key_size: %d", ks)}
		}
		k := make([]byte, ks)
		copy(k, data[pos:pos+ks])
		keys = append(keys, k)
		pos += ks
	}
	if pos+4 > len(data) {
		return nil, nil, nil, &HitomiError{Message: "잘못된 B-tree datas"}
	}
	numDatas := int(int32(binary.BigEndian.Uint32(data[pos : pos+4])))
	pos += 4
	datas := make([][2]int64, 0, numDatas)
	for i := 0; i < numDatas; i++ {
		if pos+12 > len(data) {
			break
		}
		off := int64(binary.BigEndian.Uint64(data[pos : pos+8]))
		ln := int64(int32(binary.BigEndian.Uint32(data[pos+8 : pos+12])))
		pos += 12
		datas = append(datas, [2]int64{off, ln})
	}
	subAddrs := make([]int64, 0, BTreeOrder+1)
	for i := 0; i < BTreeOrder+1; i++ {
		if pos+8 > len(data) {
			subAddrs = append(subAddrs, 0)
			continue
		}
		addr := int64(binary.BigEndian.Uint64(data[pos : pos+8]))
		pos += 8
		subAddrs = append(subAddrs, addr)
	}
	return keys, datas, subAddrs, nil
}

func bytesComparePrefix(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func (c *Client) BTreeTextSearch(ctx context.Context, word string, revalidate bool) ([]int32, error) {
	term := strings.ToLower(strings.TrimSpace(word))
	if term == "" {
		return nil, nil
	}
	if !revalidate {
		if cached, ok := c.textCache.Get(term); ok {
			return cached, nil
		}
	}
	ver, err := c.GetGalleriesIndexVersion(ctx, revalidate)
	if err != nil {
		return nil, err
	}
	idxURL := fmt.Sprintf("https://%s/%s/galleries.%s.index", c.cfg.UpstreamDomain, GalleriesIndexDir, ver)
	dataURL := fmt.Sprintf("https://%s/%s/galleries.%s.data", c.cfg.UpstreamDomain, GalleriesIndexDir, ver)
	sum := sha256.Sum256([]byte(term))
	keyBytes := sum[:4]

	var addr int64
	var found *[2]int64
	for depth := 0; depth < 32; depth++ {
		nodeBuf, err := c.getRange(ctx, idxURL, addr, addr+MaxNodeSize-1)
		if err != nil {
			return nil, err
		}
		keys, datas, subAddrs, err := decodeBTreeNode(nodeBuf)
		if err != nil || len(keys) == 0 {
			break
		}
		there := false
		where := len(keys)
		for i, k := range keys {
			cmp := bytesComparePrefix(keyBytes, k)
			if cmp <= 0 {
				if cmp == 0 && len(keyBytes) == len(k) {
					there = true
				}
				where = i
				break
			}
		}
		if there && where < len(datas) {
			d := datas[where]
			found = &d
			break
		}
		allZero := true
		for _, a := range subAddrs {
			if a != 0 {
				allZero = false
				break
			}
		}
		if allZero || where >= len(subAddrs) || subAddrs[where] == 0 {
			break
		}
		addr = subAddrs[where]
	}

	if found == nil {
		c.textCache.Set(term, nil)
		return nil, nil
	}
	offset, length := found[0], found[1]
	if length <= 0 || length > 50000000 {
		return nil, nil
	}
	raw, err := c.getRange(ctx, dataURL, offset, offset+length-1)
	if err != nil || len(raw) < 4 {
		return nil, err
	}
	numIDs := int(int32(binary.BigEndian.Uint32(raw[:4])))
	if numIDs <= 0 || numIDs > 10000000 || len(raw) != numIDs*4+4 {
		return nil, nil
	}
	ids := decodeNozomiIDs(raw[4:])
	c.textCache.Set(term, ids)
	return ids, nil
}

func (c *Client) lookupTerm(ctx context.Context, ns, val, sortMode string, revalidate bool) ([]int32, error) {
	if ns == "" {
		return c.BTreeTextSearch(ctx, val, revalidate)
	}
	if ns == "female" || ns == "male" {
		return c.FetchNozomi(ctx, "tag", ns+":"+val, "all", sortMode, revalidate, false)
	}
	if ns == "language" {
		return c.FetchNozomi(ctx, "all", "index", val, sortMode, revalidate, false)
	}
	return c.FetchNozomi(ctx, ns, val, "all", sortMode, revalidate, false)
}

func (c *Client) EvaluateSearch(
	ctx context.Context,
	query, language, sortMode string,
	favoriteArtistTags []string,
	ownedIDs map[int]struct{},
	ownedFilter string,
	revalidate bool,
) ([]int, error) {
	q := strings.TrimSpace(query)
	lang := strings.ToLower(strings.TrimSpace(language))
	if lang == "" {
		lang = "all"
	}
	sm := sortMode
	if _, ok := sortModes[sm]; !ok {
		sm = "date_added"
	}

	var result []int32
	if directID, ok := ParseGalleryIDFromQuery(q); ok {
		result = []int32{int32(directID)}
	} else {
		groups := ParseOrGroups(q)
		hasExplicitLang := false
		for _, grp := range groups {
			for _, t := range grp {
				neg, ns, _ := NormalizeTagTerm(t)
				if !neg && ns == "language" {
					hasExplicitLang = true
				}
			}
		}
		if len(groups) == 0 {
			ids, err := c.FetchNozomi(ctx, "all", "index", lang, sm, revalidate, false)
			if err != nil {
				return nil, err
			}
			result = append([]int32(nil), ids...)
		} else {
			type nsVal struct{ ns, val string }
			var posGroups [][]nsVal
			var negTerms []nsVal

			for _, grp := range groups {
				if len(grp) == 1 {
					neg, ns, val := NormalizeTagTerm(grp[0])
					if neg {
						negTerms = append(negTerms, nsVal{ns, val})
						continue
					}
				}
				var expanded []nsVal
				hasFavArtists := false
				for _, t := range grp {
					neg, ns, val := NormalizeTagTerm(t)
					if ns == "favorite" && val == "artists" {
						hasFavArtists = true
						for _, ft := range favoriteArtistTags {
							_, fns, fval := NormalizeTagTerm(ft)
							if (fns == "artist" || fns == "group") && fval != "" {
								expanded = append(expanded, nsVal{fns, fval})
							}
						}
					} else if !neg && (ns != "" || val != "") {
						expanded = append(expanded, nsVal{ns, val})
					} else if neg && (ns != "" || val != "") {
						negTerms = append(negTerms, nsVal{ns, val})
					}
				}
				if len(expanded) > 0 || hasFavArtists {
					posGroups = append(posGroups, expanded)
				}
			}

			needBase := (!hasExplicitLang && lang != "all") || len(posGroups) == 0 || (sm != "date_added" && sm != "random")
			var baseList []int32
			if needBase {
				var err error
				baseList, err = c.FetchNozomi(ctx, "all", "index", lang, sm, revalidate, false)
				if err != nil {
					return nil, err
				}
			}

			posResults := make([][]int32, len(posGroups))
			for i, grp := range posGroups {
				if len(grp) == 0 {
					continue
				}
				seen := make(map[int32]struct{})
				var merged []int32
				for _, tv := range grp {
					lst, err := c.lookupTerm(ctx, tv.ns, tv.val, sm, revalidate)
					if err != nil {
						return nil, err
					}
					for _, gid := range lst {
						if _, ok := seen[gid]; !ok {
							seen[gid] = struct{}{}
							merged = append(merged, gid)
						}
					}
				}
				posResults[i] = merged
			}

			excluded := make(map[int32]struct{})
			for _, tv := range negTerms {
				lst, err := c.lookupTerm(ctx, tv.ns, tv.val, sm, revalidate)
				if err != nil {
					return nil, err
				}
				for _, gid := range lst {
					excluded[gid] = struct{}{}
				}
			}

			if baseList != nil {
				result = append([]int32(nil), baseList...)
				for _, lst := range posResults {
					s := make(map[int32]struct{}, len(lst))
					for _, id := range lst {
						s[id] = struct{}{}
					}
					filtered := result[:0]
					for _, id := range result {
						if _, ok := s[id]; ok {
							filtered = append(filtered, id)
						}
					}
					result = filtered
				}
			} else if len(posResults) > 0 {
				result = append([]int32(nil), posResults[0]...)
				for _, lst := range posResults[1:] {
					s := make(map[int32]struct{}, len(lst))
					for _, id := range lst {
						s[id] = struct{}{}
					}
					filtered := result[:0]
					for _, id := range result {
						if _, ok := s[id]; ok {
							filtered = append(filtered, id)
						}
					}
					result = filtered
				}
			}

			if len(excluded) > 0 && len(result) > 0 {
				filtered := result[:0]
				for _, id := range result {
					if _, bad := excluded[id]; !bad {
						filtered = append(filtered, id)
					}
				}
				result = filtered
			}
		}
	}

	out := make([]int, 0, len(result))
	for _, id32 := range result {
		gid := int(id32)
		if ownedIDs != nil && (ownedFilter == "hide" || ownedFilter == "only") {
			_, isOwned := ownedIDs[gid]
			if ownedFilter == "hide" && isOwned {
				continue
			}
			if ownedFilter == "only" && !isOwned {
				continue
			}
		}
		out = append(out, gid)
	}

	if sm == "random" && len(out) > 1 {
		rand.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	}
	return out, nil
}

func (c *Client) SuggestTags(ctx context.Context, query string, limit int) []TagSuggestItem {
	q := strings.TrimSpace(query)
	if q == "" {
		return []TagSuggestItem{}
	}
	negPrefix := ""
	if strings.HasPrefix(q, "-") {
		negPrefix = "-"
		q = q[1:]
	}
	qClean := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(q, "_", " ")))
	if qClean == "" {
		return []TagSuggestItem{}
	}

	results := []TagSuggestItem{}
	seen := make(map[string]bool)

	hasHangul := HasHangul(qClean)
	for _, m := range c.tagDict.SearchKorean(qClean, limit) {
		if !seen[m.Tag] {
			seen[m.Tag] = true
			results = append(results, TagSuggestItem{
				Tag:       m.Tag,
				Namespace: m.Namespace,
				Count:     m.Count,
				Ko:        m.Ko,
				Query:     negPrefix + strings.ReplaceAll(m.Tag, " ", "_"),
			})
		}
	}

	if !hasHangul && c.cfg.UpstreamTagIndexDomain != "" {
		field := "global"
		term := qClean
		if idx := strings.IndexByte(term, ':'); idx >= 0 {
			left := term[:idx]
			if validNamespaces[left] {
				field = left
				term = term[idx+1:]
			}
		}
		if term != "" {
			var encParts []string
			for _, r := range term {
				encParts = append(encParts, encodeTagIndexChar(r))
			}
			u := fmt.Sprintf("https://%s/%s/%s.json", c.cfg.UpstreamTagIndexDomain, field, strings.Join(encParts, "/"))
			if body, err := c.getWithRetry(ctx, u, nil, false, 2); err == nil {
				var raw [][]any
				if json.Unmarshal(body, &raw) == nil {
					for _, item := range raw {
						if len(item) < 3 {
							continue
						}
						tagName := anyToStr(item[0])
						cnt := anyToInt(item[1])
						ns := anyToStr(item[2])
						dk := ns + ":" + tagName
						if seen[dk] {
							continue
						}
						seen[dk] = true
						qStr := negPrefix + strings.ReplaceAll(tagName, " ", "_")
						switch ns {
						case "female", "male", "artist", "group", "series", "character", "type", "language":
							qStr = negPrefix + ns + ":" + strings.ReplaceAll(tagName, " ", "_")
						}
						results = append(results, TagSuggestItem{
							Tag:       tagName,
							Namespace: ns,
							Count:     cnt,
							Ko:        c.tagDict.Translate(tagName),
							Query:     qStr,
						})
					}
				}
			}
		}
	}

	if len(results) > limit {
		results = results[:limit]
	}
	return results
}

func (c *Client) maybePruneThumbCache() {
	c.pruneMu.Lock()
	c.pruneCounter++
	shouldRun := c.pruneCounter%100 == 0
	c.pruneMu.Unlock()
	if !shouldRun {
		return
	}
	entries, err := os.ReadDir(c.cfg.ThumbCacheDir)
	if err != nil {
		return
	}
	type fileItem struct {
		mtime int64
		size  int64
		path  string
	}
	var files []fileItem
	var total int64
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileItem{
			mtime: info.ModTime().UnixNano(),
			size:  info.Size(),
			path:  filepath.Join(c.cfg.ThumbCacheDir, e.Name()),
		})
		total += info.Size()
	}
	if total <= c.cfg.ThumbCacheMaxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mtime < files[j].mtime })
	target := int64(float64(c.cfg.ThumbCacheMaxBytes) * 0.8)
	for _, f := range files {
		if total <= target {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
}

func (c *Client) FetchImage(ctx context.Context, galleryID, pageIndex int, kind string) ([]byte, string, error) {
	if kind == "cover" {
		cachePath := filepath.Join(c.cfg.ThumbCacheDir, fmt.Sprintf("%d.webp", galleryID))
		if data, err := os.ReadFile(cachePath); err == nil && len(data) > 0 {
			return data, "image/webp", nil
		}
	}

	info, err := c.GetGalleryInfo(ctx, galleryID, false)
	if err != nil {
		return nil, "", err
	}
	files, _ := info["files"].([]any)
	if len(files) == 0 {
		return nil, "", &HitomiError{Message: "이미지가 없는 갤러리입니다.", StatusCode: 404}
	}
	if pageIndex < 0 || pageIndex >= len(files) {
		return nil, "", &HitomiError{Message: "잘못된 페이지 번호입니다.", StatusCode: 404}
	}
	fobj, _ := files[pageIndex].(map[string]any)
	fhash := anyToStr(fobj["hash"])
	if fhash == "" {
		return nil, "", &HitomiError{Message: "이미지 해시가 없습니다.", StatusCode: 404}
	}

	buildURLs := func(gg *GgData) [][2]string {
		var out [][2]string
		switch kind {
		case "cover":
			if u, err := c.BuildThumbURL(gg, fhash, "webpbigtn"); err == nil {
				out = append(out, [2]string{u, "image/webp"})
			}
			if u, err := c.BuildImageURL(gg, fhash, "webp"); err == nil {
				out = append(out, [2]string{u, "image/webp"})
			}
		case "thumb":
			if u, err := c.BuildThumbURL(gg, fhash, "webpsmalltn"); err == nil {
				out = append(out, [2]string{u, "image/webp"})
			}
			if u, err := c.BuildThumbURL(gg, fhash, "webpbigtn"); err == nil {
				out = append(out, [2]string{u, "image/webp"})
			}
		default:
			if u, err := c.BuildImageURL(gg, fhash, "webp"); err == nil {
				out = append(out, [2]string{u, "image/webp"})
			}
			if u, err := c.BuildImageURL(gg, fhash, "avif"); err == nil {
				out = append(out, [2]string{u, "image/avif"})
			}
		}
		return out
	}

	var lastErr error
	for _, refresh := range []bool{false, true} {
		gg, err := c.GetGg(ctx, refresh)
		if err != nil {
			lastErr = err
			continue
		}
		for _, pair := range buildURLs(gg) {
			data, err := c.getWithRetry(ctx, pair[0], nil, false, 2)
			if err != nil {
				lastErr = err
				continue
			}
			if kind == "cover" && len(data) > 0 {
				if os.MkdirAll(c.cfg.ThumbCacheDir, 0o755) == nil {
					tmp := filepath.Join(c.cfg.ThumbCacheDir, fmt.Sprintf(".%d.%d.tmp", galleryID, time.Now().UnixNano()))
					if os.WriteFile(tmp, data, 0o644) == nil {
						_ = os.Rename(tmp, filepath.Join(c.cfg.ThumbCacheDir, fmt.Sprintf("%d.webp", galleryID)))
						c.maybePruneThumbCache()
					}
				}
			}
			return data, pair[1], nil
		}
	}
	return nil, "", &HitomiError{Message: fmt.Sprintf("이미지를 불러오지 못했습니다: %v", lastErr), StatusCode: 502}
}
