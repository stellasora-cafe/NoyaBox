package tracker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/webp"
)

var calendarTestNow = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

const calendarTestWindow = "2026年12月1日 10:20～2026年12月3日 03:59"

type calendarTestTransport func(*http.Request) (*http.Response, error)

func (transport calendarTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func calendarTestResponse(status int, body io.Reader) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(body)}
}

func calendarTestJSON(body string) *http.Response {
	return calendarTestResponse(http.StatusOK, strings.NewReader(body))
}

func calendarTestRow(id int, title, thumbnail string) string {
	return fmt.Sprintf(`{"id":%d,"title":%q,"description":%q,"thumbnail":%q}`, id, title, calendarTestWindow, thumbnail)
}

type calendarTestJobs struct {
	t        *testing.T
	calls    int
	workErr  error
	progress []string
}

func (jobs *calendarTestJobs) start(label string, exclusive bool, work func(func(string)) (any, error)) (Operation, error) {
	jobs.t.Helper()
	if label != "刷新活动日历" || exclusive {
		jobs.t.Fatalf("unexpected calendar job (%q, exclusive=%v)", label, exclusive)
	}
	jobs.calls++
	result, err := work(func(message string) { jobs.progress = append(jobs.progress, message) })
	if result != nil {
		jobs.t.Fatalf("unexpected job result %v", result)
	}
	jobs.workErr = err
	return Operation{OperationID: "calendar-test"}, nil
}

func calendarTestEvent(t *testing.T, event Event) CalendarData {
	t.Helper()
	var data CalendarData
	if event.Type != "event" || event.Name != "calendar" {
		t.Fatalf("unexpected event %+v", event)
	}
	if err := json.Unmarshal(event.Payload, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCalendarAnnouncement(t *testing.T) {
	html := `<div>A&amp;B<script>ignore<img src="script.png"></script><style>.x{display:none}</style><p>C\nD<br/>E\rF<li><img src="real&amp;cover.png"></li>`
	text, images := calendarArticleText(html)
	if text != "\nA&B\nC D\nE F\n" || !reflect.DeepEqual(images, []string{"real&cover.png"}) {
		t.Fatalf("unexpected article text %q and images %#v", text, images)
	}

	expectedStart := time.Date(2026, 12, 1, 2, 20, 0, 0, time.UTC).Unix()
	expectedEnd := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC).Unix()
	for _, tc := range []struct {
		name, title, description string
		kind, itemName           string
		approximate              bool
	}{
		{"event", "「 潮汐 」活动", calendarTestWindow, "event", "潮汐", false},
		{"recruit", "【远行】招募", "招募时间 2026年12月1日～2026年12月3日 03:59", "recruit", "远行", true},
		{"unicode", "[行旅]活动一览", "活动期间 ２０２６年１２月１日 １０：２０至２０２６年１２月３日 ０３：５９", "version", "行旅", false},
		{"permanent", "《防线》灾变防线招募", calendarTestWindow, "permanent", "防线", false},
		{"excluded", "活动预告", calendarTestWindow, "", "", false},
		{"end_time_required", "新活动", "开放时间 2026年12月1日 10:20～2026年12月3日", "", "", false},
		{"invalid_date", "新活动", "2026年11月31日 10:20～2026年12月3日 03:59", "", "", false},
		{"invalid_clock", "新活动", "2026年12月1日 10:20～2026年12月3日 03:60", "", "", false},
		{"window_limit", "新活动", calendarTestWindow + "活动时间" + strings.Repeat("字", 346) + calendarTestWindow, "", "", false},
		{"earliest_label", "新活动", calendarTestWindow + "开放时间" + calendarTestWindow + strings.Repeat("字", 350) + "活动时间", "event", "新活动", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var row map[string]json.RawMessage
			input := fmt.Sprintf(`{"id":10,"title":%q,"description":"","content":%q}`, tc.title, tc.description)
			if err := json.Unmarshal([]byte(input), &row); err != nil {
				t.Fatal(err)
			}
			item, ok := parseCalendarAnnouncement(row)
			if tc.kind == "" {
				if ok {
					t.Fatalf("unexpected item %+v", item)
				}
				return
			}
			start := expectedStart
			if tc.approximate {
				start = time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC).Unix()
			}
			if !ok || item.Kind != tc.kind || item.Name != tc.itemName || item.StartApproximate != tc.approximate ||
				item.StartAt != start || item.EndAt != expectedEnd || item.URL != calendarOrigin+"/news/10" {
				t.Fatalf("unexpected announcement %+v (valid=%v)", item, ok)
			}
		})
	}
}

