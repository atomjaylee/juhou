package mango

import (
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

const Source = "https://www.mgtv.com/"

// Public homepage module batch. The upcoming list is selected by type, not position.
const modules = "https://dc.bz.mgtv.com/dynamic/v1/module/infos/00000000-0000-4000-8000-000000000001/9.1.0/10_15/10000000/space/0/4/5/12440,1221,13138,13139,13140,13142?device=pc"

var numericID = regexp.MustCompile(`^[0-9]{1,16}$`)

type listing struct {
	ID        string `json:"aid"`
	VideoID   string `json:"videoId"`
	Title     string
	BeginTime string
	Online    int64  `json:"onlineTime"`
	Poster    string `json:"imgVer"`
}

func Fetch(ctx context.Context, client *http.Client) ([]catalog.Item, error) {
	var result []struct {
		DSLList []struct {
			Data json.RawMessage
		}
	}
	if err := get(ctx, client, modules, &result); err != nil {
		return nil, err
	}
	var items []catalog.Item
	seen := map[string]bool{}
	for _, module := range result {
		for _, tile := range module.DSLList {
			var header struct{ ModuleType string }
			if json.Unmarshal(tile.Data, &header) != nil || header.ModuleType != "vsubscribe" {
				continue
			}
			var shelf struct{ Data []listing }
			if err := json.Unmarshal(tile.Data, &shelf); err != nil {
				return nil, err
			}
			if len(shelf.Data) > 30 {
				return nil, fmt.Errorf("unexpected Mango upcoming list size")
			}
			for _, row := range shelf.Data {
				if seen[row.ID] {
					continue
				}
				seen[row.ID] = true
				item, err := classify(ctx, client, row)
				if err != nil {
					return nil, err
				}
				if item.ID != "" {
					items = append(items, item)
				}
			}
		}
	}
	return items, nil
}

func classify(ctx context.Context, client *http.Client, row listing) (catalog.Item, error) {
	if !numericID.MatchString(row.ID) || !numericID.MatchString(row.VideoID) || strings.TrimSpace(row.Title) == "" {
		return catalog.Item{}, fmt.Errorf("invalid Mango upcoming title")
	}
	var detail struct {
		Info struct {
			Type  string `json:"fstlvlTypeId"`
			Class string `json:"vclassId"`
			Clip  struct{ ClipID, Kind string }
		}
	}
	endpoint := "https://mobile-thor.api.mgtv.com/v1/vod/info?device=pc&src=mgtv&videoId=" + row.VideoID + "&clipId=" + row.ID
	if err := get(ctx, client, endpoint, &detail); err != nil {
		return catalog.Item{}, err
	}
	if detail.Info.Clip.ClipID != row.ID || detail.Info.Type == "" {
		return catalog.Item{}, fmt.Errorf("Mango detail does not match listing")
	}
	if detail.Info.Type != "2" && detail.Info.Type != "3" {
		return catalog.Item{}, nil
	}
	date := catalog.DateLabel(strings.TrimSpace(row.BeginTime))
	if row.Online > 0 {
		d := time.Unix(row.Online, 0).In(catalog.Beijing)
		if d.Year() >= 2000 && d.Year() < 2100 {
			date = d.Format("2006年1月2日 15:04")
		}
	}
	movie := detail.Info.Type == "3"
	excluded := !movie && detail.Info.Class != "4"
	if !movie {
		for _, tag := range strings.Split(detail.Info.Clip.Kind, "/") {
			excluded = excluded || catalog.NonLongDrama(tag)
		}
	}
	return catalog.Item{ID: row.ID, Title: strings.TrimSpace(row.Title), Page: Source + "b/" + row.ID,
		Poster: catalog.TrustedURL(row.Poster, "hitv.com"), Date: date, RawDate: row.BeginTime, Movie: movie, ExcludedDrama: excluded}, nil
}

func get(ctx context.Context, client *http.Client, endpoint string, target any) error {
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
		return fmt.Errorf("Mango HTTP %d", resp.StatusCode)
	}
	var envelope struct {
		Code int
		Data json.RawMessage
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope); err != nil {
		return err
	}
	if envelope.Code != 200 || len(envelope.Data) < 3 {
		return fmt.Errorf("Mango returned invalid data")
	}
	return json.Unmarshal(envelope.Data, target)
}
