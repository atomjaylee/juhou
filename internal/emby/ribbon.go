package emby

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	Ribbon4K     = "4k"
	RibbonBluRay = "bluray"
)

//go:embed assets/uhd4k_bar.png
var uhd4kBarPNG []byte

//go:embed assets/bluray_bar.png
var blurayBarPNG []byte

var (
	ribbonImgOnce sync.Once
	uhd4kBarImg   image.Image
	blurayBarImg  image.Image
	ribbonImgErr  error

	re4KExplicit   = regexp.MustCompile(`(?i)(^|[\W_])(2160p|4k|uhd|ultrahd|ultra[\s._-]?hd)([\W_]|$)`)
	re1080Explicit = regexp.MustCompile(`(?i)(^|[\W_])(1080p|1080i)([\W_]|$)`)
	re4KCodecHint  = regexp.MustCompile(`(?i)(^|[\W_])(hdr|hdr10|hdr10\+|dovi|dv|dolby[\s._-]?vision|hevc|h\.?265|x265)([\W_]|$)`)
)

func loadRibbonTemplates() (image.Image, image.Image, error) {
	ribbonImgOnce.Do(func() {
		uhd4kBarImg, ribbonImgErr = png.Decode(bytes.NewReader(uhd4kBarPNG))
		if ribbonImgErr != nil {
			return
		}
		blurayBarImg, ribbonImgErr = png.Decode(bytes.NewReader(blurayBarPNG))
	})
	return uhd4kBarImg, blurayBarImg, ribbonImgErr
}

// ClassifyDiscRibbon infers purely from file path / title whether a disc movie
// should receive the 4K ULTRA HD ribbon ("4k") or the 1080p Blu-ray Disc ribbon ("bluray").
func ClassifyDiscRibbon(path, name string) string {
	s := path + " " + name
	if re4KExplicit.MatchString(s) {
		return Ribbon4K
	}
	if re1080Explicit.MatchString(s) {
		return RibbonBluRay
	}
	if re4KCodecHint.MatchString(s) {
		return Ribbon4K
	}
	return RibbonBluRay
}

// RibbonBarPNG returns the embedded lossless PNG header strip for "4k" or "bluray".
func RibbonBarPNG(kind string) ([]byte, error) {
	switch kind {
	case Ribbon4K:
		return uhd4kBarPNG, nil
	case RibbonBluRay:
		return blurayBarPNG, nil
	default:
		return nil, fmt.Errorf("unsupported ribbon kind: %s", kind)
	}
}

// DetectExistingRibbon inspects the top 8.2%-of-width band of a poster to check
// whether it already has the black 4K ULTRA HD bar or blue Blu-ray Disc bar.
// Returns "4k", "bluray", or "" if untagged.
func DetectExistingRibbon(img image.Image) string {
	if img == nil {
		return ""
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 60 || h < 90 {
		return ""
	}
	barH := int(math.Round(float64(w) * 82.0 / 1000.0))
	if barH < 8 || barH > h/5 {
		return ""
	}

	yStart := b.Min.Y + max(2, int(float64(barH)*0.22))
	yEnd := b.Min.Y + max(yStart-b.Min.Y+1, int(float64(barH)*0.76))
	leftX1 := b.Min.X + max(2, int(float64(w)*0.02))
	leftX2 := b.Min.X + max(leftX1-b.Min.X+2, int(float64(w)*0.12))
	rightX1 := b.Min.X + int(float64(w)*0.88)
	rightX2 := b.Min.X + int(float64(w)*0.98)

	var blackMatches, blueMatches, total int
	sampleMargin := func(x1, x2 int) {
		stepX := max(1, (x2-x1)/8)
		stepY := max(1, (yEnd-yStart)/6)
		for y := yStart; y < yEnd; y += stepY {
			for x := x1; x < x2; x += stepX {
				r16, g16, b16, _ := img.At(x, y).RGBA()
				r, g, bl := int(r16>>8), int(g16>>8), int(b16>>8)
				total++
				if r <= 36 && g <= 36 && bl <= 36 && absInt(r-g) <= 8 && absInt(g-bl) <= 8 {
					blackMatches++
				}
				if r <= 52 && g >= 60 && g <= 150 && bl >= 130 && bl <= 235 && (bl-g) >= 45 && (g-r) >= 35 {
					blueMatches++
				}
			}
		}
	}
	sampleMargin(leftX1, leftX2)
	sampleMargin(rightX1, rightX2)
	if total == 0 {
		return ""
	}

	isBlackBar := float64(blackMatches)/float64(total) >= 0.88
	isBlueBar := float64(blueMatches)/float64(total) >= 0.85
	if !isBlackBar && !isBlueBar {
		return ""
	}

	// Dense scan (no stride skipping!) in the center logo region [38%..62%] x [12%..88%] of barH
	// so even thin anti-aliased Blu-ray swoosh strokes on 240px thumbnails are always captured.
	centerX1 := b.Min.X + int(float64(w)*0.38)
	centerX2 := b.Min.X + int(float64(w)*0.62)
	logoY1 := b.Min.Y + max(1, int(float64(barH)*0.12))
	logoY2 := b.Min.Y + max(logoY1-b.Min.Y+1, int(float64(barH)*0.88))

	brightHits := 0
	centerTotal := 0
	for y := logoY1; y < logoY2; y++ {
		for x := centerX1; x < centerX2; x++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			r, g, bl := int(r16>>8), int(g16>>8), int(b16>>8)
			centerTotal++
			if isBlackBar {
				if r >= 175 && g >= 175 && bl >= 175 {
					brightHits++
				}
			} else if isBlueBar {
				// White or light-blue anti-aliased logo stroke on top of #105EB0 bar
				if r >= 145 && g >= 180 && bl >= 210 {
					brightHits++
				}
			}
		}
	}
	if centerTotal == 0 || float64(brightHits)/float64(centerTotal) < 0.03 {
		return ""
	}
	if isBlackBar {
		return Ribbon4K
	}
	return RibbonBluRay
}

