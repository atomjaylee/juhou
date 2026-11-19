package tencent

import (
	"encoding/json"
	"testing"
)

func TestReadEpisodesRejectsTrailersAndKeepsAccess(t *testing.T) {
	const data = `[{"type":"pc_web_episode_list","params":{"is_all_data":"true"},"children_list":{"list":{"cards":[
		{"params":{"title":"9","c_title_output":"09","is_trailer":"0","duration":"2200","cid":"test","vid":"a9","publish_date":"2026-11-19","uni_imgtag":"{\"tag_2\":{\"text\":\"VIP\"}}"}},
		{"params":{"title":"10","c_title_output":"10集预告","is_trailer":"1","duration":"30","cid":"test","vid":"trailer"}},
		{"params":{"title":"11","c_title_output":"11","is_trailer":"0","duration":"2200","cid":"other","vid":"a11"}},
		{"params":{"title":"12","c_title_output":"12","is_trailer":"0","duration":"2200","cid":"test","vid":"a12","uni_imgtag":"{\"tag_2\":{\"text\":\"SVIP\"}}"}}
	]}}}]`
	var cards []episodeCard
	if err := json.Unmarshal([]byte(data), &cards); err != nil {
		t.Fatal(err)
	}
	got, err := readEpisodes(cards, "test")
	if err != nil || len(got) != 2 || got[0].Number != 9 || got[0].Access != "会员" || got[0].Day != "2026-11-19" || got[1].Number != 12 || got[1].Access != "SVIP" || got[1].Day != "" {
		t.Fatalf("unexpected positive episodes: %+v, %v", got, err)
	}
	cards[0].Params["is_all_data"] = "false"
	if _, err := readEpisodes(cards, "test"); err == nil {
		t.Fatal("partial list cannot establish updates")
	}
}
