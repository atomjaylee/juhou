package main

import (
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/atomjaylee/juhou/internal/catalog"
	"github.com/atomjaylee/juhou/internal/tvmaze"
)

type card struct {
	catalog.Item
	SourceID, SourceName, Badge string
}

type choice struct {
	Label, URL string
	Active     bool
}

type dateTab struct {
	choice
	Weekday string
	Count   int
}

type sourceStatus struct {
	Name, URL, Status, Updated string
}

type pageView struct {
	Mode, Date, Filter, Query string
	Heading, Subheading       string
	Previous, Next            string
	Dates                     []dateTab
	Filters                   []choice
	Sources                   []sourceStatus
	Cards                     []card
}

func buildView(snapshots []snapshot, now time.Time, query url.Values) pageView {
	v := pageView{Mode: "calendar", Query: strings.TrimSpace(query.Get("q"))}
	filterKeys, labels := []string{"all", "drama", "animation"}, []string{"全部", "剧集", "动画"}
	if query.Get("view") == "waiting" {
		v.Mode = "waiting"
		filterKeys, labels = []string{"all", "iqiyi", "youku"}, []string{"全部平台", "爱奇艺", "优酷"}
	}
	v.Filter = query.Get("filter")
	if !slices.Contains(filterKeys, v.Filter) {
		v.Filter = "all"
	}
	link := func(date, filter string) string {
		params := url.Values{}
		if v.Mode == "waiting" {
			params.Set("view", v.Mode)
		} else if date != "" {
			params.Set("date", date)
		}
		if filter != "all" {
			params.Set("filter", filter)
		}
		if v.Query != "" {
			params.Set("q", v.Query)
		}
		if len(params) == 0 {
			return "/"
		}
		return "/?" + params.Encode()
	}
	var cards []card
	for i, snap := range snapshots {
		src := sources[i]
		status := sourceStatus{Name: src.name, URL: src.url, Status: snap.Status}
		if snap.LastSuccess != nil {
			status.Updated = snap.LastSuccess.In(catalog.Beijing).Format("01/02 15:04")
		}
		v.Sources = append(v.Sources, status)
		for _, item := range snap.Items {
			if v.Mode == "waiting" && src.id == "tvmaze" {
				continue
			}
			if v.Query != "" && !strings.Contains(strings.ToLower(item.Title), strings.ToLower(v.Query)) {
				continue
			}
			c := card{Item: item, SourceID: src.id, SourceName: src.name, Badge: "待定档"}
			if c.Kind == "" {
				c.Kind = "drama"
			}
			if src.id == "tvmaze" {
				c.Badge = "计划播出"
			} else if c.Date != "" {
				c.Badge = "平台排期"
			}
			cards = append(cards, c)
		}
	}
	if v.Mode == "waiting" {
		v.Heading, v.Subheading = "国剧待播", "优酷和爱奇艺官方待播栏目，尚不代表正片上线。"
		for _, c := range cards {
			if v.Filter == "all" || c.SourceID == v.Filter {
				v.Cards = append(v.Cards, c)
			}
		}
		slices.SortStableFunc(v.Cards, func(a, b card) int {
			if a.Date != "" && b.Date == "" {
				return -1
			}
			if a.Date == "" && b.Date != "" {
				return 1
			}
			return 0
		})
	} else {
		today := now.In(catalog.Beijing)
		v.Date = today.Format(catalog.DayLayout)
		if requested, err := time.ParseInLocation(catalog.DayLayout, query.Get("date"), catalog.Beijing); err == nil {
			end := today.AddDate(0, 0, tvmaze.Window-1).Format(catalog.DayLayout)
			if requested.Format(catalog.DayLayout) >= v.Date && requested.Format(catalog.DayLayout) <= end {
				v.Date = requested.Format(catalog.DayLayout)
			}
		}
		weekdays := [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}
		for i := range tvmaze.Window {
			day := today.AddDate(0, 0, i)
			key, label := day.Format(catalog.DayLayout), day.Format("1/02")
			if i == 0 {
				label = "今天"
			} else if i == 1 {
				label = "明天"
			}
			tab := dateTab{choice: choice{label, link(key, v.Filter), v.Date == key}, Weekday: weekdays[day.Weekday()]}
			for _, c := range cards {
				if v.Filter != "all" && c.Kind != v.Filter {
					continue
				}
				if c.ScheduledOn == key || (c.SourceID != "tvmaze" && catalog.MatchesDay(c.Date, day)) {
					tab.Count++
					if tab.Active {
						v.Cards = append(v.Cards, c)
					}
				}
			}
			v.Dates = append(v.Dates, tab)
			if tab.Active {
				v.Heading, v.Subheading = label, day.Format("1月2日")+" · "+tab.Weekday
				if i > 0 {
					v.Previous = link(day.AddDate(0, 0, -1).Format(catalog.DayLayout), v.Filter)
				}
				if i+1 < tvmaze.Window {
					v.Next = link(day.AddDate(0, 0, 1).Format(catalog.DayLayout), v.Filter)
				}
			}
		}
		slices.SortStableFunc(v.Cards, func(a, b card) int {
			if a.ScheduledOn == "" && b.ScheduledOn != "" {
				return -1
			}
			if a.ScheduledOn != "" && b.ScheduledOn == "" {
				return 1
			}
			return strings.Compare(a.Date, b.Date)
		})
	}
	for i, key := range filterKeys {
		v.Filters = append(v.Filters, choice{labels[i], link(v.Date, key), v.Filter == key})
	}
	return v
}
