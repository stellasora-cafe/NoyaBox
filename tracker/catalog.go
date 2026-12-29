package tracker

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed data/*/*.json
var catalogData embed.FS

const DefaultDataURL = "https://assets-nova-cn.stellasora.cafe/tracker"

type catalogItem struct {
	ID       int    `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Rarity   int    `json:"rarity"`
	FiveStar *bool  `json:"five_star,omitempty"`
}
type catalogDocument struct {
	Version      int
	Server, Lang string
	Items        []catalogItem
}
type catalogView struct {
	profile serverProfile
	items   map[int]catalogItem
	live    map[int]catalogItem
	banners map[int]poolInfo
	version uint64
}

var catalogGeneration atomic.Uint64
var _ catalogLookup = (*catalogView)(nil)

func (c *catalogView) Version() uint64 { return c.version }
func catalogFileName(p serverProfile) string {
	return "stellasora_catalog_cache_" + p.APILang + ".json"
}
func bannersFileName(p serverProfile) string { return "official_banners_" + p.Key + ".json" }
func validSnapshotHeader(v int, server, lang string, p serverProfile) bool {
	return (v == 0 || v == 1) && (server == "" || server == p.Key) && (lang == "" || lang == p.APILang)
}
func (c *catalogView) addItems(data []byte) error {
	var doc catalogDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	if len(doc.Items) == 0 || !validSnapshotHeader(doc.Version, doc.Server, doc.Lang, c.profile) {
		return errors.New("物品目录格式或区服不匹配")
	}
	for _, item := range doc.Items {
		if item.ID <= 0 || (item.Kind != "traveler" && item.Kind != "disc") || strings.TrimSpace(item.Name) == "" {
			return errors.New("无效的物品目录条目")
		}
	}
	for _, item := range doc.Items {
		if item.Rarity == 0 {
			item.Rarity = 5
			if item.FiveStar != nil && !*item.FiveStar {
				item.Rarity = 4
			}
		}
		// Registration in the original catalog is additive for known five-stars.
		if previous := c.items[item.ID]; previous.Rarity >= 5 && item.Rarity < 5 {
			item.Rarity = previous.Rarity
		}
		c.items[item.ID] = item
	}
	return nil
}
func loadCatalog(root string, profile serverProfile) (*catalogView, error) {
	p, ok := serverProfiles[profile.Key]
	if !ok {
		return nil, fmt.Errorf("无效的区服 %s", profile.Key)
	}
	c := &catalogView{profile: p, items: map[int]catalogItem{}, banners: map[int]poolInfo{}, version: catalogGeneration.Add(1)}
	for _, source := range []struct {
		name, cache string
		apply       func([]byte) error
	}{{"catalog.json", catalogFileName(p), c.addItems}, {"banners.json", bannersFileName(p), c.addBanners}} {
		data, err := catalogData.ReadFile("data/" + p.Key + "/" + source.name)
		if err != nil {
			return nil, err
		}
		if err = source.apply(data); err != nil {
			return nil, err
		}
		if root != "" {
			if data, err = os.ReadFile(filepath.Join(root, source.cache)); err == nil {
				_ = source.apply(data)
			}
		}
	}
	return c, nil
}
func travelerPlaceholder(id int) string { return fmt.Sprintf("旅人 #%d", id) }

func (c *catalogView) TravelerName(id int) string {
	if i := c.items[id]; i.Kind == "traveler" {
		return i.Name
	}
	return travelerPlaceholder(id)
}
func (c *catalogView) ItemName(id int) string {
	if i, ok := c.items[id]; ok {
		return i.Name
	}
	switch c.ItemKind(id) {
	case "traveler":
		return travelerPlaceholder(id)
	case "disc":
		return fmt.Sprintf("秘纹 #%d", id)
	}
	return fmt.Sprintf("物品 #%d", id)
}
func (c *catalogView) Rarity(id int) int {
	if id == hiddenPull {
		return 3
	}
	if i, ok := c.items[id]; ok {
		return i.Rarity
	}
	if c.IsFiveStar(id) {
		return 5
	}
	return 0
}
func (c *catalogView) IsFiveStar(id int) bool {
	if i, ok := c.items[id]; ok {
		return i.Rarity >= 5
	}
	return (id >= 161 && id < 200) || (id >= 214000 && id < 215000)
}
func (c *catalogView) IsGachaItem(id int) bool { return id != 997 && id != 998 && id != 999 }
func (c *catalogView) ItemKind(id int) string {
	if i := c.items[id]; i.Rarity >= 5 {
		return i.Kind
	}
	switch {
	case id >= 161 && id < 200:
		return "traveler"
	case id >= 214000 && id < 215000:
		return "disc"
	}
	return "unknown"
}

// Existing views remain valid for queries already in progress.
func (c *catalogView) registerItemNames(names map[int]string) (*catalogView, int) {
	out := *c
	count := 0
	for id, name := range names {
		if _, ok := c.items[id]; ok {
			continue
		}
		kind := c.ItemKind(id)
		if kind == "unknown" || strings.TrimSpace(name) == "" {
			continue
		}
		if count == 0 {
			out.items = maps.Clone(c.items)
			out.live = maps.Clone(c.live)
			if out.live == nil {
				out.live = make(map[int]catalogItem)
			}
			out.version = catalogGeneration.Add(1)
		}
		out.items[id] = catalogItem{ID: id, Name: name, Kind: kind, Rarity: 5}
		out.live[id] = out.items[id]
		count++
	}
	if count == 0 {
		return c, 0
	}
	return &out, count
}

var errCatalogSource = errors.New("请配置独立的资源快照服务")

func validCatalogSource(u *url.URL) bool {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return false
	}
	host := strings.TrimRight(strings.ToLower(u.Hostname()), ".")
	if u.Scheme == "http" && host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return false
	}
	for _, blocked := range []string{"stella.ennead.cc", "share.fnnas.net", "hhmx.cn", "beichen24a1.github.io", "beichen_24.github.io"} {
		if host == blocked || strings.HasSuffix(host, "."+blocked) {
			return false
		}
	}
	for _, part := range strings.Split(strings.ToLower(u.Path), "/") {
		// Raw/repo mirrors can include an owner after a prefix or an npm-style @.
		owner, _, _ := strings.Cut(strings.TrimPrefix(part, "@"), "@")
		if owner == "beichen24a1" || owner == "beichen_24" {
			return false
		}
	}
	return true
}

func catalogRedirect(req *http.Request, via []*http.Request) error {
	if !validCatalogSource(req.URL) || (len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme == "http") {
		return errCatalogSource
	}
	if len(via) >= 10 {
		return errors.New("资源服务重定向次数过多")
	}
	return nil
}

func fetchCatalogFile(ctx context.Context, client *http.Client, address string, limit int) ([]byte, error) {
	var last error
	for range 3 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			if errors.Is(err, errCatalogSource) {
				return nil, err
			}
			last = err
			continue
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			last = fmt.Errorf("资源服务 HTTP %d", res.StatusCode)
			if res.StatusCode < 500 {
				break
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, int64(limit)+1))
		res.Body.Close()
		if err != nil {
			last = err
			continue
		}
		if len(data) > limit {
			return nil, errors.New("资源快照过大")
		}
		return data, nil
	}
	return nil, last
}

// ResolveDataURL returns the configured snapshot URL, or an empty string when sync is disabled.
func ResolveDataURL(outputDir, baseURL string) string {
	base := strings.TrimSpace(os.Getenv("SS_CAFE_TRACKER_DATA_URL"))
	if base == "" {
		base = strings.TrimSpace(baseURL)
	}
	if base == "" {
		var config serverSettings
		_ = readDiskJSON(filepath.Join(outputDir, "server.json"), &config)
		base = strings.TrimSpace(config.DataURL)
	}
	switch strings.ToLower(base) {
	case "off", "none", "disabled":
		return ""
	case "":
		return DefaultDataURL
	}
	return base
}

func catalogHTTPClient(base *http.Client) *http.Client {
	if base == nil {
		base = http.DefaultClient
	}
	client := *base
	if client.Timeout < 15*time.Second {
		client.Timeout = 15 * time.Second
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := catalogRedirect(req, via); err != nil {
			return err
		}
		if base.CheckRedirect != nil {
			if err := base.CheckRedirect(req, via); err != nil {
				return err
			}
			return catalogRedirect(req, via)
		}
		return nil
	}
	return &client
}

func (s *store) refreshCatalog(ctx context.Context, current *catalogView, baseURL string, client *http.Client) (*catalogView, ResourcesSyncResult, error) {
	p := current.profile
	base := ResolveDataURL(s.root, baseURL)
	if base == "" {
		return current, ResourcesSyncResult{Offline: true}, nil
	}
	u, err := url.Parse(base)
	if err != nil || !validCatalogSource(u) {
		return current, ResourcesSyncResult{Failed: 1}, errCatalogSource
	}
	client = catalogHTTPClient(client)
	next, err := loadCatalog("", p)
	if err != nil {
		return current, ResourcesSyncResult{Failed: 1}, err
	}
	var files []diskUpdate
	for _, source := range []struct {
		name, cache string
		apply       func([]byte) error
	}{{"catalog.json", catalogFileName(p), next.addItems}, {"banners.json", bannersFileName(p), next.addBanners}} {
		data, e := fetchCatalogFile(ctx, client, u.JoinPath(p.Key, source.name).String(), 8<<20)
		if e != nil {
			if errors.Is(e, errCatalogSource) {
				return current, ResourcesSyncResult{Failed: 1}, e
			}
			if ctx.Err() != nil {
				return current, ResourcesSyncResult{}, ctx.Err()
			}
			return current, ResourcesSyncResult{Failed: 1}, nil
		}
		if e = source.apply(data); e != nil {
			return current, ResourcesSyncResult{Failed: 1}, e
		}
		files = append(files, diskUpdate{filepath.Join(s.root, source.cache), data})
	}
	next.live = current.live
	for id, item := range current.live {
		if _, ok := next.items[id]; !ok {
			next.items[id] = item
		}
	}
	err = s.transaction(ctx, func(tx *storageTx) error {
		var state map[string]json.RawMessage
		path := filepath.Join(s.root, "catalog_sync_state.json")
		_ = readDiskJSON(path, &state)
		if state == nil {
			state = map[string]json.RawMessage{}
		}
		var seen []int
		_ = json.Unmarshal(state["seen"], &seen)
		union := map[int]bool{}
		for _, id := range seen {
			union[id] = true
		}
		for id := range next.items {
			union[id] = true
		}
		state["seen"], _ = json.Marshal(sortedCatalogIDs(union))
		state["last_success"], _ = json.Marshal(time.Now().UTC().Format("2006-01-02T15:04:05+00:00"))
		data, err := encodeDiskJSON(state)
		if err != nil {
			return err
		}
		return replaceDiskFiles(append(files, diskUpdate{path, data}))
	})
	if err != nil {
		return current, ResourcesSyncResult{Failed: 1}, err
	}
	registered := 0
	for id := range next.items {
		if _, ok := current.items[id]; !ok {
			registered++
		}
	}
	result := ResourcesSyncResult{Registered: registered}
	s.syncMissingPortraits(ctx, client, u, next, &result)
	return next, result, nil
}
