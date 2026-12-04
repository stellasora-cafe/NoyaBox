package tracker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/HugoSmits86/nativewebp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const calendarImageLimit = 8_000_000

var calendarCoverName = regexp.MustCompile(`^[a-f0-9]{64}\.webp$`)

func (c *officialCalendar) coverPath(name string) string {
	return filepath.Join(c.outputDir, "calendar", "images", name)
}

func (c *officialCalendar) cacheCovers(ctx context.Context, items []calendarStoredItem) {
	jobs := make(chan int, len(items))
	for i := range items {
		jobs <- i
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(4, len(items)) {
		workers.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				items[i].Cover = c.cacheCover(ctx, items[i])
			}
		})
	}
	workers.Wait()
}

func (c *officialCalendar) cacheCover(ctx context.Context, item calendarStoredItem) string {
	address := item.Thumbnail
	if data, err := c.readJSON(ctx, calendarNewsAPI+"/"+strconv.Itoa(item.ID)); err == nil {
		var detail struct {
			News struct {
				Content json.RawMessage `json:"content"`
			} `json:"news"`
		}
		if json.Unmarshal(data, &detail) == nil {
			_, candidates := calendarArticleText(calendarJSONString(detail.News.Content))
			for _, candidate := range candidates {
				if safe := calendarSafeAssetURL(candidate); safe != "" {
					address = safe
					break
				}
			}
		}
	}
	if address == "" || ctx.Err() != nil {
		return ""
	}
	digest := sha256.Sum256([]byte(address))
	name := hex.EncodeToString(digest[:]) + ".webp"
	path := c.coverPath(name)
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && c.now().Sub(info.ModTime()) <= 24*time.Hour {
		return name
	}
	body, err := c.readHTTP(ctx, address, calendarImageLimit)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	rendered, err := calendarEncodeCover(body)
	if err != nil || ctx.Err() != nil || calendarWriteAtomic(path, rendered) != nil {
		return ""
	}
	return name
}

func calendarEncodeCover(body []byte) ([]byte, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > 32_000_000/config.Height {
		return nil, errors.New("活动图片过大")
	}
	original, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	bounds := original.Bounds()
	width, height := calendarThumbnailSize(bounds.Dx(), bounds.Dy())
	resized := image.NewNRGBA(image.Rect(0, 0, width, height))
	if width == bounds.Dx() && height == bounds.Dy() {
		draw.Draw(resized, resized.Bounds(), original, bounds.Min, draw.Src)
	} else {
		draw.ApproxBiLinear.Scale(resized, resized.Bounds(), original, bounds, draw.Src, nil)
	}
	// Match RGB conversion by keeping the straight color channels and making them opaque.
	for i := 3; i < len(resized.Pix); i += 4 {
		resized.Pix[i] = 255
	}
	opaque := &image.RGBA{Pix: resized.Pix, Stride: resized.Stride, Rect: resized.Rect}
	var encoded bytes.Buffer
	if err := nativewebp.Encode(&encoded, opaque, nil); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}

func calendarThumbnailSize(width, height int) (int, int) {
	const maxWidth, maxHeight = 1800, 1100
	if width <= maxWidth && height <= maxHeight {
		return width, height
	}
	aspect := float64(width) / float64(height)
	if int64(width)*maxHeight >= int64(height)*maxWidth {
		size := float64(maxWidth) / aspect
		low, high := max(1, int(math.Floor(size))), int(math.Ceil(size))
		if math.Abs(aspect-float64(maxWidth)/float64(high)) < math.Abs(aspect-float64(maxWidth)/float64(low)) {
			return maxWidth, high
		}
		return maxWidth, low
	}
	size := maxHeight * aspect
	low, high := max(1, int(math.Floor(size))), int(math.Ceil(size))
	if math.Abs(aspect-float64(high)/maxHeight) < math.Abs(aspect-float64(low)/maxHeight) {
		return high, maxHeight
	}
	return low, maxHeight
}
