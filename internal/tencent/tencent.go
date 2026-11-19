package tencent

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

const Source = "https://v.qq.com/channel/tv"
const api = "https://pbaccess.video.qq.com/trpc.vector_layout.page_view.PageService/"

var contentID = regexp.MustCompile(`^[a-zA-Z0-9]{1,64}$`)

type channelCard struct {
	Params map[string]string
	Flip   struct{ Change json.RawMessage } `json:"flip_infos"`
}

func cardRequest(cards []channelCard) (map[string]any, error) {
	for _, card := range cards {
		var tabs []map[string]string
		if json.Unmarshal([]byte(card.Params["multi_tab"]), &tabs) != nil {
			continue
		}
		for _, tab := range tabs {
			if tab["tab_type"] != "coming_soon" || tab["tab_mvl_sub_mod_id"] == "" || len(card.Flip.Change) < 3 {
				continue
			}
			for _, k := range []string{"page_id", "page_type"} {
				tab[k] = "scms_shake"
			}
			tab["new_mark_label_enabled"] = "1"
			return map[string]any{"page_params": tab, "page_context": map[string]string{"page_index": "1"}, "flip_info": card.Flip.Change}, nil
		}
	}
	return nil, fmt.Errorf("Tencent upcoming tab not found")
}

func Fetch(ctx context.Context, client *http.Client) ([]catalog.Item, error) {
	page := map[string]string{"page_type": "channel", "page_id": "100113", "scene": "channel"}
	bypass := map[string]string{"platform_id": "2", "caller_id": "3000010", "data_mode": "default", "user_mode": "default", "page_type": "channel", "page_id": "100113", "scene": "channel"}
	var channel struct{ CardList []channelCard }
	if err := post(ctx, client, "getPage", map[string]any{"page_params": page, "page_bypass_params": map[string]any{"params": bypass, "scene": "channel"}}, &channel); err != nil {
		return nil, err
	}
	body, err := cardRequest(channel.CardList)
	if err != nil {
		return nil, err
	}
	var result struct {
		Card struct {
			Children struct {
				List struct {
					Cards []struct{ Params map[string]string }
				}
			} `json:"children_list"`
		}
	}
	if err := post(ctx, client, "getCard", body, &result); err != nil {
		return nil, err
	}
	var items []catalog.Item
	seen := map[string]bool{}
	for _, row := range result.Card.Children.List.Cards {
		p := row.Params
		if p["is_coming_soon"] != "1" {
			continue
		}
		id, title := p["cid"], strings.TrimSpace(p["title"])
		if !contentID.MatchString(id) || title == "" || seen[id] {
			return nil, fmt.Errorf("invalid Tencent upcoming title")
		}
		seen[id] = true
		raw := strings.TrimSpace(p["online_time"])
		image := catalog.TrustedURL(p["image_url"], "qpic.cn")
		_, credits, _ := strings.Cut(p["topic_label"], "|")
		items = append(items, catalog.Item{ID: id, Title: title, RawDate: raw, Date: catalog.DateLabel(raw), Page: "https://v.qq.com/x/cover/" + id + ".html", Poster: image, Cast: strings.FieldsFunc(credits, func(r rune) bool { return r == '|' }), ExcludedDrama: p["type"] != "2"})
	}
	return items, nil
}

func post(ctx context.Context, client *http.Client, method string, payload, target any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, api+method+"?video_appid=3000010&vversion_platform=2", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Referer", Source)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Tencent %s HTTP %d", method, resp.StatusCode)
	}
	var envelope struct {
		Ret  *int
		Data json.RawMessage
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&envelope); err != nil {
		return err
	}
	if envelope.Ret == nil || *envelope.Ret != 0 || len(envelope.Data) < 3 {
		return fmt.Errorf("Tencent %s returned invalid data", method)
	}
	return json.Unmarshal(envelope.Data, target)
}
