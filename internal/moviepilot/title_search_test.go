package moviepilot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestTitleQueryCheck(t *testing.T) {
	drama := TitleQuery{Title: "广州风云", Season: 1, Year: 2026}
	film := TitleQuery{Title: "蜘蛛侠：崭新之日", Movie: true, Year: 2026}
	for _, tc := range []struct {
		name  string
		query TitleQuery
		item  string
		keep  bool
		notes string
	}{
		{"same season, title in description", drama, `{"meta_info":{"type":"电视剧","begin_season":1,"year":"2026"},"torrent_info":{"title":"Canton S01","description":"广州风云 / 广州十三行"}}`, true, ""},
		{"unmarked year is normal for TV", drama, `{"meta_info":{"type":"电视剧","begin_season":1},"torrent_info":{"title":"广州风云 S01"}}`, true, ""},
		{"other season", drama, `{"meta_info":{"type":"电视剧","begin_season":2},"torrent_info":{"title":"广州风云 S02"}}`, false, ""},
		{"later season range", drama, `{"meta_info":{"type":"电视剧","begin_season":2,"end_season":3},"torrent_info":{"title":"广州风云 S02-S03"}}`, false, ""},
		{"range covering the season", drama, `{"meta_info":{"type":"电视剧","begin_season":1,"end_season":3},"torrent_info":{"title":"广州风云 S01-S03"}}`, true, ""},
		{"unmarked season", drama, `{"meta_info":{"type":"未知"},"torrent_info":{"title":"广州风云","category":"电视剧"}}`, true, "季数待核对"},
		{"film for a drama", drama, `{"meta_info":{"type":"未知"},"torrent_info":{"title":"广州风云","category":"电影"}}`, false, ""},
		{"distant TV year is only a hint", drama, `{"meta_info":{"type":"电视剧","begin_season":1,"year":"2010"},"torrent_info":{"title":"广州风云 S01"}}`, true, "年份待核对"},
		{"alias", drama, `{"meta_info":{"type":"电视剧","begin_season":1},"torrent_info":{"title":"Canton S01"}}`, true, "片名待核对"},
		{"punctuation differs", film, `{"meta_info":{"type":"未知","year":"2026"},"torrent_info":{"title":"Spider-Man","description":"蜘蛛侠 崭新之日"}}`, true, ""},
		{"other film year", film, `{"meta_info":{"type":"未知","year":"2021"},"torrent_info":{"title":"蜘蛛侠：崭新之日"}}`, false, ""},
		{"adjacent film year", film, `{"meta_info":{"type":"未知","year":"2025"},"torrent_info":{"title":"蜘蛛侠：崭新之日"}}`, true, "年份待核对"},
		{"unmarked film year", film, `{"meta_info":{"type":"未知"},"torrent_info":{"title":"蜘蛛侠：崭新之日"}}`, true, "年份待核对"},
		{"drama for a film", film, `{"meta_info":{"type":"电视剧","begin_season":1,"year":"2026"},"torrent_info":{"title":"蜘蛛侠：崭新之日"}}`, false, ""},
	} {
		var item rawTorrentItem
		if err := json.Unmarshal([]byte(tc.item), &item); err != nil {
			t.Fatal(err)
		}
		notes, keep := tc.query.check(&item)
		if keep != tc.keep || strings.Join(notes, ",") != tc.notes {
			t.Errorf("%s: keep=%v notes=%v", tc.name, keep, notes)
		}
	}
}

func TestSearchTitleTorrentsPages(t *testing.T) {
	var pages []string
	secondPage := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		pages = append(pages, page)
		first, count := 0, 100
		if page == "1" {
			if secondPage != http.StatusOK {
				w.WriteHeader(secondPage)
				return
			}
			first, count = 90, 40
		}
		if r.URL.Query().Get("keyword") == "短" {
			count = 30
		}
		var items []string
		for i := first; i < first+count; i++ {
			items = append(items, fmt.Sprintf(`{"meta_info":{"begin_season":1},"torrent_info":{"title":"长 短","page_url":"p%d","seeders":%d}}`, i, i))
		}
		_, _ = fmt.Fprintf(w, `{"success":true,"data":[%s]}`, strings.Join(items, ","))
	}))
	defer srv.Close()
	c, err := NewClient(Config{BaseURL: srv.URL, APIKey: "k", HTTP: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		title   string
		status  int
		pages   []string
		hits    int
		partial bool
	}{
		{"短", http.StatusOK, []string{"0"}, 30, false},
		{"长", http.StatusOK, []string{"0", "1"}, 130, false},
		{"长", http.StatusBadGateway, []string{"0", "1"}, 100, true},
	} {
		pages, secondPage = nil, tc.status
		hits, partial, err := c.SearchTitleTorrents(context.Background(), TitleQuery{Title: tc.title, Season: 1}, 3)
		if err != nil || !slices.Equal(pages, tc.pages) || len(hits) != tc.hits || partial != tc.partial {
			t.Fatalf("%s: pages %v, %d hits, partial %v, %v", tc.title, pages, len(hits), partial, err)
		}
		if hits[0].Seeders != tc.hits-1 {
			t.Errorf("%s: best seeded result is not first: %+v", tc.title, hits[0])
		}
	}
}
