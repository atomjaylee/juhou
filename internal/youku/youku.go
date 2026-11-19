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

	"github.com/atomjaylee/juhou/internal/catalog"
)

const Source = "https://www.youku.com/ku/webtv"
const maxResponse = 3 << 20

var upcomingList = regexp.MustCompile(`"title"\s*:\s*"即将上线"\s*,\s*"moduleIndex"\s*:\s*\d+\s*,\s*"itemList"\s*:\s*`)
var showID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

func Fetch(ctx context.Context, client *http.Client) ([]catalog.Item, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Source, nil)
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
	return Parse(resp.Body)
}

func Parse(r io.Reader) ([]catalog.Item, error) {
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
	matches := upcomingList.FindAllIndex(state, 2)
	if len(matches) != 1 {
		return nil, fmt.Errorf("Youku upcoming list missing or ambiguous")
	}
	// Other fields in the page state can contain JavaScript's undefined.
	// Decode only the target list, without executing any page code.
	var rows []struct {
		Title    string `json:"title"`
		Subtitle string `json:"subtitle"`
		Image    string `json:"img"`
		ShowID   string `json:"action_value"`
		Action   string `json:"action_type"`
		Reserve  struct {
			ID string `json:"id"`
		} `json:"reserve"`
	}
	if err := json.NewDecoder(bytes.NewReader(state[matches[0][1]:])).Decode(&rows); err != nil {
		return nil, fmt.Errorf("invalid Youku upcoming list: %w", err)
	}
	items := make([]catalog.Item, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		id := row.Reserve.ID
		if id == "" {
			id = row.ShowID
		}
		title := strings.TrimSpace(row.Title)
		if !showID.MatchString(id) || title == "" || seen[id] {
			return nil, fmt.Errorf("invalid or duplicate Youku show")
		}
		seen[id] = true
		page := Source
		if row.Action == "JUMP_TO_SHOW" && showID.MatchString(row.ShowID) {
			page = "https://v.youku.com/video?s=" + row.ShowID
		}
		image := row.Image
		if path, ok := strings.CutPrefix(image, "http://"); ok {
			image = "https://" + path
		}
		raw := strings.TrimSpace(row.Subtitle)
		items = append(items, catalog.Item{ID: id, Title: title, Date: catalog.DateLabel(raw), RawDate: raw,
			Page: page, Poster: catalog.TrustedURL(image, "ykimg.com"), Kind: "drama"})
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("Youku upcoming list is empty")
	}
	return items, nil
}
