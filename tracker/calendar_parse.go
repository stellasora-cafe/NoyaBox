package tracker

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

var (
	calendarDate        = regexp.MustCompile(`(\p{Nd}{4})[年./-](\p{Nd}{1,2})[月./-](\p{Nd}{1,2})日?`)
	calendarClock       = regexp.MustCompile(`^(\p{Nd}{1,2})[:：](\p{Nd}{2})`)
	calendarChinaTime   = time.FixedZone("UTC+8", 8*60*60)
	calendarHTMLEscapes = strings.NewReplacer(`\n`, " ", `\r`, " ")
)

func calendarArticleText(value string) (string, []string) {
	tokenizer := html.NewTokenizer(strings.NewReader(calendarLimitText(value, 2_000_000)))
	var text strings.Builder
	var images []string
	var hidden string
	for {
		switch token := tokenizer.Next(); token {
		case html.ErrorToken:
			return calendarHTMLEscapes.Replace(text.String()), images
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, hasAttributes := tokenizer.TagName()
			switch name := string(tag); name {
			case "script", "style":
				if token == html.StartTagToken {
					hidden = name
					continue
				}
			case "p", "div", "br", "li":
				text.WriteByte('\n')
			case "img":
				var src string
				for hasAttributes {
					var key, value []byte
					key, value, hasAttributes = tokenizer.TagAttr()
					if string(key) == "src" {
						src = string(value)
					}
				}
				images = append(images, src)
			}
			// Only script and style are raw text in the announcement extractor.
			tokenizer.NextIsNotRawText()
		case html.EndTagToken:
			tag, _ := tokenizer.TagName()
			if string(tag) == hidden {
				hidden = ""
			}
		case html.TextToken:
			if hidden == "" {
				text.Write(tokenizer.Text())
			}
		}
	}
}

func calendarLimitText(text string, n int) string {
	for i := range text {
		if n == 0 {
			return text[:i]
		}
		n--
	}
	return text
}

func calendarSpace(r rune) bool {
	return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f)
}

func calendarContainsAny(text string, words ...string) bool {
	for _, word := range words {
		if strings.Contains(text, word) {
			return true
		}
	}
	return false
}

func parseCalendarAnnouncement(row map[string]json.RawMessage) (calendarStoredItem, bool) {
	var id int
	if json.Unmarshal(row["id"], &id) != nil || id <= 0 || id >= 1_000_000_000 {
		return calendarStoredItem{}, false
	}
	rawTitle, _ := calendarArticleText(calendarJSONString(row["title"]))
	title := calendarLimitText(strings.Join(strings.FieldsFunc(rawTitle, calendarSpace), " "), 200)
	if !calendarContainsAny(title, "活动", "招募", "灾变防线", "猎影合围") ||
		calendarContainsAny(title, "维护公告", "商品", "上新", "礼包", "充值", "兑换码", "问卷", "补偿", "预告") {
		return calendarStoredItem{}, false
	}
	body := calendarJSONString(row["description"])
	if body == "" {
		body = calendarJSONString(row["content"])
	}
	text, _ := calendarArticleText(body)
	start, end, approximate, ok := calendarTimeWindow(text)
	if !ok {
		return calendarStoredItem{}, false
	}
	kind := "event"
	switch {
	case calendarContainsAny(title, "灾变防线", "猎影合围", "创业激励基金"):
		kind = "permanent"
	case strings.Contains(title, "招募"):
		kind = "recruit"
	case strings.Contains(title, "一览"):
		kind = "version"
	}
	name := title
	for _, pair := range [][2]string{{"「", "」"}, {"【", "】"}, {"[", "]"}, {"《", "》"}} {
		if rest, ok := strings.CutPrefix(title, pair[0]); ok {
			if inside, _, found := strings.Cut(rest, pair[1]); found {
				name = strings.TrimFunc(inside, calendarSpace)
				break
			}
		}
	}
	return calendarStoredItem{
		CalendarItem: CalendarItem{
			ID: id, Name: name, Title: title, Kind: kind, StartAt: start, EndAt: end, StartApproximate: approximate,
			Description: calendarLimitText(strings.Join(strings.FieldsFunc(text, calendarSpace), " "), 260),
			URL:         calendarArticleURL(id),
		},
		Thumbnail: calendarSafeAssetURL(calendarJSONString(row["thumbnail"])),
	}, true
}

