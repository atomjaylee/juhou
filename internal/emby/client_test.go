package emby

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEmbyClientAuthLibraryAndEpisodes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "emby-secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/emby/System/Info":
			_, _ = w.Write([]byte(`{"ServerName":"Lensung","Version":"4.8.10.0","Id":"srv1"}`))
		case "/emby/Items":
			_, _ = w.Write([]byte(`{"Items":[
				{"Id":"101","Name":"不为人知的故事","Type":"Series","ProductionYear":2026,"ProviderIds":{"tmdb":"292044","Imdb":"tt111"}},
				{"Id":"202","Name":"电影样本","Type":"Movie","ProductionYear":2026,"ProviderIds":{"Tmdb":"998877"},"MediaSources":[{"MediaStreams":[{"Type":"Video","Width":3840,"Height":2160,"Codec":"hevc"},{"Type":"Subtitle","Language":"chi","DisplayTitle":"简体中文"}]}]}
			]}`))
		case "/emby/Shows/101/Episodes":
			_, _ = w.Write([]byte(`{"Items":[
				{"Id":"e1","SeriesId":"101","Name":"雨夜初遇","ParentIndexNumber":1,"IndexNumber":1,"MediaStreams":[{"Type":"Video","Width":3840,"Height":2160,"Codec":"hevc"},{"Type":"Subtitle","Language":"chs","DisplayTitle":"Chinese"}]},
				{"Id":"e2","SeriesId":"101","Name":"暗生情愫","ParentIndexNumber":1,"IndexNumber":2,"MediaStreams":[{"Type":"Video","Width":1920,"Height":1080,"Codec":"h264"}]}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{BaseURL: srv.URL + "/", APIKey: "emby-secret", HTTP: srv.Client()})
	if err != nil {
		t.Fatalf("NewClient error: %v", err)
	}
	res, err := c.Test(context.Background())
	if err != nil {
		t.Fatalf("Test error: %v", err)
	}
	if res.ServerName != "Lensung" || res.Version != "4.8.10.0" || res.SeriesCount != 1 || res.MovieCount != 1 {
		t.Fatalf("unexpected TestResult: %+v", res)
	}
	items, err := c.ListLibrary(context.Background())
	if err != nil || len(items) != 2 {
		t.Fatalf("ListLibrary unexpected: %+v err=%v", items, err)
	}
	if items[0].TMDBID != 292044 || items[1].Resolution != "4K" || !items[1].HasChineseSub {
		t.Fatalf("unexpected parsed items: %+v", items)
	}
	eps, err := c.ListSeriesEpisodes(context.Background(), "101")
	if err != nil || len(eps) != 2 {
		t.Fatalf("ListSeriesEpisodes unexpected: %+v err=%v", eps, err)
	}
	if eps[0].Season != 1 || eps[0].Episode != 1 || eps[0].Resolution != "4K" || !eps[0].HasChineseSub || eps[0].Codec != "HEVC" {
		t.Fatalf("unexpected ep0: %+v", eps[0])
	}
	if eps[1].Resolution != "1080p" || eps[1].HasChineseSub {
		t.Fatalf("unexpected ep1: %+v", eps[1])
	}
}

func TestEmbyClientPrefixFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Emby-Token") != "tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/System/Info":
			_, _ = w.Write([]byte(`{"ServerName":"RootEmby","Version":"4.8.0"}`))
		case "/Items":
			_, _ = w.Write([]byte(`{"Items":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, _ := NewClient(Config{BaseURL: srv.URL, APIKey: "tok", HTTP: srv.Client()})
	res, err := c.Test(context.Background())
	if err != nil || res.ServerName != "RootEmby" {
		t.Fatalf("expected /emby prefix fallback to succeed: %+v err=%v", res, err)
	}
}

func TestEmbyRefreshLibrary(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("X-Emby-Token") != "tok" {
			http.Error(w, "bad", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/emby/Library/Refresh" {
			http.NotFound(w, r)
			return
		}
		paths = append(paths, r.URL.RequestURI())
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	c, _ := NewClient(Config{BaseURL: srv.URL, APIKey: "tok", HTTP: srv.Client()})
	if err := c.RefreshLibrary(context.Background(), "101"); err != nil {
		t.Fatalf("RefreshLibrary item error: %v", err)
	}
	if err := c.RefreshLibrary(context.Background(), ""); err != nil {
		t.Fatalf("RefreshLibrary full error: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/emby/Items/101/Refresh?Recursive=true&MetadataRefreshMode=Default&ImageRefreshMode=Default" || paths[1] != "/Library/Refresh" {
		t.Fatalf("unexpected refresh calls: %+v", paths)
	}
}
