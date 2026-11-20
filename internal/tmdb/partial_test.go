package tmdb

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestCalendarContinuesWhenOneWorkFails(t *testing.T) {
	c := Client{Token: "test", HTTP: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		code := http.StatusOK
		body := `{"page":1,"total_pages":0,"results":[]}`
		switch r.URL.Path {
		case "/3/discover/tv":
			if r.URL.Query().Get("with_origin_country") == "CN" {
				body = `{"page":1,"total_pages":1,"results":[{"id":1},{"id":2}]}`
			}
		case "/3/tv/1":
			code = http.StatusServiceUnavailable
		case "/3/tv/2":
			body = `{"id":2,"name":"正常剧集","type":"Scripted","networks":[{"id":1330}],"seasons":[{"season_number":1,"air_date":"2026-11-18"}]}`
		case "/3/tv/2/season/1":
			body = `{"season_number":1,"episodes":[{"season_number":1,"episode_number":1,"air_date":"2026-11-18"}]}`
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	items, err := c.Calendar(context.Background(), time.Date(2026, 11, 20, 9, 0, 0, 0, catalog.Beijing))
	var partial *catalog.PartialError
	if !errors.As(err, &partial) || len(partial.FailedIDs) != 1 || partial.FailedIDs[0] != 1 || len(items) != 1 || items[0].TMDBID != 2 {
		t.Fatalf("isolated failure became global: %+v, %v", items, err)
	}
}
