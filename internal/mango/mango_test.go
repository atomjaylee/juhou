package mango

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestReadEpisodesUsesFullVersionOnly(t *testing.T) {
	rows := []episodeRow{
		{Number: "5", ClipID: "860383", VideoID: "24797455", Intact: "3", Type: "0"},
		{Number: "5", ClipID: "860383", VideoID: "24797487", Intact: "1", Type: "0", VIP: "1"},
		{Number: "6", ClipID: "860383", VideoID: "24797489", Intact: "1", Type: "0", VIP: "1", Thumbnails: []struct{ Font string }{{Font: "SVIP"}}},
		{Number: "7", ClipID: "other", VideoID: "24797491", Intact: "1", Type: "0"},
	}
	ep, err := readEpisodes(rows, "860383")
	if err != nil || len(ep) != 2 || ep[0].Number != 5 || ep[0].Access != "会员" || ep[1].Number != 6 || ep[1].Access != "SVIP" || ep[1].Day != "" {
		t.Fatalf("bad full episodes: %+v, %v", ep, err)
	}
}

func TestClassifyAvoidsKidsAndUsesAbsoluteTime(t *testing.T) {
	row := listing{ID: "823515", VideoID: "24449527", Title: "四渡", BeginTime: "明天 10:00", Online: 1795140000}
	for _, tt := range []struct{ kind, clip, date string }{
		{"3", "823515", "2026年11月20日 10:00"},
		{"50", "823515", ""},
		{"3", "other", ""},
	} {
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Query().Get("clipId") != row.ID || r.URL.Query().Get("videoId") != row.VideoID {
				t.Fatalf("unexpected metadata URL %s", r.URL)
			}
			body := `{"code":200,"data":{"info":{"fstlvlTypeId":"` + tt.kind + `","clip":{"clipId":"` + tt.clip + `"}}}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		item, err := classify(context.Background(), client, row)
		if (err != nil) != (tt.clip != row.ID) || item.Date != tt.date || item.Movie != (tt.date != "") {
			t.Fatalf("metadata %s/%s: got %+v, err=%v", tt.kind, tt.clip, item, err)
		}
	}
}

func TestEpisodesRequiresEveryPage(t *testing.T) {
	for _, tc := range []struct {
		name, second string
		ok           bool
	}{
		{"all", `{"current_page":2,"total_page":2,"list":[{"t1":"26","clip_id":"860383","video_id":"26","isIntact":"1","contentType":"0"}]}`, true},
		{"changed", `{"current_page":2,"total_page":3,"list":[{}]}`, false},
		{"repeated", `{"current_page":1,"total_page":2,"list":[{}]}`, false},
		{"empty", `{"current_page":2,"total_page":2,"list":[]}`, false},
		{"unavailable", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 2 || r.URL.Query().Get("page") != strconv.Itoa(calls) || r.URL.Query().Get("video_id") != "24797483" {
					t.Fatal(r.URL)
				}
				payload := tc.second
				if calls == 1 {
					payload = `{"current_page":1,"total_page":2,"list":[{"t1":"25","clip_id":"860383","video_id":"25","isIntact":"1","contentType":"0"}]}`
				}
				if payload == "" {
					return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":200,"data":` + payload + `}`))}, nil
			})}
			eps, err := Episodes(context.Background(), client, "860383", "24797483")
			if calls != 2 || (err == nil) != tc.ok || (!tc.ok && len(eps) > 0) || (tc.ok && (len(eps) != 2 || eps[1].Number != 26)) {
				t.Fatalf("calls=%d eps=%v err=%v", calls, eps, err)
			}
		})
	}
}
