package tvmaze

import "testing"

func TestCalendarPrecisionAndGrouping(t *testing.T) {
	a := episode{ID: 1, Type: "regular", Season: 2, Number: 2, Airdate: "2026-11-19", Airtime: "20:00", Airstamp: "2026-11-19T20:00:00-05:00"}
	a.Embedded.Show.ID, a.Embedded.Show.Name, a.Embedded.Show.Type = 12, "Example", "Scripted"
	b := a
	b.ID, b.Number = 2, 3
	c := a
	c.ID, c.Number, c.Airtime = 3, 4, ""
	d := a
	d.ID, d.Type = 4, "significant_special"
	items := collect([]episode{b, a, c, d, b}, "2026-11-19", "2026-11-22")
	if len(items) != 2 || items[0].ScheduledOn != "2026-11-20" || items[0].Date != "09:00" || items[0].Episode != "S02E02 · S02E03" {
		t.Fatalf("unexpected grouped calendar: %+v", items)
	}
	if items[1].ScheduledOn != "2026-11-19" || items[1].Date != "原地区日期 · 时间未公布" {
		t.Fatalf("date-only precision lost: %+v", items[1])
	}
}
