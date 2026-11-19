package main

import "github.com/atomjaylee/juhou/internal/catalog"

type card struct {
	catalog.Item
	Platform, Logo string
}

type sourceStatus struct {
	Name, Logo, URL, Status, Updated string
}

type pageView struct {
	Dated, Waiting []card
	Sources        []sourceStatus
}

func buildView(snapshots []snapshot) pageView {
	var v pageView
	for i, src := range sources {
		snap := snapshots[i]
		logo := "/logos/" + src.id + ".png"
		status := sourceStatus{Name: src.name, Logo: logo, URL: src.url, Status: snap.Status}
		if snap.LastSuccess != nil {
			status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01月02日 15:04")
		}
		v.Sources = append(v.Sources, status)
		for _, item := range snap.Items {
			c := card{Item: item, Platform: src.name, Logo: logo}
			if item.Date == "" {
				v.Waiting = append(v.Waiting, c)
			} else {
				v.Dated = append(v.Dated, c)
			}
		}
	}
	return v
}
