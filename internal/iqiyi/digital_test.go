package iqiyi

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestVerifyMainlandMovieSeparatesNetworkFailureFromMissingData(t *testing.T) {
	client := &http.Client{Transport: metadataTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("unavailable"))}, nil
	})}
	if _, found, err := VerifyMainlandMovie(context.Background(), client, catalog.Item{TMDBID: 1829110}, time.Now()); found || err == nil {
		t.Fatal("upstream failure looked like a successful no-match")
	}
}

func TestVerifyMainlandMovieRequiresFullFilmAndUsesOfficialDate(t *testing.T) {
	const full = `{"retcode":200,"data":{"id":8000501356513300,"display_name":"天机俑士","content_type":1,"duration":5782,"pub_time":"2026-11-18","channel":{"id":1},"pay_mark":1,"pageurl_iqiyi_pc":"https://www.iqiyi.com/v_sample.html"}}`
	for _, variant := range []struct {
		body string
		ok   bool
	}{
		{full, true},
		{strings.Replace(full, `"content_type":1`, `"content_type":5`, 1), false},
		{strings.Replace(full, `"duration":5782`, `"duration":25`, 1), false},
		{strings.Replace(full, `2026-11-18`, `2026-11-21`, 1), false},
	} {
		client := &http.Client{Transport: metadataTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(variant.body))}, nil
		})}
		now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
		item, ok, err := VerifyMainlandMovie(context.Background(), client, catalog.Item{Title: "天机俑士", TMDBID: 1829110, Date: "2026年11月16日"}, now)
		if err != nil || ok != variant.ok || ok && (item.Date != "2026年11月18日" || item.FilmAccess != "会员" || item.VerifiedPage == "") {
			t.Fatalf("unexpected verification: %+v %v", item, ok)
		}
	}
}
