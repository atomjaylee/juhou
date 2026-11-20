package iqiyi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

// The search index provides video IDs. Only the play metadata of a matching
// full episode provides its publication date; the search snippet does not.
func DramaEpisodes(ctx context.Context, client *http.Client, albumID, title string, previous []catalog.Episode, now time.Time) ([]catalog.Item, error) {
	var search struct {
		Data struct {
			Templates []struct {
				Album struct {
					ID     int64 `json:"qipuId"`
					Title  string
					Page   string `json:"pageUrl"`
					Image  string `json:"img"`
					Site   string `json:"siteId"`
					Videos []struct {
						Number string
						ID     int64 `json:"qipuId"`
					}
				} `json:"albumInfo"`
			}
		}
	}
	endpoint := "https://mesh.if.iqiyi.com/portal/lw/search/homePageV3?current_page=1&pageNum=1&pageSize=5&mode=1&key=" + url.QueryEscape(title)
	if err := getMetadata(ctx, client, endpoint, &search); err != nil {
		return nil, err
	}
	for _, entry := range search.Data.Templates {
		a := entry.Album
		if a.Title != title || a.Site != "iqiyi" || strconv.FormatInt(a.ID, 10) != albumID {
			continue
		}
		item := catalog.Item{ID: albumID, Title: title, Page: catalog.TrustedURL(a.Page, "iqiyi.com"), Poster: catalog.TrustedURL(a.Image, "iqiyipic.com")}
		seen := map[int]bool{}
		latest := 0
		for _, video := range a.Videos {
			if n, err := strconv.Atoi(video.Number); err == nil && video.ID > 0 {
				latest = max(latest, n)
			}
		}
		cache := catalog.EpisodeDetails(previous)
		for _, video := range a.Videos {
			n, err := strconv.Atoi(video.Number)
			if err != nil || n < 1 || video.ID < 1 || seen[n] {
				continue
			}
			seen[n] = true
			if len(seen) > 40 {
				return nil, fmt.Errorf("too many iQiyi episode IDs")
			}
			key := strconv.FormatInt(video.ID, 10)
			if cached := cache[n]; catalog.ReuseEpisode(cached, key, n, latest, now) {
				item.Episodes = append(item.Episodes, cached)
				continue
			}
			ep, err := episodeMetadata(ctx, client, a.ID, video.ID, n)
			if err != nil {
				return nil, err
			}
			if ep.Number > 0 {
				ep.VideoKey, ep.CheckedAt = key, now.Unix()
				item.Episodes = append(item.Episodes, ep)
			}
		}
		if len(item.Episodes) != 0 {
			return []catalog.Item{item}, nil
		}
		break
	}
	return nil, fmt.Errorf("iQiyi full episodes not found for %s", title)
}

func episodeMetadata(ctx context.Context, client *http.Client, album, video int64, number int) (catalog.Episode, error) {
	var r struct {
		RetCode int
		Data    struct {
			ID      int64
			Content int                 `json:"content_type"`
			PubTime string              `json:"pub_time"`
			PayMark int                 `json:"pay_mark"`
			Father  struct{ ID int64 }  `json:"father_info"`
			Order   struct{ Order int } `json:"order_info"`
			Boss    struct {
				Only bool `json:"is_member_only"`
			}
		}
	}
	u := "https://mesh.if.iqiyi.com/tvg/play/mixer?id=" + strconv.FormatInt(video, 10)
	if err := getMetadata(ctx, client, u, &r); err != nil {
		return catalog.Episode{}, err
	}
	if r.RetCode != 200 {
		return catalog.Episode{}, fmt.Errorf("iQiyi metadata status %d", r.RetCode)
	}
	d := r.Data
	if d.ID != video || d.Father.ID != album || d.Order.Order != number || d.Content != 1 {
		return catalog.Episode{}, nil
	}
	day, err := time.Parse(time.DateOnly, d.PubTime)
	if err != nil {
		return catalog.Episode{}, nil
	}
	ep := catalog.Episode{Number: number, Day: day.Format(time.DateOnly)}
	if d.PayMark > 1 {
		ep.Access = "付费条件见平台"
	} else if d.Boss.Only || d.PayMark == 1 {
		ep.Access = "会员"
	}
	return ep, nil
}

func getMetadata(ctx context.Context, client *http.Client, endpoint string, destination any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("iQiyi metadata HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(destination)
}