func TestCalendarRefreshPagination(t *testing.T) {
	for _, stop := range []string{"duplicates", "empty", "page_limit"} {
		t.Run(stop, func(t *testing.T) {
			var pages []string
			var snapshots []CalendarData
			jobs := calendarTestJobs{t: t}
			transport := calendarTestTransport(func(request *http.Request) (*http.Response, error) {
				if request.Header.Get("Referer") != calendarOrigin+"/" ||
					request.Header.Get("User-Agent") != "Mozilla/5.0 StellaSoraTracker" {
					return nil, errors.New("missing official HTTP headers")
				}
				if deadline, ok := request.Context().Deadline(); !ok || time.Until(deadline) > 8*time.Second {
					return nil, errors.New("missing request timeout")
				}
				switch page := request.URL.Query().Get("index"); page {
				case "":
					return calendarTestJSON(`{"code":0,"data":{"news":{}}}`), nil
				case "1":
					pages = append(pages, page)
					rows := calendarTestRow(1, "【重名】旧活动", "") + "," + calendarTestRow(2, "【同页】旧活动", "")
					return calendarTestJSON("\xef\xbb\xbf" + `{"code":200,"data":{"rows":[null,{"id":false},` + rows + `]}}`), nil
				case "2":
					pages = append(pages, page)
					rows := calendarTestRow(3, "【重名】新版活动", "")
					return calendarTestJSON(`{"code":0,"data":{"rows":[` + rows + `]}}`), nil
				default:
					pages = append(pages, page)
					rows := ""
					switch stop {
					case "duplicates":
						rows = calendarTestRow(2, "【同页】改版活动", "")
					case "page_limit":
						rows = `{"id":` + page + `,"title":"维护公告"}`
						if page == "3" {
							rows = `{"id":30,"title":"维护公告"}`
						}
					}
					return calendarTestJSON(`{"code":0,"data":{"rows":[` + rows + `]}}`), nil
				}
			})
			calendar := newOfficialCalendar(t.TempDir(), false, &http.Client{Transport: transport}, func() time.Time {
				return calendarTestNow
			}, func(event Event) {
				snapshots = append(snapshots, calendarTestEvent(t, event))
			}, jobs.start)
			result, err := calendar.refresh(false)
			if err != nil || result.OperationID != "calendar-test" || jobs.workErr != nil {
				t.Fatalf("refresh=%+v start=%v work=%v", result, err, jobs.workErr)
			}
			wantPages := "1,2,3"
			if stop == "page_limit" {
				wantPages = "1,2,3,4,5,6,7,8"
			}
			if strings.Join(pages, ",") != wantPages {
				t.Fatalf("unexpected pages %v, want %s", pages, wantPages)
			}
			if len(snapshots) != 2 || !snapshots[0].Loading || snapshots[1].Loading {
				t.Fatalf("unexpected calendar transitions %+v", snapshots)
			}
			items := snapshots[1].Items
			if len(items) != 2 || items[0].ID != 2 || items[1].ID != 3 ||
				(stop == "duplicates" && items[0].Title != "【同页】改版活动") {
				t.Fatalf("wrong ID deduplication, event deduplication or ordering: %+v", items)
			}
			if got := jobs.progress[len(jobs.progress)-1]; got != "已更新 2 项官网活动" {
				t.Fatalf("unexpected progress %q", got)
			}
			restored := newOfficialCalendar(calendar.outputDir, false, nil, calendar.now, nil, nil)
			if !reflect.DeepEqual(restored.snapshot(), snapshots[1]) {
				t.Fatalf("saved index did not round-trip: %+v", restored.snapshot())
			}
		})
	}
}

