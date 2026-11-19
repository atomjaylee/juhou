package iqiyi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type metadataTransport func(*http.Request) (*http.Response, error)

func (f metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEpisodeDateComesFromMatchingFullVideo(t *testing.T) {
	const full = `{"retcode":200,"data":{"id":11,"content_type":1,"pub_time":"2026-11-18","pay_mark":2,"father_info":{"id":22},"order_info":{"order":9}}}`
	for _, tc := range []struct{ body, day string }{
		{full, "2026-11-18"},
		{strings.Replace(full, `"content_type":1`, `"content_type":5`, 1), ""},
		{strings.Replace(full, `"id":22`, `"id":23`, 1), ""},
		{strings.Replace(full, `"order":9`, `"order":8`, 1), ""},
		{strings.Replace(full, "2026-11-18", "今日", 1), ""},
	} {
		client := &http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "mesh.if.iqiyi.com" || r.URL.Path != "/tvg/play/mixer" || r.URL.Query().Get("id") != "11" {
				t.Fatalf("unexpected request: %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}
		ep, err := episodeMetadata(context.Background(), client, 22, 11, 9)
		if err != nil || ep.Day != tc.day || (tc.day != "" && ep.Access != "付费条件见平台") {
			t.Fatalf("episode=%+v, err=%v, expected date=%q", ep, err, tc.day)
		}
	}
}
