package mango

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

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
