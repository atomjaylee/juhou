package netflix

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/dop251/goja/ast"
	"github.com/dop251/goja/parser"
	"golang.org/x/net/html"
)

const Source = "https://www.netflix.com/tudum/articles/new-on-netflix"
const maxPage = 4 << 20

var pacific = func() *time.Location {
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		panic(err)
	}
	return loc
}()

type Listing struct {
	Item catalog.Item
	Year int
}

func Fetch(ctx context.Context, client *http.Client, now time.Time) ([]Listing, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, Source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Netflix Tudum HTTP %d", resp.StatusCode)
	}
	return parse(resp.Body, now)
}

func parse(r io.Reader, now time.Time) ([]Listing, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxPage+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxPage {
		return nil, fmt.Errorf("Netflix Tudum response too large")
	}
	z := html.NewTokenizer(bytes.NewReader(body))
	var payload string
	us := false
	for token := z.Next(); token != html.ErrorToken; token = z.Next() {
		if token != html.StartTagToken {
			continue
		}
		name, _ := z.TagName()
		if string(name) != "script" || z.Next() != html.TextToken {
			continue
		}
		script := strings.TrimSpace(string(z.Text()))
		if strings.Contains(script, "netflix.reactContext = ") && strings.Contains(script, `"tudumLocale":{"data":{"language":"en","preferredLanguages":["en"],"countryCode":"US"`) {
			us = true
		}
		if strings.HasPrefix(script, "netflix.reactContext.models.graphql = JSON.parse(") {
			if payload != "" {
				return nil, fmt.Errorf("multiple Netflix catalog snapshots")
			}
			payload, err = jsonLiteral(script)
			if err != nil {
				return nil, err
			}
		}
	}
	if !us || payload == "" {
		return nil, fmt.Errorf("Netflix did not supply a US catalog snapshot")
	}
	var data struct{ Data map[string]json.RawMessage }
	if err := json.Unmarshal([]byte(payload), &data); err != nil {
		return nil, err
	}
	var out []Listing
	var sections int
	for key, raw := range data.Data {
		if !strings.HasPrefix(key, "PulseHtmlRichTextEntity:") {
			continue
		}
		var entry article
		if err := json.Unmarshal(raw, &entry); err != nil {
			return nil, err
		}
		if !strings.Contains(entry.HTML, "<filterable-item") {
			continue
		}
		sections++
		items, err := parseListings(entry, now)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	if sections != 1 || len(out) == 0 {
		return nil, fmt.Errorf("Netflix US release list missing or ambiguous")
	}
	return out, nil
}

// Extract the static string argument as data. Never evaluate page scripts.
func jsonLiteral(script string) (string, error) {
	body := strings.TrimPrefix(script, "netflix.reactContext.models.graphql = ")
	p, err := parser.ParseFile(nil, "", body, 0, parser.WithDisableSourceMaps)
	if err == nil && len(p.Body) == 1 {
		if stmt, ok := p.Body[0].(*ast.ExpressionStatement); ok {
			if call, ok := stmt.Expression.(*ast.CallExpression); ok && len(call.ArgumentList) == 1 {
				if literal, ok := call.ArgumentList[0].(*ast.StringLiteral); ok {
					return literal.Value.String(), nil
				}
			}
		}
	}
	return "", fmt.Errorf("invalid static Netflix catalog payload")
}

type video struct {
	Kind      string `json:"__typename"`
	ID        int64  `json:"videoId"`
	Title     string
	Year      int    `json:"releaseYear"`
	Available bool   `json:"isAvailable"`
	Playable  bool   `json:"isPlayable"`
	Start     string `json:"availabilityStartTime"`
	Poster    string `json:"-"`
}

func (v *video) UnmarshalJSON(data []byte) error {
	type plain video
	if err := json.Unmarshal(data, (*plain)(v)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	for key, value := range keys {
		if strings.HasPrefix(key, `artwork({"params":{"artworkType":"BOXSHOT"`) {
			var image struct{ URL string }
			if json.Unmarshal(value, &image) == nil && image.URL != "" {
				v.Poster = image.URL
				break
			}
		}
	}
	return nil
}

type article struct {
	HTML   string
	Videos []struct{ Video video } `json:"embeddedVideos"`
}

func parseListings(a article, now time.Time) ([]Listing, error) {
	if len(a.Videos) > 500 {
		return nil, fmt.Errorf("Netflix list exceeds size limit")
	}
	videos := map[string]video{}
	for _, e := range a.Videos {
		if e.Video.ID > 0 {
			videos[strconv.FormatInt(e.Video.ID, 10)] = e.Video
		}
	}
	z := html.NewTokenizer(strings.NewReader(a.HTML))
	var day, kind string
	var out []Listing
	seen := map[string]bool{}
	for token := z.Next(); token != html.ErrorToken; token = z.Next() {
		if token != html.StartTagToken && token != html.EndTagToken {
			continue
		}
		tag := z.Token()
		switch tag.Data {
		case "filterable-item":
			day, kind = "", ""
			if token == html.EndTagToken {
				continue
			}
			if a := attr(tag, "is-movie"); a == "true" && attr(tag, "is-show") == "false" {
				kind = "Movie"
			} else if a == "false" && attr(tag, "is-show") == "true" {
				kind = "Show"
			}
			if d, e := time.Parse(time.RFC3339, attr(tag, "date")); e == nil {
				day = d.In(pacific).Format(time.DateOnly)
			}
		case "video-recommendation":
			if token != html.StartTagToken || day == "" || kind == "" {
				continue
			}
			id := attr(tag, "videoid")
			v, ok := videos[id]
			if !ok || v.Kind != kind || v.Title == "" || seen[id+day] {
				continue
			}
			seen[id+day] = true
			date, _ := time.Parse(time.DateOnly, day)
			item := catalog.Item{ID: id, Title: v.Title, Movie: kind == "Movie", Region: "US", Date: date.Format("2006年1月2日"), Page: "https://www.netflix.com/title/" + id, Platforms: []string{"netflix"}}
			item.Poster = catalog.TrustedURL(v.Poster, "nflxso.net")
			if item.Poster == "" {
				item.Poster = catalog.TrustedURL(v.Poster, "nflximg.net")
			}
			if start, e := time.Parse(time.RFC3339, v.Start); e == nil && v.Available && v.Playable && !start.After(now) && day <= now.In(pacific).Format(time.DateOnly) {
				item.FilmAccess = "官方目录显示可看"
			}
			out = append(out, Listing{Item: item, Year: v.Year})
		}
	}
	return out, nil
}

func attr(t html.Token, key string) string {
	for _, a := range t.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