func calendarTimeWindow(text string) (start, end int64, approximate, ok bool) {
	firstLabel := len(text)
	for _, label := range []string{"活动时间", "开放时间", "招募时间", "活动期间"} {
		if at := strings.Index(text, label); at >= 0 && at < firstLabel {
			firstLabel = at
		}
	}
	if firstLabel < len(text) {
		text = calendarLimitText(text[firstLabel:], 350)
	}
	dates := calendarDate.FindAllStringSubmatchIndex(text, -1)
	for i := 1; i < len(dates); i++ {
		first, last := dates[i-1], dates[i]
		between := text[first[1]:last[0]]
		if !strings.ContainsAny(between, "~～至—–-") {
			continue
		}
		startClock := calendarClock.FindStringSubmatch(strings.TrimLeftFunc(between, calendarSpace))
		endClock := calendarClock.FindStringSubmatch(strings.TrimLeftFunc(text[last[1]:], calendarSpace))
		if endClock == nil {
			continue
		}
		start, startOK := calendarParseTime(text, first, startClock)
		end, endOK := calendarParseTime(text, last, endClock)
		if startOK && endOK && end.After(start) {
			return start.Unix(), end.Unix() + 60, startClock == nil, true
		}
	}
	return 0, 0, false, false
}

func calendarParseTime(text string, date []int, clock []string) (time.Time, bool) {
	year := calendarDecimal(text[date[2]:date[3]])
	month := time.Month(calendarDecimal(text[date[4]:date[5]]))
	day := calendarDecimal(text[date[6]:date[7]])
	var hour, minute int
	if clock != nil {
		hour, minute = calendarDecimal(clock[1]), calendarDecimal(clock[2])
	}
	value := time.Date(year, month, day, hour, minute, 0, 0, calendarChinaTime)
	return value, year > 0 && value.Year() == year && value.Month() == month && value.Day() == day &&
		value.Hour() == hour && value.Minute() == minute
}

// The date and clock patterns accept Unicode decimal digits independently of script.
func calendarDecimal(text string) int {
	value := 0
	for _, digit := range text {
		number := int(digit - '0')
		if digit > '9' {
			if digit <= 0xffff {
				for _, digits := range unicode.Digit.R16 {
					if uint16(digit) >= digits.Lo && uint16(digit) <= digits.Hi {
						number = int((uint16(digit)-digits.Lo)/digits.Stride) % 10
						break
					}
				}
			} else {
				for _, digits := range unicode.Digit.R32 {
					if uint32(digit) >= digits.Lo && uint32(digit) <= digits.Hi {
						number = int((uint32(digit)-digits.Lo)/digits.Stride) % 10
						break
					}
				}
			}
		}
		value = value*10 + number
	}
	return value
}

func calendarUniqueItems(parsed []calendarStoredItem, cutoff time.Time) []calendarStoredItem {
	type calendarKey struct {
		name, kind string
		start, end int64
	}
	unique := make(map[calendarKey]calendarStoredItem)
	for _, item := range parsed {
		if time.Unix(item.EndAt, 0).Before(cutoff) {
			continue
		}
		key := calendarKey{item.Name, item.Kind, item.StartAt, item.EndAt}
		if item.ID > unique[key].ID {
			unique[key] = item
		}
	}
	items := make([]calendarStoredItem, 0, len(unique))
	for _, item := range unique {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b calendarStoredItem) int {
		if result := cmp.Compare(a.StartAt, b.StartAt); result != 0 {
			return result
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return items[:min(len(items), 100)]
}
