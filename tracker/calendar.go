package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	calendarOrigin         = "https://stellasora.yostar.cn"
	calendarNewsAPI        = calendarOrigin + "/api/resource/news"
	calendarFresh          = 15 * time.Minute
	calendarRecent         = 14 * 24 * time.Hour
	calendarJSONLimit      = 3_000_000
	calendarIndexLimit     = 1_500_000
	calendarRequestTimeout = 8 * time.Second
	calendarRefreshTimeout = 50 * time.Second
)

type calendarStoredItem struct {
	CalendarItem
	Thumbnail string `json:"thumbnail"`
}

type calendarJobStarter func(label string, exclusive bool, work func(progress func(string)) (any, error)) (Operation, error)

type officialCalendar struct {
	outputDir  string
	offline    bool
	httpClient *http.Client
	now        func() time.Time
	emit       func(Event)
	startJob   calendarJobStarter

	mu       sync.Mutex
	items    []calendarStoredItem
	updated  int64
	loading  bool
	message  string
	cancel   context.CancelFunc
	pending  []CalendarData
	emitting bool
}

func newOfficialCalendar(outputDir string, offline bool, httpClient *http.Client, now func() time.Time, emit func(Event), startJob calendarJobStarter) *officialCalendar {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	if now == nil {
		now = time.Now
	}
	// Copy the client so the calendar's redirect policy cannot affect other callers.
	client := *httpClient
	client.CheckRedirect = func(request *http.Request, previous []*http.Request) error {
		if !calendarAllowedURL(request.URL) {
			return errors.New("官网资源重定向到了不支持的地址")
		}
		if httpClient.CheckRedirect != nil {
			if err := httpClient.CheckRedirect(request, previous); err != nil {
				return err
			}
			if !calendarAllowedURL(request.URL) {
				return errors.New("官网资源重定向到了不支持的地址")
			}
		}
		if len(previous) >= 10 {
			return errors.New("官网资源重定向次数过多")
		}
		return nil
	}
	calendar := &officialCalendar{
		outputDir: outputDir, offline: offline, httpClient: &client,
		now: now, emit: emit, startJob: startJob,
	}
	calendar.restore()
	return calendar
}

func calendarAllowedURL(parsed *url.URL) bool {
	if parsed == nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Opaque != "" {
		return false
	}
	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number != 443 {
			return false
		}
	}
	switch strings.ToLower(parsed.Hostname()) {
	case "stellasora.yostar.cn", "webusstatic.yo-star.com", "webstatic.yo-star.com":
		return true
	default:
		return false
	}
}

func calendarSafeAssetURL(value string) string {
	parsed, err := url.Parse(value)
	if err == nil && calendarAllowedURL(parsed) {
		return value
	}
	return ""
}

func (c *officialCalendar) readHTTP(ctx context.Context, address string, limit int64) ([]byte, error) {
	if calendarSafeAssetURL(address) == "" {
		return nil, errors.New("不支持的官网资源地址")
	}
	ctx, cancel := context.WithTimeout(ctx, calendarRequestTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Referer", calendarOrigin+"/")
	request.Header.Set("User-Agent", "Mozilla/5.0 StellaSoraTracker")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("官网资源请求失败（HTTP %d）", response.StatusCode)
	}
	return calendarReadLimited(response.Body, limit)
}

func calendarReadLimited(reader io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("官网资源超过大小限制")
	}
	return body, nil
}

func (c *officialCalendar) readJSON(ctx context.Context, address string) (json.RawMessage, error) {
	body, err := c.readHTTP(ctx, address, calendarJSONLimit)
	if err != nil {
		return nil, err
	}
	body = bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))
	var response map[string]json.RawMessage
	if !utf8.Valid(body) {
		return nil, errors.New("官网活动数据不是有效的 UTF-8")
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	var code any
	if json.Unmarshal(response["code"], &code) == nil {
		switch code {
		case float64(0), float64(200), false:
			return response["data"], nil
		}
	}
	return nil, errors.New("官网暂未返回有效活动数据")
}

func calendarArticleURL(id int) string {
	return calendarOrigin + "/news/" + strconv.Itoa(id)
}

