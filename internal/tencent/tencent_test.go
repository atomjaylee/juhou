package tencent

import (
	"encoding/json"
	"testing"
)

func TestComingSoonRequestUsesChannelMetadata(t *testing.T) {
	var cards []channelCard
	if err := json.Unmarshal([]byte(`[{"params":{"multi_tab":"[{\"tab_type\":\"coming_soon\",\"tab_mvl_sub_mod_id\":\"changed-module\"}]"},"flip_infos":{"change":{"sub_module_id":"changed-sub"}}}]`), &cards); err != nil {
		t.Fatal(err)
	}
	payload, err := cardRequest(cards)
	if err != nil {
		t.Fatal(err)
	}
	params := payload["page_params"].(map[string]string)
	if params["tab_mvl_sub_mod_id"] != "changed-module" || params["tab_type"] != "coming_soon" || string(payload["flip_info"].(json.RawMessage)) != `{"sub_module_id":"changed-sub"}` {
		t.Fatalf("incorrect request: %+v", payload)
	}
	if _, err := cardRequest(nil); err == nil {
		t.Fatal("missing tab accepted")
	}
}
