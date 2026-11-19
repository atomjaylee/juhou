package youku

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

const Source = "https://www.youku.com/ku/webtv"
const MovieSource = "https://www.youku.com/ku/webmovie"
const maxResponse = 3 << 20

var upcomingList = regexp.MustCompile(`"title"\s*:\s*"即将上线"\s*,\s*"moduleIndex"\s*:\s*\d+(?:\.\d+)?\s*,\s*"itemList"\s*:\s*`)
var upcomingMovies = regexp.MustCompile(`"title"\s*:\s*"新片·即将上线"\s*,\s*"moduleIndex"\s*:\s*\d+(?:\.\d+)?\s*,\s*"itemList"\s*:\s*`)
var relative = regexp.MustCompile(`^(今天|明天|后天)\s*((?:[01]?\d|2[0-3]):[0-5]\d)\s*(?:上线|开播)$`)
var showID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

func Fetch(ctx context.Context, client *http.Client, endpoint string, now time.Time) ([]catalog.Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Youku HTTP status %d", resp.StatusCode)
	}
	return Parse(resp.Body, endpoint == MovieSource, now)
}

func Parse(r io.Reader, movie bool, now time.Time) ([]catalog.Item, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponse {
		return nil, fmt.Errorf("Youku response too large")
	}
	_, state, found := bytes.Cut(body, []byte("window.__INITIAL_DATA__"))
	if !found {
		return nil, fmt.Errorf("Youku initial data not found")
	}
	state, _, _ = bytes.Cut(state, []byte("</script>"))
	pageURL, pattern := Source, upcomingList
	if movie {
		pageURL, pattern = MovieSource, upcomingMovies
	}
	matches := pattern.FindAllIndex(state, 2)
	if len(matches) != 1 {
		return nil, fmt.Errorf("Youku upcoming list missing or ambiguous")
	}
	// Other fields in the page state can contain JavaScript's undefined.
	// Decode only the target list, without executing any page code.
	var rows []struct {
		Title     string                     `json:"title"`
		Subtitle  string                     `json:"subtitle"`
		Image     string                     `json:"img"`
		ShowID    string                     `json:"action_value"`
		Action    string                     `json:"action_type"`
		Track     struct{ ServerTime int64 } `json:"trackInfo"`
		ShortShow bool                       `json:"shortShow"`
		Tags      []struct {
			Text struct{ Title string }
		}
		Reserve struct {
			ID string `json:"id"`
		} `json:"reserve"`
	}
	if err := json.NewDecoder(bytes.NewReader(state[matches[0][1]:])).Decode(&rows); err != nil {
		return nil, fmt.Errorf("invalid Youku upcoming list: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("Youku upcoming list is empty")
	}
	items := make([]catalog.Item, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		excluded := row.ShortShow
		for _, tag := range row.Tags {
			excluded = excluded || catalog.NonLongDrama(tag.Text.Title)
		}
		id := row.Reserve.ID
		if id == "" {
			id = row.ShowID
		}
		title := strings.TrimSpace(row.Title)
		if !showID.MatchString(id) || title == "" || seen[id] {
			return nil, fmt.Errorf("invalid or duplicate Youku show")
		}
		seen[id] = true
		page := pageURL
		if row.Action == "JUMP_TO_SHOW" && showID.MatchString(row.ShowID) {
			page = "https://v.youku.com/video?s=" + row.ShowID
		}
		image := row.Image
		if path, ok := strings.CutPrefix(image, "http://"); ok {
			image = "https://" + path
		}
		raw := strings.TrimSpace(row.Subtitle)
		items = append(items, catalog.Item{ID: id, Title: title, Date: dateLabel(raw, row.Track.ServerTime, now), RawDate: raw,
			Page: page, Poster: catalog.TrustedURL(image, "ykimg.com"), Movie: movie, ExcludedDrama: !movie && excluded})
	}
	return items, nil
}

func dateLabel(raw string, serverMillis int64, now time.Time) string {
	m := relative.FindStringSubmatch(raw)
	if m == nil {
		return catalog.DateLabel(raw)
	}
	provided := time.UnixMilli(serverMillis).In(catalog.Beijing)
	current := now.In(catalog.Beijing)
	age := now.Sub(provided)
	if age < -5*time.Minute || age > 6*time.Hour || provided.Format(time.DateOnly) != current.Format(time.DateOnly) {
		return ""
	}
	offset := map[string]int{"今天": 0, "明天": 1, "后天": 2}[m[1]]
	return provided.AddDate(0, 0, offset).Format("2006年1月2日") + " " + m[2]
}