var ErrPosterTooLarge = errors.New("海报超过 800 万像素或单边超过 6000 像素，已保留原图")

func decodePoster(data []byte, maxPixels int) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width > 6000 || cfg.Height > 6000 || cfg.Width*cfg.Height > maxPixels {
		return nil, ErrPosterTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

// DetectExistingRibbonFromBytes decodes image bytes and runs DetectExistingRibbon.
func DetectExistingRibbonFromBytes(data []byte) string {
	img, err := decodePoster(data, 8_000_000)
	if err != nil {
		return ""
	}
	return DetectExistingRibbon(img)
}

// DetectThumbnailRibbon bounds memory even if the server ignores maxWidth.
func DetectThumbnailRibbon(data []byte) string {
	img, _ := decodePoster(data, 1_000_000)
	return DetectExistingRibbon(img)
}

// StampPosterRibbon composites the official 4K ULTRA HD or Blu-ray Disc header
// bar cleanly onto the top of a poster image and returns lossless PNG bytes.
func StampPosterRibbon(posterBytes []byte, ribbonKind string) ([]byte, string, error) {
	return StampIfNeeded(posterBytes, ribbonKind, true)
}

// StampIfNeeded returns nil bytes when an existing ribbon should be kept.
func StampIfNeeded(posterBytes []byte, ribbonKind string, force bool) ([]byte, string, error) {
	if len(posterBytes) == 0 {
		return nil, "", errors.New("empty poster image")
	}
	uhdBar, bdBar, err := loadRibbonTemplates()
	if err != nil {
		return nil, "", fmt.Errorf("load ribbon templates: %w", err)
	}
	var bar image.Image
	switch ribbonKind {
	case Ribbon4K:
		bar = uhdBar
	case RibbonBluRay:
		bar = bdBar
	default:
		return nil, "", fmt.Errorf("unsupported ribbon kind: %s", ribbonKind)
	}

	src, err := decodePoster(posterBytes, 8_000_000)
	if err != nil {
		return nil, "", fmt.Errorf("decode poster: %w", err)
	}
	if !force && DetectExistingRibbon(src) != "" {
		return nil, "", nil
	}
	sb := src.Bounds()
	w, h := sb.Dx(), sb.Dy()
	if w < 100 || h < 100 {
		return nil, "", errors.New("poster image too small")
	}

	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)

	// Scale the 1000x82 bar proportionally to match the poster width
	barB := bar.Bounds()
	targetBarH := max(16, int(math.Round(float64(w)*float64(barB.Dy())/float64(barB.Dx()))))
	scaledBar := scaleImageBilinear(bar, w, targetBarH)
	draw.Draw(dst, image.Rect(0, 0, w, targetBarH), scaledBar, image.Point{}, draw.Over)

	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, dst); err != nil {
		return nil, "", fmt.Errorf("encode png: %w", err)
	}
	return out.Bytes(), "image/png", nil
}

