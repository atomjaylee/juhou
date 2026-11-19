package main

import "github.com/atomjaylee/juhou/internal/catalog"

type card struct {
	catalog.Item
	Platform string
}

type platformLink struct {
	Name, URL string
	Active    bool
}

type sourceStatus struct {
	Name, URL, Status, Updated string
}

type pageView struct {
	Dated, Waiting []card
	Platforms      []platformLink
	Sources        []sourceStatus
}

func buildView(snapshots []snapshot, platform string) pageView {
	if platform != "iqiyi" && platform != "youku" {
		platform = ""
	}
	v := pageView{Platforms: []platformLink{{Name: "全部平台", URL: "/", Active: platform == ""}}}
	for i, src := range sources {
		snap := snapshots[i]
		v.Platforms = append(v.Platforms, platformLink{Name: src.name, URL: "/?platform=" + src.id, Active: platform == src.id})
		status := sourceStatus{Name: src.name, URL: src.url, Status: snap.Status}
		if snap.LastSuccess != nil {
			status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
		}
		v.Sources = append(v.Sources, status)
		if platform != "" && platform != src.id {
			continue
		}
		for _, item := range snap.Items {
			c := card{Item: item, Platform: src.name}
			if item.Date == "" {
				v.Waiting = append(v.Waiting, c)
			} else {
				v.Dated = append(v.Dated, c)
			}
		}
	}
	return v
}