func TestCalendarRedirectAllowlist(t *testing.T) {
	for _, tc := range []struct {
		address string
		allowed bool
	}{
		{"https://webstatic.yo-star.com:443/image", true},
		{"https://WEBUSSTATIC.YO-STAR.COM/image", true},
		{"https://untrusted.example/image", false},
		{"https://webstatic.yo-star.com.untrusted.example/image", false},
		{"http://stellasora.yostar.cn/image", false},
		{"https://webstatic.yo-star.com:444/image", false},
		{"https://@stellasora.yostar.cn/image", false},
	} {
		t.Run(tc.address, func(t *testing.T) {
			var requests int
			transport := calendarTestTransport(func(request *http.Request) (*http.Response, error) {
				requests++
				if requests == 1 {
					response := calendarTestResponse(http.StatusFound, strings.NewReader(""))
					response.Header.Set("Location", tc.address)
					return response, nil
				}
				return calendarTestJSON(`{}`), nil
			})
			calendar := newOfficialCalendar(t.TempDir(), false, &http.Client{Transport: transport}, nil, nil, nil)
			_, err := calendar.readHTTP(context.Background(), calendarNewsAPI, 100)
			if tc.allowed {
				if err != nil || requests != 2 {
					t.Fatalf("allowed redirect: requests=%d err=%v", requests, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "重定向到了不支持的地址") || requests != 1 {
				t.Fatalf("rejected redirect: requests=%d err=%v", requests, err)
			}
		})
	}
}

func calendarTestPNG(t *testing.T) []byte {
	t.Helper()
	source := image.NewNRGBA(image.Rect(0, 0, 2, 1101))
	for y := range 1101 {
		for x := range 2 {
			source.SetNRGBA(x, y, color.NRGBA{R: 200, G: 50, B: 80, A: 128})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func TestCalendarCoverCache(t *testing.T) {
	const thumbnail = "https://webstatic.yo-star.com/thumbnail.png"
	const detail = "https://webusstatic.yo-star.com/detail.png"
	pngBody := calendarTestPNG(t)
	oversizedPixels := bytes.Clone(pngBody)
	binary.BigEndian.PutUint32(oversizedPixels[16:20], 40_000)
	binary.BigEndian.PutUint32(oversizedPixels[29:33], crc32.ChecksumIEEE(oversizedPixels[12:29]))
	if _, err := calendarEncodeCover(oversizedPixels); err == nil || err.Error() != "活动图片过大" {
		t.Fatalf("oversized dimensions were not rejected before decode: %v", err)
	}

	for _, tc := range []struct {
		name, selected string
		body           []byte
		valid          bool
	}{
		{"detail_first", detail, pngBody, true},
		{"thumbnail_when_no_safe_detail", thumbnail, pngBody, true},
		{"corrupt_detail_keeps_announcement", detail, []byte("not an image"), false},
		{"oversized_image_body", detail, bytes.Repeat([]byte{'x'}, calendarImageLimit+1), false},
		{"oversized_image_dimensions", detail, oversizedPixels, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			jobs := calendarTestJobs{t: t}
			imageRequests := 0
			transport := calendarTestTransport(func(request *http.Request) (*http.Response, error) {
				switch address := request.URL.String(); address {
				case calendarNewsAPI + "?index=1":
					return calendarTestJSON(`{"code":0,"data":{"rows":[` + calendarTestRow(1, "【封面】活动", thumbnail) + `]}}`), nil
				case calendarNewsAPI + "?index=2":
					return calendarTestJSON(`{"code":0,"data":{"rows":[]}}`), nil
				case calendarNewsAPI + "/1":
					content := `<script><img src="https://webstatic.yo-star.com/hidden.png"></script><img src="http://untrusted.example/image">`
					if tc.selected == detail {
						content += `<img src="` + detail + `"><img src="` + thumbnail + `">`
					}
					response, err := json.Marshal(map[string]any{"code": 0, "data": map[string]any{"news": map[string]string{"content": content}}})
					if err != nil {
						return nil, err
					}
					return calendarTestResponse(http.StatusOK, bytes.NewReader(response)), nil
				case tc.selected:
					imageRequests++
					return calendarTestResponse(http.StatusOK, bytes.NewReader(tc.body)), nil
				default:
					return nil, fmt.Errorf("unexpected request %s", address)
				}
			})
			calendar := newOfficialCalendar(t.TempDir(), false, &http.Client{Transport: transport}, func() time.Time {
				return calendarTestNow
			}, nil, jobs.start)
			refresh := func() CalendarItem {
				t.Helper()
				if _, err := calendar.refresh(true); err != nil || jobs.workErr != nil {
					t.Fatalf("refresh start=%v work=%v", err, jobs.workErr)
				}
				items := calendar.snapshot().Items
				if len(items) != 1 || items[0].ID != 1 {
					t.Fatalf("announcement missing: %+v", items)
				}
				return items[0]
			}
			item := refresh()
			if imageRequests != 1 {
				t.Fatalf("unexpected number of image requests %d", imageRequests)
			}
			if !tc.valid {
				if item.Cover != "" {
					t.Fatalf("unexpected cover %q", item.Cover)
				}
				return
			}
			filename := fmt.Sprintf("%x.webp", sha256.Sum256([]byte(tc.selected)))
			if !strings.HasPrefix(item.Cover, "app://calendar/"+filename+"?v=") {
				t.Fatalf("unexpected cover URL: %s", item.Cover)
			}
			path := calendar.coverPath(filename)
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(body) < 16 || string(body[8:16]) != "WEBPVP8L" {
				t.Fatal("new cover is missing the VP8L WebP chunk")
			}
			decoded, err := webp.Decode(bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if decoded.Bounds() != image.Rect(0, 0, 2, 1100) {
				t.Fatalf("unexpected thumbnail bounds %v", decoded.Bounds())
			}
			r, g, b, a := decoded.At(0, 0).RGBA()
			if a != 0xffff || r>>8 < 198 || r>>8 > 201 || g>>8 < 48 || g>>8 > 51 || b>>8 < 78 || b>>8 > 81 {
				t.Fatalf("unexpected opaque RGB pixel (%d, %d, %d, %d)", r>>8, g>>8, b>>8, a>>8)
			}
			for _, age := range []time.Duration{24 * time.Hour, 24*time.Hour + time.Second} {
				stamp := calendarTestNow.Add(-age)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				refresh()
			}
			if imageRequests != 2 {
				t.Fatalf("fresh and expired cover were not distinguished: %d requests", imageRequests)
			}
		})
	}
}

func TestCalendarBaseline(t *testing.T) {
	const fixtures = "testdata/baseline"
	output := t.TempDir()
	index, err := os.ReadFile(filepath.Join(fixtures, "input", "calendar", "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := calendarWriteAtomic(filepath.Join(output, "calendar", "index.json"), index); err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Covers map[string]struct {
			File   string `json:"file"`
			Mtime  int64  `json:"mtimeNs"`
			Base64 string `json:"contentBase64"`
		} `json:"calendarCovers"`
	}
	raw, err := os.ReadFile(filepath.Join(fixtures, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	for key, chunk := range map[string]string{"legacy": "VP8 ", "lossless": "VP8L"} {
		cover := manifest.Covers[key]
		body, err := base64.StdEncoding.DecodeString(cover.Base64)
		if err != nil {
			t.Fatal(err)
		}
		if len(body) < 16 || string(body[12:16]) != chunk {
			t.Fatalf("unexpected WebP encoding in fixture %s", key)
		}
		picture, err := webp.Decode(bytes.NewReader(body))
		if err != nil || picture.Bounds() != image.Rect(0, 0, 2, 2) {
			t.Fatalf("decode %s cover: %v", key, err)
		}
		path := filepath.Join(output, cover.File)
		if err := calendarWriteAtomic(path, body); err != nil {
			t.Fatal(err)
		}
		modified := time.Unix(0, cover.Mtime)
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	var golden struct {
		Cases map[string]struct {
			Response struct {
				Result any `json:"result"`
			} `json:"response"`
		} `json:"cases"`
	}
	raw, err = os.ReadFile(filepath.Join(fixtures, "expected", "responses.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}
	calendar := newOfficialCalendar(output, true, nil, func() time.Time { return calendarTestNow }, nil, nil)
	encoded, err := json.Marshal(calendar.snapshot())
	if err != nil {
		t.Fatal(err)
	}
	var got any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if want := golden.Cases["calendar"].Response.Result; !reflect.DeepEqual(got, want) {
		t.Fatalf("calendar.get did not match the frozen Python response: %s", encoded)
	}
}

func TestCalendarCacheAndOffline(t *testing.T) {
	output := t.TempDir()
	index := fmt.Sprintf(`{"version":1,"updatedAt":%d.75,"items":[{"id":5,"name":"活动","title":"活动","kind":"event","description":"","startAt":%d,"endAt":%d}]}`,
		calendarTestNow.Unix(), calendarTestNow.Unix(), calendarTestNow.Add(time.Hour).Unix())
	if err := calendarWriteAtomic(filepath.Join(output, "calendar", "index.json"), []byte(index)); err != nil {
		t.Fatal(err)
	}
	var snapshots []CalendarData
	emit := func(event Event) { snapshots = append(snapshots, calendarTestEvent(t, event)) }
	now := calendarTestNow.Add(15*time.Minute - time.Second)
	clock := func() time.Time { return now }
	jobs := calendarTestJobs{t: t}
	transport := calendarTestTransport(func(request *http.Request) (*http.Response, error) {
		return calendarTestResponse(http.StatusServiceUnavailable, strings.NewReader("")), nil
	})
	calendar := newOfficialCalendar(output, false, &http.Client{Transport: transport}, clock, emit, jobs.start)
	result, err := calendar.refresh(false)
	cached, marshalErr := json.Marshal(result)
	if err != nil || marshalErr != nil || string(cached) != `{"cached":true}` || jobs.calls != 0 ||
		len(snapshots) != 1 || snapshots[0].Stale || snapshots[0].UpdatedAt != calendarTestNow.Unix() {
		t.Fatalf("fresh cache result=%s refresh=%v marshal=%v snapshots=%+v", cached, err, marshalErr, snapshots)
	}
	now = calendarTestNow.Add(15 * time.Minute)
	if calendar.snapshot().Stale {
		t.Fatal("15-minute boundary should not be stale")
	}
	now = now.Add(time.Nanosecond)
	if !calendar.snapshot().Stale {
		t.Fatal("cache should be stale immediately after the 15-minute boundary")
	}
	result, err = calendar.refresh(false)
	if err != nil || result.Cached || jobs.calls != 1 || jobs.workErr == nil || len(snapshots) != 3 ||
		!snapshots[1].Loading || snapshots[2].Loading || !snapshots[2].Stale ||
		snapshots[2].Error != "暂时无法获取官网活动，请重试。已保留上次日历。" ||
		!reflect.DeepEqual(snapshots[0].Items, snapshots[2].Items) {
		t.Fatalf("failed refresh result=%+v err=%v work=%v snapshots=%+v", result, err, jobs.workErr, snapshots)
	}
	for _, cached := range []bool{true, false} {
		root := output
		if !cached {
			root = t.TempDir()
		}
		offline := newOfficialCalendar(root, true, nil, clock, emit, jobs.start)
		result, err := offline.refresh(true)
		data := snapshots[len(snapshots)-1]
		want := "离线模式下尚无活动缓存，请联网后刷新。"
		if cached {
			want = "离线模式，显示已保存的活动日历。"
		}
		if err != nil || !result.Cached || jobs.calls != 1 || !data.Offline || data.Stale != cached ||
			data.Error != want || (len(data.Items) != 0) != cached {
			t.Fatalf("offline refresh result=%+v err=%v snapshot=%+v", result, err, data)
		}
	}
}

func TestCalendarInvalidIndex(t *testing.T) {
	const item = `{"id":5,"name":"活动","title":"活动","description":"","kind":"event","startAt":100,"endAt":200}`
	stamp := calendarTestNow.Unix()
	for _, tc := range []struct {
		name, updated, items string
	}{
		{"future_stamp", fmt.Sprint(stamp + 86_401), item},
		{"infinite_stamp", "1e999", item},
		{"too_many_items", fmt.Sprint(stamp), strings.Repeat(item+",", 120) + item},
		{"invalid_item_after_valid_item", fmt.Sprint(stamp), item + `,{"id":true}`},
		{"null_description", fmt.Sprint(stamp), strings.Replace(item, `"description":""`, `"description":null`, 1)},
		{"invalid_kind", fmt.Sprint(stamp), strings.Replace(item, `"event"`, `"other"`, 1)},
		{"invalid_window", fmt.Sprint(stamp), strings.Replace(item, `"endAt":200`, `"endAt":99`, 1)},
		{"oversized_file", fmt.Sprint(stamp), item + strings.Repeat(" ", calendarIndexLimit)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := t.TempDir()
			index := fmt.Sprintf(`{"updatedAt":%s,"items":[%s]}`, tc.updated, tc.items)
			if err := calendarWriteAtomic(filepath.Join(output, "calendar", "index.json"), []byte(index)); err != nil {
				t.Fatal(err)
			}
			calendar := newOfficialCalendar(output, false, nil, func() time.Time { return calendarTestNow }, nil, nil)
			if data := calendar.snapshot(); data.UpdatedAt != 0 || data.Items == nil || len(data.Items) != 0 {
				t.Fatalf("invalid cache was restored: %+v", data)
			}
		})
	}
}

func TestCalendarStopAndLoading(t *testing.T) {
	requested := make(chan struct{})
	completed := make(chan error, 1)
	transport := calendarTestTransport(func(request *http.Request) (*http.Response, error) {
		close(requested)
		<-request.Context().Done()
		return nil, request.Context().Err()
	})
	start := func(_ string, _ bool, work func(func(string)) (any, error)) (Operation, error) {
		go func() {
			_, err := work(func(string) {})
			completed <- err
		}()
		return Operation{OperationID: "in-flight"}, nil
	}
	calendar := newOfficialCalendar(t.TempDir(), false, &http.Client{Transport: transport}, nil, nil, start)
	t.Cleanup(calendar.stop)
	if result, err := calendar.refresh(true); err != nil || result.OperationID != "in-flight" {
		t.Fatalf("refresh=%+v err=%v", result, err)
	}
	select {
	case <-requested:
	case <-time.After(3 * time.Second):
		t.Fatal("calendar request did not start")
	}
	result, err := calendar.refresh(true)
	body, marshalErr := json.Marshal(result)
	if err != nil || marshalErr != nil || string(body) != `{"loading":true}` {
		t.Fatalf("duplicate refresh=%s err=%v marshal=%v", body, err, marshalErr)
	}
	calendar.stop()
	select {
	case err := <-completed:
		if !errors.Is(err, context.Canceled) || calendar.snapshot().Loading {
			t.Fatalf("cancelled refresh error=%v state=%+v", err, calendar.snapshot())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("calendar stop did not cancel the request")
	}
}