func (c *officialCalendar) restore() {
	file, err := os.Open(filepath.Join(c.outputDir, "calendar", "index.json"))
	if err != nil {
		return
	}
	defer file.Close()
	body, err := calendarReadLimited(file, calendarIndexLimit)
	if err != nil {
		return
	}
	var index map[string]json.RawMessage
	var updated float64
	var entries []json.RawMessage
	latest := c.now().Add(24 * time.Hour)
	if !utf8.Valid(body) || json.Unmarshal(body, &index) != nil ||
		json.Unmarshal(index["updatedAt"], &updated) != nil || updated <= 0 ||
		updated > float64(latest.Unix())+float64(latest.Nanosecond())/1e9 ||
		json.Unmarshal(index["items"], &entries) != nil || entries == nil || len(entries) > 120 {
		return
	}
	items := make([]calendarStoredItem, 0, len(entries))
	for _, raw := range entries {
		item, valid := calendarRestoreItem(raw)
		if !valid {
			return
		}
		items = append(items, item)
	}
	c.items, c.updated = items, int64(updated)
}

func calendarRestoreItem(raw json.RawMessage) (calendarStoredItem, bool) {
	var fields map[string]json.RawMessage
	var item calendarStoredItem
	if json.Unmarshal(raw, &fields) != nil ||
		json.Unmarshal(fields["id"], &item.ID) != nil || item.ID <= 0 || item.ID >= 1_000_000_000 ||
		json.Unmarshal(fields["startAt"], &item.StartAt) != nil || item.StartAt <= 0 ||
		json.Unmarshal(fields["endAt"], &item.EndAt) != nil || item.EndAt <= item.StartAt || item.EndAt >= 40_000_000_000 {
		return calendarStoredItem{}, false
	}
	item.Kind = calendarJSONString(fields["kind"])
	switch item.Kind {
	case "event", "version", "permanent", "recruit":
	default:
		return calendarStoredItem{}, false
	}
	for key, target := range map[string]*string{
		"name": &item.Name, "title": &item.Title, "description": &item.Description,
	} {
		var value *string
		if json.Unmarshal(fields[key], &value) != nil || value == nil || utf8.RuneCountInString(*value) > 1000 {
			return calendarStoredItem{}, false
		}
		*target = *value
	}
	item.StartApproximate = bytes.Equal(fields["startApproximate"], []byte("true"))
	item.URL = calendarArticleURL(item.ID)
	item.Thumbnail = calendarJSONString(fields["thumbnail"])
	if name := calendarJSONString(fields["cover"]); calendarCoverName.MatchString(name) {
		item.Cover = name
	}
	return item, true
}

func calendarJSONString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func (c *officialCalendar) snapshot() CalendarData {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *officialCalendar) snapshotLocked() CalendarData {
	now := c.now()
	cutoff := now.Add(-calendarRecent)
	data := CalendarData{
		Items: make([]CalendarItem, 0, len(c.items)), UpdatedAt: c.updated, Loading: c.loading,
		Stale: c.updated != 0 && (c.message != "" || now.Sub(time.Unix(c.updated, 0)) > calendarFresh),
		Error: c.message, Offline: c.offline, Source: "星塔旅人国服官网", SourceURL: calendarOrigin,
	}
	for _, stored := range c.items {
		if time.Unix(stored.EndAt, 0).Before(cutoff) {
			continue
		}
		item := stored.CalendarItem
		item.Cover = ""
		if stored.Cover != "" {
			if info, err := os.Stat(c.coverPath(stored.Cover)); err == nil && info.Mode().IsRegular() {
				item.Cover = fmt.Sprintf("app://calendar/%s?v=%d", stored.Cover, info.ModTime().UnixNano())
			}
		}
		data.Items = append(data.Items, item)
	}
	return data
}

// publishAndUnlock queues the snapshot under the state lock and releases that
// lock before calling emit. Concurrent transitions are emitted in state order.
func (c *officialCalendar) publishAndUnlock() {
	if c.emit == nil {
		c.mu.Unlock()
		return
	}
	c.pending = append(c.pending, c.snapshotLocked())
	if c.emitting {
		c.mu.Unlock()
		return
	}
	c.emitting = true
	for len(c.pending) != 0 {
		data := c.pending[0]
		c.pending[0] = CalendarData{}
		c.pending = c.pending[1:]
		c.mu.Unlock()
		payload, _ := json.Marshal(data)
		c.emit(Event{Type: "event", Name: "calendar", Payload: payload})
		c.mu.Lock()
	}
	c.pending = nil
	c.emitting = false
	c.mu.Unlock()
}

