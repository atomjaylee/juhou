package main

import "github.com/atomjaylee/juhou/internal/catalog"

// Backfilled web premieres. See docs/drama-history.md for the supporting records.
var premiereHistory = []struct {
	platform string
	item     catalog.Item
}{
	{"tencent", catalog.Item{ID: "mzc00200zsqz54y", Title: "走马上任", Date: "2026年11月2日 12:00", Page: "https://v.qq.com/x/cover/mzc00200zsqz54y/v4102cvlyfo.html", Poster: "https://pic8.iqiyipic.com/image/20260530/57/6b/a_100844902_m_601_260_360.webp"}},
	{"youku", catalog.Item{ID: "aedc393daa324207acea", Title: "谷雨", Date: "2026年11月5日 18:00", Page: "https://v.youku.com/v_show/id_XNjU4NDA0NjMwNA==.html", Poster: "https://pic1.iqiyipic.com/image/20260517/66/b3/a_100826406_m_601_260_360.webp"}},
	{"iqiyi", catalog.Item{ID: "5033289882239001", Title: "折月亮", Date: "2026年11月6日", Page: "https://www.iqiyi.com/v_1nj820ys5vg.html", Poster: "https://pic8.iqiyipic.com/image/20261106/4d/10/a_100671203_m_601_m7_260_360.webp"}},
	{"mango", catalog.Item{ID: "817372", Title: "今天是太阳雨", Date: "2026年11月6日", Page: "https://www.mgtv.com/h/817372.html", Poster: "https://1img.hitv.com/preview/sp_images/2025/12/09/202512091024204251931.jpg"}},
	{"tencent", catalog.Item{ID: "mzc002007ircemz", Title: "玫瑰战争", Date: "2026年11月6日 18:00", Page: "https://v.qq.com/x/cover/mzc002007ircemz/h4102rct868.html", Poster: "https://pic2.iqiyipic.com/image/20261109/db/b1/a_101784155_m_601_260_360.webp"}},
	{"tencent", catalog.Item{ID: "mzc002006266llu", Title: "多喜一家人", Date: "2026年11月16日 20:00", Page: "https://v.qq.com/x/cover/mzc002006266llu/x41025f9wo7.html", Poster: "https://pic5.iqiyipic.com/image/20260716/7b/12/a_101217618_m_601_260_360.webp"}},
	{"mango", catalog.Item{ID: "860383", Title: "宝珠", Date: "2026年11月18日 12:00", Page: "https://www.mgtv.com/b/860383/24797483.html", Poster: "https://0img.hitv.com/preview/sp_images/2026/11/16/202611160905200594784.jpg"}},
}