func scaleImageBilinear(src image.Image, dstW, dstH int) *image.RGBA {
	sb := src.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW == dstW && srcH == dstH {
		draw.Draw(dst, dst.Bounds(), src, sb.Min, draw.Src)
		return dst
	}
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*scaleY - 0.5
		if sy < 0 {
			sy = 0
		}
		y0 := int(math.Floor(sy))
		y1 := min(y0+1, srcH-1)
		fy := sy - float64(y0)
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*scaleX - 0.5
			if sx < 0 {
				sx = 0
			}
			x0 := int(math.Floor(sx))
			x1 := min(x0+1, srcW-1)
			fx := sx - float64(x0)

			c00 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y1)).(color.NRGBA)

			lerp := func(v00, v10, v01, v11 uint8) uint8 {
				top := float64(v00)*(1-fx) + float64(v10)*fx
				bot := float64(v01)*(1-fx) + float64(v11)*fx
				v := top*(1-fy) + bot*fy
				if v < 0 {
					return 0
				}
				if v > 255 {
					return 255
				}
				return uint8(math.Round(v))
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: lerp(c00.R, c10.R, c01.R, c11.R),
				G: lerp(c00.G, c10.G, c01.G, c11.G),
				B: lerp(c00.B, c10.B, c01.B, c11.B),
				A: lerp(c00.A, c10.A, c01.A, c11.A),
			})
		}
	}
	return dst
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// DiscMovieItem represents a movie inside the Emby 原盘 library for ribbon tagging.
type DiscMovieItem struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Year            int    `json:"year,omitempty"`
	Path            string `json:"path,omitempty"`
	Container       string `json:"container,omitempty"`
	PrimaryImageTag string `json:"primary_image_tag,omitempty"`
	SuggestedRibbon string `json:"suggested_ribbon"`
}

// ListLibraryMovies fetches movies in an Emby library ordered by newest created first.
func (c *Client) ListLibraryMovies(ctx context.Context, parentID string, startIndex, limit int) ([]DiscMovieItem, int, error) {
	if c == nil || c.baseURL == "" || c.apiKey == "" {
		return nil, 0, errors.New("emby not configured")
	}
	if startIndex < 0 {
		startIndex = 0
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	u := c.baseURL + "/emby/Items"
	q := url.Values{
		"ParentId":         {strings.TrimSpace(parentID)},
		"Recursive":        {"true"},
		"IncludeItemTypes": {"Movie"},
		"Fields":           {"Path,Container,DateCreated"},
		"SortBy":           {"DateCreated,SortName"},
		"SortOrder":        {"Descending"},
		"StartIndex":       {strconv.Itoa(startIndex)},
		"Limit":            {strconv.Itoa(limit)},
		"api_key":          {c.apiKey},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u+"?"+q.Encode(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("emby items HTTP %d", resp.StatusCode)
	}
	var payload struct {
		TotalRecordCount int `json:"TotalRecordCount"`
		Items            []struct {
			ID             string            `json:"Id"`
			Name           string            `json:"Name"`
			ProductionYear int               `json:"ProductionYear"`
			Path           string            `json:"Path"`
			Container      string            `json:"Container"`
			ImageTags      map[string]string `json:"ImageTags"`
		} `json:"Items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, 0, err
	}
	out := make([]DiscMovieItem, 0, len(payload.Items))
	for _, it := range payload.Items {
		if strings.TrimSpace(it.ID) == "" {
			continue
		}
		out = append(out, DiscMovieItem{
			ID:              it.ID,
			Name:            it.Name,
			Year:            it.ProductionYear,
			Path:            it.Path,
			Container:       it.Container,
			PrimaryImageTag: it.ImageTags["Primary"],
			SuggestedRibbon: ClassifyDiscRibbon(it.Path, it.Name),
		})
	}
	return out, payload.TotalRecordCount, nil
}

// FetchItemImageFull fetches an item's Primary image at full original resolution
// (maxWidth <= 0) or constrained to maxWidth for fast thumbnail inspection.
func (c *Client) FetchItemImageSized(ctx context.Context, itemID string, maxWidth int) ([]byte, string, error) {
	if c == nil || c.baseURL == "" || c.apiKey == "" {
		return nil, "", errors.New("emby not configured")
	}
	itemID = strings.TrimSpace(itemID)
	if itemID == "" {
		return nil, "", errors.New("missing item id")
	}
	q := url.Values{"api_key": {c.apiKey}}
	if maxWidth > 0 {
		q.Set("maxWidth", strconv.Itoa(maxWidth))
	}
	u := fmt.Sprintf("%s/emby/Items/%s/Images/Primary?%s", c.baseURL, url.PathEscape(itemID), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("emby image HTTP %d", resp.StatusCode)
	}
	limit := 20 << 20
	if maxWidth > 0 && maxWidth <= 240 {
		limit = 1 << 20
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > limit {
		return nil, "", errors.New("Emby 图片超出大小限制")
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "image/jpeg"
	}
	return data, ct, nil
}