func (result CalendarRefreshResult) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		OperationID string `json:"operationId,omitempty"`
		Loading     bool   `json:"loading,omitempty"`
		Cached      bool   `json:"cached,omitempty"`
	}{result.OperationID, result.Loading, result.Cached})
}

func (c *officialCalendar) refresh(force bool) (CalendarRefreshResult, error) {
	c.mu.Lock()
	if c.loading {
		c.mu.Unlock()
		return CalendarRefreshResult{Loading: true}, nil
	}
	if c.offline {
		c.message = "离线模式下尚无活动缓存，请联网后刷新。"
		if c.updated != 0 {
			c.message = "离线模式，显示已保存的活动日历。"
		}
		c.publishAndUnlock()
		return CalendarRefreshResult{Cached: true}, nil
	}
	if !force && c.updated != 0 && c.message == "" && c.now().Sub(time.Unix(c.updated, 0)) < calendarFresh {
		c.publishAndUnlock()
		return CalendarRefreshResult{Cached: true}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.cancel, c.loading, c.message = cancel, true, ""
	c.publishAndUnlock()

	work := func(progress func(string)) (any, error) {
		deadline, end := context.WithTimeout(ctx, calendarRefreshTimeout)
		defer end()
		items, stamp, err := c.update(deadline, progress)
		c.finish(items, stamp, err)
		return nil, err
	}
	var operation Operation
	var err error
	if c.startJob == nil {
		err = errors.New("活动日历任务未配置")
	} else {
		operation, err = c.startJob("刷新活动日历", false, work)
	}
	if err != nil {
		c.finish(nil, 0, err)
	}
	return CalendarRefreshResult{Operation: operation}, err
}

func (c *officialCalendar) finish(items []calendarStoredItem, stamp int64, err error) {
	c.mu.Lock()
	c.cancel()
	c.cancel, c.loading = nil, false
	if err == nil {
		c.items, c.updated = items, stamp
	} else {
		c.message = "暂时无法获取官网活动，请重试。"
		if c.updated != 0 {
			c.message += "已保留上次日历。"
		} else {
			c.message += "也可直接查看官网公告。"
		}
	}
	c.publishAndUnlock()
}

func (c *officialCalendar) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

func (c *officialCalendar) update(ctx context.Context, progress func(string)) ([]calendarStoredItem, int64, error) {
	rows := make(map[int]map[string]json.RawMessage)
	for page := 1; page <= 8; page++ {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		progress(fmt.Sprintf("正在读取官网活动公告（第 %d 页）", page))
		data, err := c.readJSON(ctx, calendarNewsAPI+"?index="+strconv.Itoa(page))
		if err != nil {
			return nil, 0, err
		}
		var list map[string]json.RawMessage
		var batch []json.RawMessage
		if json.Unmarshal(data, &list) != nil || json.Unmarshal(list["rows"], &batch) != nil || batch == nil {
			return nil, 0, errors.New("官网活动列表格式变化")
		}
		previous := len(rows)
		for _, raw := range batch {
			var row map[string]json.RawMessage
			var id *int
			if json.Unmarshal(raw, &row) == nil && json.Unmarshal(row["id"], &id) == nil && id != nil {
				rows[*id] = row
			}
		}
		if len(rows) == previous {
			break
		}
	}
	if len(rows) == 0 {
		return nil, 0, errors.New("官网活动列表暂不可用")
	}
	parsed := make([]calendarStoredItem, 0, len(rows))
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if item, ok := parseCalendarAnnouncement(row); ok {
			parsed = append(parsed, item)
		}
	}
	if len(parsed) == 0 {
		return nil, 0, errors.New("暂未识别出公告中的活动时间，请查看官网公告")
	}
	items := calendarUniqueItems(parsed, c.now().Add(-calendarRecent))
	progress("正在缓存活动主视觉与封面")
	c.cacheCovers(ctx, items)
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	stamp := c.now().Unix()
	index := struct {
		Version int                  `json:"version"`
		Updated int64                `json:"updatedAt"`
		Items   []calendarStoredItem `json:"items"`
	}{1, stamp, items}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(index); err != nil {
		return nil, 0, err
	}
	path := filepath.Join(c.outputDir, "calendar", "index.json")
	if err := calendarWriteAtomic(path, bytes.TrimSuffix(data.Bytes(), []byte("\n"))); err != nil {
		return nil, 0, err
	}
	progress(fmt.Sprintf("已更新 %d 项官网活动", len(items)))
	return items, stamp, nil
}

func calendarWriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".calendar-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
