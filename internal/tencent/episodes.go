package tencent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

type episodeCard struct {
	Type     string
	Params   map[string]string
	Children map[string]struct {
		Cards []struct{ Params map[string]string }
	} `json:"children_list"`
}

func Episodes(ctx context.Context, client *http.Client, cid, vid string) ([]catalog.Episode, error) {
	body := map[string]any{
		"page_params":        map[string]string{"cid": cid, "vid": vid, "req_from": "web_vsite", "is_from_web_flyflow": "1"},
		"page_bypass_params": map[string]any{"scene": "desk_detail", "params": map[string]string{"caller_id": "3000010", "platform_id": "2"}},
		"page_context":       map[string]string{},
	}
	var result struct{ CardList []episodeCard }
	if err := post(ctx, client, "getPage", body, &result); err != nil {
		return nil, err
	}
	return readEpisodes(result.CardList, cid)
}

func readEpisodes(cards []episodeCard, cid string) ([]catalog.Episode, error) {
	var episodes []catalog.Episode
	seen := map[int]bool{}
	for _, card := range cards {
		if card.Type != "pc_web_episode_list" || card.Params["is_all_data"] != "true" {
			continue
		}
		for _, group := range card.Children {
			for _, row := range group.Cards {
				p := row.Params
				n, err := strconv.Atoi(p["title"])
				label, labelErr := strconv.Atoi(p["c_title_output"])
				duration, _ := strconv.Atoi(p["duration"])
				if err != nil || labelErr != nil || n < 1 || n != label || p["is_trailer"] != "0" || p["cid"] != cid || duration <= 0 || !contentID.MatchString(p["vid"]) {
					continue
				}
				if seen[n] {
					return nil, fmt.Errorf("Tencent duplicate episode %d", n)
				}
				seen[n] = true
				episodes = append(episodes, catalog.Episode{Number: n, Access: accessLabel(p["uni_imgtag"]), Day: publicationDay(p["publish_date"])})
			}
		}
	}
	if len(episodes) == 0 {
		return nil, fmt.Errorf("Tencent full episodes not found")
	}
	slices.SortFunc(episodes, func(a, b catalog.Episode) int { return a.Number - b.Number })
	return episodes, nil
}

func publicationDay(text string) string {
	for _, layout := range []string{time.DateOnly, time.DateTime} {
		if t, err := time.Parse(layout, text); err == nil {
			return t.Format(time.DateOnly)
		}
	}
	return ""
}

func accessLabel(raw string) string {
	var flags map[string]struct{ Text string }
	_ = json.Unmarshal([]byte(raw), &flags)
	label := ""
	for _, flag := range flags {
		switch flag.Text {
		case "SVIP":
			return "SVIP"
		case "VIP":
			label = "会员"
		}
	}
	return label
}
