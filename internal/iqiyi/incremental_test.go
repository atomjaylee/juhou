package iqiyi

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

func TestDramaEpisodesRefreshesLatestAndChangedVideos(t *testing.T) {
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, catalog.Beijing)
	var requests []string
	client := &http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
		body := `{"data":{"templates":[{"albumInfo":{"qipuId":22,"title":"样本剧","siteId":"iqiyi","videos":[{"number":"1","qipuId":11},{"number":"2","qipuId":12},{"number":"3","qipuId":13},{"number":"4","qipuId":14},{"number":"5","qipuId":15}]}}]}}`
		if r.URL.Path == "/tvg/play/mixer" {
			id := r.URL.Query().Get("id")
			requests = append(requests, id)
			body = fmt.Sprintf(`{"retcode":200,"data":{"id":%s,"content_type":1,"pub_time":"2026-11-19","pay_mark":1,"father_info":{"id":22},"order_info":{"order":%s}}}`, id, id[1:])
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	items, err := DramaEpisodes(context.Background(), client, "22", "样本剧", nil, now)
	if err != nil || len(items) != 1 || len(items[0].Episodes) != 5 || len(requests) != 5 {
		t.Fatalf("cold cache: %v %v", requests, err)
	}
	prior := items[0].Episodes
	prior[1].VideoKey = "old-version"
	requests = nil
	items, err = DramaEpisodes(context.Background(), client, "22", "样本剧", prior, now.Add(time.Minute))
	if err != nil || len(items) != 1 || len(items[0].Episodes) != 5 || strings.Join(requests, ",") != "12,14,15" {
		t.Fatalf("warm cache ignored recent or changed releases: %v %v", requests, err)
	}
}
