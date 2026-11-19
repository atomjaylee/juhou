package main

import (
	"cmp"
	"slices"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
)

type card struct {
	catalog.Item
	Platform, Logo string
}

type dateGroup struct {
	Label string
	Cards []card
}

type datedCard struct {
	card
	day    time.Time
	label  string
	minute int
}

type sourceStatus struct {
	Name, Logo, URL, Status, Updated string
}

type pageView struct {
	Movies  bool
	Dated   []dateGroup
	Waiting []card
	Sources []sourceStatus
}

func buildView(snapshots []snapshot, movies bool, now time.Time) pageView {
	v := pageView{Movies: movies}
	var dated []datedCard
	for i, src := range sources {
		if movies && src.id != "iqiyi" {
			continue
		}
		snap := snapshots[i]
		logo := "/logos/" + src.id + ".png"
		status := sourceStatus{Name: src.name, Logo: logo, URL: src.url, Status: snap.Status}
		reference := now
		if snap.LastSuccess != nil {
			reference = *snap.LastSuccess
			status.Updated = reference.In(catalog.Beijing).Format("01月02日 15:04")
		}
		v.Sources = append(v.Sources, status)
		for _, item := range snap.Items {
			if item.Movie != movies {
				continue
			}
			c := card{Item: item, Platform: src.name, Logo: logo}
			day, label, minute := catalog.TimelineDate(item.Date, reference)
			if day.IsZero() {
				v.Waiting = append(v.Waiting, c)
			} else {
				dated = append(dated, datedCard{c, day, label, minute})
			}
		}
	}
	slices.SortStableFunc(dated, func(a, b datedCard) int {
		if order := a.day.Compare(b.day); order != 0 {
			return order
		}
		return cmp.Compare(a.minute, b.minute)
	})
	var previous time.Time
	for _, c := range dated {
		if !c.day.Equal(previous) {
			v.Dated = append(v.Dated, dateGroup{Label: c.label})
			previous = c.day
		}
		group := &v.Dated[len(v.Dated)-1]
		// A year supplied by the source takes precedence over a yearless label.
		if len(c.label) > len(group.Label) && c.label == c.day.Format("2006年1月2日") {
			group.Label = c.label
		}
		group.Cards = append(group.Cards, c.card)
	}
	return v
}
