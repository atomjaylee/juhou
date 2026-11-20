package iqiyi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

// These exact IDs were verified against the director, credits and synopsis.
var mainlandMovies = map[int64]int64{
	1082900: 8226712124414800, // 爱的暂停键
	1604133: 4879274042147200, // 四渡
	1828486: 4230321872282600, // 生死制暴
	1829110: 8000501356513300, // 天机俑士
	1314481: 1625689363975700, // 穿普拉达的女王2
}

func VerifyMainlandMovie(ctx context.Context, client *http.Client, item catalog.Item, now time.Time) (catalog.Item, bool, error) {
	id := mainlandMovies[item.TMDBID]
	if id == 0 {
		var err error
		id, err = findDigitalMovie(ctx, client, item)
		if err != nil {
			return catalog.Item{}, false, err
		}
	}
	if id == 0 {
		return catalog.Item{}, false, nil
	}
	var response struct {
		Code int `json:"retcode"`
		Data struct {
			ID       int64
			Title    string `json:"display_name"`
			Kind     int    `json:"content_type"`
			Duration int
			Date     string `json:"pub_time"`
			Page     string `json:"pageurl_iqiyi_pc"`
			Pay      int    `json:"pay_mark"`
			Channel  struct{ ID int }
			Boss     struct {
				Only bool `json:"is_member_only"`
				Free bool `json:"is_member_free"`
			}
		}
	}
	if err := getMetadata(ctx, client, "https://mesh.if.iqiyi.com/tvg/play/mixer?id="+strconv.FormatInt(id, 10), &response); err != nil {
		return catalog.Item{}, false, err
	}
	if response.Code != 200 || response.Data.ID == 0 {
		return catalog.Item{}, false, fmt.Errorf("iQiyi returned invalid film metadata: %d", response.Code)
	}
	d := response.Data
	day, err := time.ParseInLocation(time.DateOnly, d.Date, catalog.Beijing)
	page := catalog.TrustedURL(d.Page, "iqiyi.com")
	if d.ID != id || d.Title != item.Title || d.Channel.ID != 1 || d.Kind != 1 || d.Duration < 20*60 || err != nil || day.After(now) || page == "" {
		return catalog.Item{}, false, nil
	}
	access := "观看条件见平台"
	switch {
	case d.Pay == 2 || (d.Boss.Only && !d.Boss.Free):
		access = "付费点播"
	case d.Pay == 1 || d.Boss.Only:
		access = "会员"
	case d.Pay == 0 && !d.Boss.Only:
		access = "无需会员标记"
	}
	item.DigitalDate, item.Date = item.Date, day.Format("2006年1月2日")
	item.VerifiedPage, item.FilmAccess = page, access
	return item, true, nil
}

func findDigitalMovie(ctx context.Context, client *http.Client, item catalog.Item) (int64, error) {
	if len(item.Directors) == 0 {
		return 0, nil
	}
	var search struct {
		Code *int
		Data struct {
			Templates []struct {
				Album struct {
					ID                     int64 `json:"playQipuId"`
					Title, Channel, SiteID string
					Directors              struct{ Value []struct{ Title string } }
				} `json:"albumInfo"`
			}
		}
	}
	u := "https://mesh.if.iqiyi.com/portal/lw/search/homePageV3?current_page=1&pageNum=1&pageSize=8&mode=1&key=" + url.QueryEscape(item.Title)
	if err := getMetadata(ctx, client, u, &search); err != nil {
		return 0, err
	}
	if search.Code == nil || *search.Code != 0 {
		return 0, fmt.Errorf("iQiyi search returned an unsuccessful response")
	}
	var id int64
	for _, row := range search.Data.Templates {
		a := row.Album
		if a.ID < 1 || a.Title != item.Title || a.Channel != "电影,1" || a.SiteID != "iqiyi" || !slices.ContainsFunc(a.Directors.Value, func(d struct{ Title string }) bool {
			return strings.TrimSpace(d.Title) != "" && slices.Contains(item.Directors, d.Title)
		}) {
			continue
		}
		if id != 0 && id != a.ID {
			return 0, nil
		}
		id = a.ID
	}
	return id, nil
}
