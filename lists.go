package main

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomjaylee/juhou/internal/tmdb"
)

type curatedCollectionSeed struct {
	ID    int64
	Name  string
	Query string
	Tag   string
}

var curatedCollections = []curatedCollectionSeed{
	{ID: 1241, Name: "哈利·波特系列", Tag: "奇幻经典"},
	{ID: 119, Name: "指环王系列", Tag: "史诗奇幻"},
	{ID: 121938, Name: "霍比特人系列", Tag: "史诗奇幻"},
	{ID: 726871, Name: "沙丘系列", Tag: "科幻史诗"},
	{ID: 86311, Name: "复仇者联盟系列", Tag: "漫威宇宙"},
	{ID: 263, Name: "黑暗骑士三部曲", Tag: "超英神作"},
	{ID: 87359, Name: "碟中谍系列", Tag: "动作谍战"},
	{ID: 645, Name: "007 詹姆斯·邦德系列", Tag: "经典谍战"},
	{ID: 10, Name: "星球大战系列", Tag: "太空歌剧"},
	{ID: 2344, Name: "黑客帝国系列", Tag: "赛博科幻"},
	{ID: 87096, Name: "阿凡达系列", Tag: "视效巨制"},
	{ID: 328, Name: "侏罗纪公园系列", Tag: "冒险经典"},
	{ID: 295, Name: "加勒比海盗系列", Tag: "奇幻冒险"},
	{ID: 9485, Name: "速度与激情系列", Tag: "动作飙车"},
	{ID: 230, Name: "教父三部曲", Tag: "影史传奇"},
	{ID: 8091, Name: "异形系列", Tag: "科幻惊悚"},
	{ID: 10194, Name: "玩具总动员系列", Tag: "皮克斯经典"},
	{ID: 77816, Name: "功夫熊猫系列", Tag: "动画喜剧"},
	{ID: 10455, Name: "名侦探柯南剧场版", Tag: "推理动画"},
	{ID: 722971, Name: "流浪地球系列", Tag: "国产科幻"},
	{ID: 528887, Name: "唐人街探案系列", Tag: "国产悬疑"},
	{ID: 531241, Name: "蜘蛛侠（MCU）系列", Tag: "漫威宇宙"},
	{ID: 131292, Name: "钢铁侠系列", Tag: "漫威宇宙"},
	{ID: 8650, Name: "变形金刚系列", Tag: "机甲动作"},
	{Name: "黄飞鸿系列", Query: "黄飞鸿", Tag: "华语功夫"},
	{ID: 89137, Name: "驯龙高手系列", Tag: "梦工厂动画"},
	{ID: 70068, Name: "叶问系列", Tag: "华语功夫"},
	{ID: 94032, Name: "警察故事系列", Tag: "港片经典"},
	{ID: 44215, Name: "无间道系列", Tag: "港片经典"},
	{ID: 404609, Name: "疾速追杀系列", Tag: "硬核动作"},
	{ID: 8945, Name: "疯狂的麦克斯系列", Tag: "末世动作"},
	{ID: 131635, Name: "饥饿游戏系列", Tag: "科幻反乌托邦"},
	{ID: 8354, Name: "冰川时代系列", Tag: "合家欢动画"},
	{ID: 86066, Name: "神偷奶爸系列", Tag: "合家欢动画"},
	{ID: 573436, Name: "蜘蛛侠：平行宇宙", Tag: "动画神作"},
	{ID: 1022790, Name: "头脑特工队系列", Tag: "皮克斯经典"},
}

type doubanSeedEntry struct {
	Rank   int
	TMDBID int64
	Title  string
	Year   string
	Rating string
	Quote  string
}

var doubanTop50 = []doubanSeedEntry{
	{1, 278, "肖申克的救赎", "1994", "9.7", "希望让人自由。"},
	{2, 10997, "霸王别姬", "1993", "9.6", "风华绝代。"},
	{3, 597, "泰坦尼克号", "1997", "9.5", "失去的才是永恒的。"},
	{4, 13, "阿甘正传", "1994", "9.5", "一部美国近现代史。"},
	{5, 129, "千与千寻", "2001", "9.4", "最好的宫崎骏，最好的久石让。"},
	{6, 637, "美丽人生", "1997", "9.5", "最美的谎言。"},
	{7, 157336, "星际穿越", "2014", "9.4", "爱是一种力量，让我们超越时空感知它的存在。"},
	{8, 27205, "盗梦空间", "2010", "9.4", "诺兰给了我们一场无法盗取的梦。"},
	{9, 37165, "楚门的世界", "1998", "9.4", "如果再也不能见到你，祝你早安，午安，晚安。"},
	{10, 424, "辛德勒的名单", "1993", "9.5", "拯救一个人，就是拯救整个世界。"},
	{11, 28178, "忠犬八公的故事", "2009", "9.4", "永远都不能忘记你所爱的人。"},
	{12, 10376, "海上钢琴师", "1998", "9.3", "每个人都要走一条坚定了就不回头的路。"},
	{13, 20453, "三傻大闹宝莱坞", "2009", "9.2", "英俊版憨豆，高情商版谢耳朵。"},
	{14, 5528, "放牛班的春天", "2004", "9.3", "天籁一般的童声，是最接近上帝的存在。"},
	{15, 10681, "机器人总动员", "2008", "9.3", "小瓦力，大人生。"},
	{16, 269149, "疯狂动物城", "2016", "9.2", "迪士尼给我们营造的乌托邦就是这样，永远善良勇敢。"},
	{17, 10775, "无间道", "2002", "9.3", "香港电影史上永不过时的杰作。"},
	{18, 37257, "控方证人", "1957", "9.6", "比利·怀德满分作品。"},
	{19, 10474, "大话西游之大圣娶亲", "1995", "9.2", "一生所爱。"},
	{20, 81481, "熔炉", "2011", "9.4", "我们一路奋战不是为了改变世界，而是为了不让世界改变我们。"},
	{21, 238, "教父", "1972", "9.3", "千万不要记恨你的对手，这样会让你失去理智。"},
	{22, 77338, "触不可及", "2011", "9.3", "满满温情的高雅喜剧。"},
	{23, 1402, "当幸福来敲门", "2006", "9.2", "平民励志片。"},
	{24, 354912, "寻梦环游记", "2017", "9.1", "死亡不是真的逝去，遗忘才是永恒的消亡。"},
	{25, 746, "末代皇帝", "1987", "9.3", "“不要跟我比惨，我比你更惨”再适合这部电影不过了。"},
	{26, 8392, "龙猫", "1988", "9.2", "人人心中都有个龙猫，童年就永远不会消失。"},
	{27, 43949, "怦然心动", "2010", "9.1", "真正的幸福是来自内心深处。"},
	{28, 31439, "活着", "1994", "9.3", "张艺谋最好的电影。"},
	{29, 671, "哈利·波特与魔法石", "2001", "9.2", "童话世界的开端。"},
	{30, 155, "蝙蝠侠：黑暗骑士", "2008", "9.2", "无尽的黑暗。"},
	{31, 122, "指环王3：王者无敌", "2003", "9.3", "史诗的终章。"},
	{32, 517929, "我不是药神", "2018", "9.0", "对我们国家而言，这样的电影多一部是一部。"},
	{33, 770, "乱世佳人", "1939", "9.3", "Tomorrow is another day."},
	{34, 14160, "飞屋环游记", "2009", "9.1", "最后那些最无聊的事情，才是最值得怀念的。"},
	{35, 226486, "素媛", "2013", "9.3", "受过伤害的人总是笑得最开心，因为他们不愿意让身边的人承受一样的痛苦。"},
	{36, 389, "十二怒汉", "1957", "9.4", "1957年的理想主义。"},
	{37, 4935, "哈尔的移动城堡", "2004", "9.1", "带着心爱的人在天空飞翔。"},
	{38, 56715, "让子弹飞", "2010", "9.0", "你给我翻译翻译，神马叫做TMD的惊喜。"},
	{39, 360814, "摔跤吧！爸爸", "2016", "9.0", "你不是在为你一个人战斗，你要让千千万万的女性看到女生并不是只能相夫教子。"},
	{40, 640, "猫鼠游戏", "2002", "9.1", "骗子大师和执著警探的你追我跑故事。"},
	{41, 10515, "天空之城", "1986", "9.2", "对天空的追逐，永不停止。"},
	{42, 24153, "鬼子来了", "2000", "9.3", "对敌人的仁慈，就是对自己残忍。"},
	{43, 340677, "海蒂和爷爷", "2015", "9.3", "如果生活中有什么使你感到快乐，那就去做吧！不要管别人说什么。"},
	{44, 41819, "大闹天宫", "1961", "9.4", "经典之作，历久弥新。"},
	{45, 9475, "闻香识女人", "1992", "9.1", "史上最美的探戈。"},
	{46, 804, "罗马假日", "1953", "9.1", "爱情哪怕只有一天。"},
	{47, 11216, "天堂电影院", "1988", "9.2", "那些吻戏，那些青春，都在影院的黑暗里被泪水冲刷得无比清晰。"},
	{48, 490132, "绿皮书", "2018", "8.9", "去除成见，需要勇气。"},
	{49, 207, "死亡诗社", "1989", "9.2", "当一个死水般的体制内出现一个活跃的变数时，所有的腐臭都站在了光明的对面。"},
	{50, 121, "指环王2：双塔奇兵", "2002", "9.2", "承前启后的史诗篇章。"},
}

type listMovieItem struct {
	Rank           int    `json:"rank,omitempty"`
	TMDBID         int64  `json:"tmdb_id"`
	Title          string `json:"title"`
	Year           string `json:"year,omitempty"`
	ReleaseDate    string `json:"release_date,omitempty"`
	Rating         string `json:"rating,omitempty"`
	DoubanRating   string `json:"douban_rating,omitempty"`
	Quote          string `json:"quote,omitempty"`
	Overview       string `json:"overview,omitempty"`
	Thumb          string `json:"thumb,omitempty"`
	Poster         string `json:"poster,omitempty"`
	TMDBURL        string `json:"tmdb_url"`
	PanHref        string `json:"pan_href"`
	EmbyInLibrary  bool   `json:"emby_in_library,omitempty"`
	EmbyItemID     string `json:"emby_item_id,omitempty"`
	EmbyResolution string `json:"emby_res,omitempty"`
	EmbyHasZhSub   bool   `json:"emby_zh,omitempty"`
	MPSubscribed   bool   `json:"mp_subscribed,omitempty"`
	MPSubID        int    `json:"mp_sub_id,omitempty"`
	MPState        string `json:"mp_state,omitempty"`
	MPBestVersion  bool   `json:"mp_best,omitempty"`
}

type listCollectionSummary struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Tag         string   `json:"tag,omitempty"`
	FromLibrary bool     `json:"from_library,omitempty"`
	Overview    string   `json:"overview,omitempty"`
	Poster      string   `json:"poster,omitempty"`
	Backdrop    string   `json:"backdrop,omitempty"`
	Posters     []string `json:"posters,omitempty"`
	YearRange   string   `json:"year_range,omitempty"`
	TotalCount  int      `json:"total_count"`
	EmbyCount   int      `json:"emby_count"`
	MPCount     int      `json:"mp_count"`
}

type listCollectionResponse struct {
	OK             bool            `json:"ok"`
	ID             int64           `json:"id"`
	Name           string          `json:"name"`
	Overview       string          `json:"overview,omitempty"`
	Poster         string          `json:"poster,omitempty"`
	Backdrop       string          `json:"backdrop,omitempty"`
	YearRange      string          `json:"year_range,omitempty"`
	TotalCount     int             `json:"total_count"`
	EmbyCount      int             `json:"emby_count"`
	MPCount        int             `json:"mp_count"`
	EmbyConfigured bool            `json:"emby_configured"`
	MPConfigured   bool            `json:"mp_configured"`
	Parts          []listMovieItem `json:"parts"`
}

func annotateListMovie(item *listMovieItem, emIdx embyIndex, emConfigured bool, mpIdx mpSubIndex, mpConfigured bool) {
	if item.TMDBID > 0 {
		item.TMDBURL = fmt.Sprintf("https://www.themoviedb.org/movie/%d", item.TMDBID)
	}
	item.PanHref = buildSearchPanHref(true, item.TMDBID, item.Title)
	if emConfigured {
		var tmp card
		tmp.TMDBID = item.TMDBID
		tmp.Title = item.Title
		tmp.Movie = true
		annotateCardWithEmby(&tmp, emIdx, true, "")
		if tmp.EmbyInLibrary {
			item.EmbyInLibrary = true
			item.EmbyItemID = tmp.EmbyItemID
			item.EmbyResolution = tmp.EmbyResolution
			item.EmbyHasZhSub = tmp.EmbyHasZhSub
		}
	}
	if mpConfigured {
		if sub, ok := mpIdx.matchCard(item.TMDBID, item.Title, 0, true); ok {
			item.MPSubscribed = true
			item.MPSubID = sub.ID
			item.MPState = sub.State
			item.MPBestVersion = sub.BestVersion
		}
	}
}

func buildCollectionResponse(detail tmdb.CollectionDetail, emIdx embyIndex, emConfigured bool, mpIdx mpSubIndex, mpConfigured bool) listCollectionResponse {
	poster := ""
	if detail.PosterPath != "" {
		poster = posterProxyURL("https://image.tmdb.org/t/p/w780"+detail.PosterPath, false)
	}
	backdrop := ""
	if detail.BackdropPath != "" {
		backdrop = posterProxyURL("https://image.tmdb.org/t/p/w780"+detail.BackdropPath, false)
	}
	parts := make([]listMovieItem, 0, len(detail.Parts))
	embyCount := 0
	mpCount := 0
	minYear, maxYear := "", ""
	for i, p := range detail.Parts {
		year := ""
		if len(p.ReleaseDate) >= 4 {
			year = p.ReleaseDate[:4]
			if minYear == "" || year < minYear {
				minYear = year
			}
			if maxYear == "" || year > maxYear {
				maxYear = year
			}
		}
		pURL := ""
		if p.PosterPath != "" {
			pURL = "https://image.tmdb.org/t/p/w780" + p.PosterPath
		}
		rating := ""
		if p.VoteAverage > 0 {
			rating = fmt.Sprintf("%.1f", p.VoteAverage)
		}
		item := listMovieItem{
			Rank:        i + 1,
			TMDBID:      p.ID,
			Title:       p.Title,
			Year:        year,
			ReleaseDate: p.ReleaseDate,
			Rating:      rating,
			Overview:    p.Overview,
			Thumb:       posterProxyURL(pURL, true),
			Poster:      posterProxyURL(pURL, false),
		}
		annotateListMovie(&item, emIdx, emConfigured, mpIdx, mpConfigured)
		if item.EmbyInLibrary {
			embyCount++
		}
		if item.MPSubscribed {
			mpCount++
		}
		parts = append(parts, item)
	}
	yearRange := ""
	if minYear != "" && maxYear != "" {
		if minYear == maxYear {
			yearRange = minYear
		} else {
			yearRange = minYear + " – " + maxYear
		}
	}
	return listCollectionResponse{
		OK:             true,
		ID:             detail.ID,
		Name:           detail.Name,
		Overview:       detail.Overview,
		Poster:         poster,
		Backdrop:       backdrop,
		YearRange:      yearRange,
		TotalCount:     len(parts),
		EmbyCount:      embyCount,
		MPCount:        mpCount,
		EmbyConfigured: emConfigured,
		MPConfigured:   mpConfigured,
		Parts:          parts,
	}
}

func summarizeCollection(detail tmdb.CollectionDetail, tag string, emIdx embyIndex, emConfigured bool, mpIdx mpSubIndex, mpConfigured bool) listCollectionSummary {
	full := buildCollectionResponse(detail, emIdx, emConfigured, mpIdx, mpConfigured)
	posters := make([]string, 0, 3)
	for _, p := range full.Parts {
		if p.Thumb != "" {
			posters = append(posters, p.Thumb)
			if len(posters) >= 3 {
				break
			}
		}
	}
	backdrop := full.Backdrop
	if backdrop == "" {
		for _, p := range detail.Parts {
			if p.BackdropPath != "" {
				backdrop = posterProxyURL("https://image.tmdb.org/t/p/w780"+p.BackdropPath, false)
				break
			}
		}
	}
	return listCollectionSummary{
		ID:         full.ID,
		Name:       full.Name,
		Tag:        tag,
		Overview:   full.Overview,
		Poster:     full.Poster,
		Backdrop:   backdrop,
		Posters:    posters,
		YearRange:  full.YearRange,
		TotalCount: full.TotalCount,
		EmbyCount:  full.EmbyCount,
		MPCount:    full.MPCount,
	}
}

func registerListsRoutes(mux *http.ServeMux, store *listsCacheStore, tmdbClient *tmdb.Client, mp *mpManager, em *embyManager) {
	if store == nil {
		store = newListsCacheStore(nil)
	}
	loadStates := func(ctx context.Context) (embyIndex, bool, mpSubIndex, bool) {
		var emIdx embyIndex
		emConfigured := false
		if em != nil {
			emSt := em.State(ctx)
			emConfigured = emSt.Configured
			emIdx = buildEmbyIndex(emSt)
		}
		var mpIdx mpSubIndex
		mpConfigured := false
		if mp != nil {
			mpSt := mp.State(ctx)
			mpConfigured = mpSt.Configured
			if mpConfigured {
				mpIdx = buildMPSubIndex(mpSt.Subs)
			}
		}
		return emIdx, emConfigured, mpIdx, mpConfigured
	}

	// Non-blocking curated + Emby library collections list (reads SQLite-backed memory cache in <5ms, warms rest in background)
	mux.HandleFunc("GET /api/lists/collections", func(w http.ResponseWriter, r *http.Request) {
		emIdx, emConfigured, mpIdx, mpConfigured := loadStates(r.Context())
		if tmdbClient == nil || !tmdbClient.HasToken() {
			writeJSONResponse(w, http.StatusOK, map[string]any{
				"ok":              false,
				"error":           "需在设置中配置 TMDB 令牌以加载系列电影合集",
				"tmdb_enabled":    false,
				"emby_configured": emConfigured,
				"mp_configured":   mpConfigured,
				"collections":     []listCollectionSummary{},
			})
			return
		}

		seenColIDs := map[int64]bool{}
		out := make([]listCollectionSummary, 0, len(curatedCollections)+16)
		needsWarm := false

		// 1. Instant read of all cached curated collections
		for _, seed := range curatedCollections {
			colID := seed.ID
			if colID < 1 && seed.Query != "" {
				if qid, ok := store.GetQueryColID(seed.Query); ok {
					colID = qid
					if colID == 0 {
						continue
					}
				}
			}
			if colID < 1 {
				needsWarm = true
				continue
			}
			seenColIDs[colID] = true
			if detail, ok := store.GetCollection(colID); ok {
				if len(detail.Parts) == 0 {
					continue
				}
				if detail.Name == "" {
					detail.Name = seed.Name
				}
				out = append(out, summarizeCollection(detail, seed.Tag, emIdx, emConfigured, mpIdx, mpConfigured))
			} else {
				needsWarm = true
			}
		}

		// Cold-start fallback: if cache is completely empty (brand-new DB), quickly fetch first 10 curated collections within 2.5s
		if len(out) == 0 {
			bootCtx, bootCancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
			limit := min(10, len(curatedCollections))
			bootRes := make([]*listCollectionSummary, limit)
			sem := make(chan struct{}, 6)
			var wg sync.WaitGroup
			for i := 0; i < limit; i++ {
				seed := curatedCollections[i]
				if seed.ID < 1 {
					continue
				}
				wg.Add(1)
				go func(idx int, s curatedCollectionSeed) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					if detail, err := tmdbClient.Collection(bootCtx, s.ID); err == nil && len(detail.Parts) > 0 {
						if detail.Name == "" {
							detail.Name = s.Name
						}
						store.PutCollection(detail)
						sum := summarizeCollection(detail, s.Tag, emIdx, emConfigured, mpIdx, mpConfigured)
						bootRes[idx] = &sum
					}
				}(i, seed)
			}
			wg.Wait()
			bootCancel()
			for _, item := range bootRes {
				if item != nil {
					out = append(out, *item)
				}
			}
			needsWarm = true
		}

		// 2. Instant read of all Emby library discovered collections from cache
		if emConfigured && len(emIdx.byTMDB) > 0 {
			for k := range emIdx.byTMDB {
				if !k.isMovie || k.tmdbID < 1 {
					continue
				}
				cid, ok := store.GetMovieColRef(k.tmdbID)
				if !ok {
					needsWarm = true
					continue
				}
				if cid < 1 || seenColIDs[cid] {
					continue
				}
				if detail, ok := store.GetCollection(cid); ok {
					seenColIDs[cid] = true
					if len(detail.Parts) >= 2 {
						sum := summarizeCollection(detail, "片库系列", emIdx, emConfigured, mpIdx, mpConfigured)
						sum.FromLibrary = true
						if sum.EmbyCount > 0 {
							out = append(out, sum)
						}
					}
				} else {
					needsWarm = true
				}
			}

			// Prioritize collections the user has in Emby (partially collected first, then completed, then uncollected classics)
			slices.SortStableFunc(out, func(a, b listCollectionSummary) int {
				rank := func(c listCollectionSummary) int {
					if c.EmbyCount > 0 && c.EmbyCount < c.TotalCount {
						return 0
					}
					if c.EmbyCount > 0 && c.EmbyCount >= c.TotalCount {
						return 1
					}
					return 2
				}
				if c := cmp.Compare(rank(a), rank(b)); c != 0 {
					return c
				}
				if rank(a) < 2 {
					if c := cmp.Compare(b.EmbyCount, a.EmbyCount); c != 0 {
						return c
					}
				}
				return 0
			})
		}

		if needsWarm && !store.RecentlyWarmed() {
			store.TriggerWarm(tmdbClient, em)
		}

		totalMovies, totalEmby, totalMP := 0, 0, 0
		for _, item := range out {
			totalMovies += item.TotalCount
			totalEmby += item.EmbyCount
			totalMP += item.MPCount
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":              true,
			"tmdb_enabled":    true,
			"emby_configured": emConfigured,
			"mp_configured":   mpConfigured,
			"discovering":     store.warming.Load(),
			"total_movies":    totalMovies,
			"emby_count":      totalEmby,
			"mp_count":        totalMP,
			"collections":     out,
		})
	})

	// Search TMDB collections
	mux.HandleFunc("GET /api/lists/collections/search", func(w http.ResponseWriter, r *http.Request) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		emIdx, emConfigured, mpIdx, mpConfigured := loadStates(r.Context())
		if q == "" {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collections": []listCollectionSummary{}})
			return
		}
		if tmdbClient == nil || !tmdbClient.HasToken() {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "error": "未配置 TMDB 令牌", "collections": []listCollectionSummary{}})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		hits, err := tmdbClient.SearchCollections(ctx, q)
		if err != nil {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": false, "error": "搜索系列失败", "collections": []listCollectionSummary{}})
			return
		}
		if len(hits) > 10 {
			hits = hits[:10]
		}
		results := make([]*listCollectionSummary, len(hits))
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		for i, h := range hits {
			wg.Add(1)
			go func(idx int, hit tmdb.CollectionSearchHit) {
				defer wg.Done()
				if detail, ok := store.GetCollection(hit.ID); ok && len(detail.Parts) > 0 {
					sum := summarizeCollection(detail, "", emIdx, emConfigured, mpIdx, mpConfigured)
					results[idx] = &sum
					return
				}
				sem <- struct{}{}
				defer func() { <-sem }()
				detail, derr := tmdbClient.Collection(ctx, hit.ID)
				if derr != nil || len(detail.Parts) == 0 {
					return
				}
				store.PutCollection(detail)
				sum := summarizeCollection(detail, "", emIdx, emConfigured, mpIdx, mpConfigured)
				results[idx] = &sum
			}(i, h)
		}
		wg.Wait()
		out := make([]listCollectionSummary, 0, len(results))
		for _, item := range results {
			if item != nil {
				out = append(out, *item)
			}
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":              true,
			"emby_configured": emConfigured,
			"mp_configured":   mpConfigured,
			"collections":     out,
		})
	})

	// Single collection detail (SQLite cached)
	mux.HandleFunc("GET /api/lists/collection/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeJSONResponse(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "无效的系列 ID"})
			return
		}
		emIdx, emConfigured, mpIdx, mpConfigured := loadStates(r.Context())
		if detail, ok := store.GetCollection(id); ok {
			writeJSONResponse(w, http.StatusOK, buildCollectionResponse(detail, emIdx, emConfigured, mpIdx, mpConfigured))
			return
		}
		if tmdbClient == nil || !tmdbClient.HasToken() {
			writeJSONResponse(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "未配置 TMDB 令牌"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		detail, err := tmdbClient.Collection(ctx, id)
		if err != nil {
			writeJSONResponse(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "暂时无法读取该系列信息"})
			return
		}
		store.PutCollection(detail)
		writeJSONResponse(w, http.StatusOK, buildCollectionResponse(detail, emIdx, emConfigured, mpIdx, mpConfigured))
	})

	// Check which collection a movie belongs to (SQLite cached)
	mux.HandleFunc("GET /api/movie/{id}/collection", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
			return
		}
		emIdx, emConfigured, mpIdx, mpConfigured := loadStates(r.Context())
		colID, hasCachedRef := store.GetMovieColRef(id)
		if hasCachedRef && colID == 0 {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
			return
		}
		if !hasCachedRef {
			if tmdbClient == nil || !tmdbClient.HasToken() {
				writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			ref, rerr := tmdbClient.MovieCollectionRef(ctx, id)
			cancel()
			if rerr != nil {
				writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
				return
			}
			if ref == nil || ref.ID < 1 {
				store.PutMovieColRef(id, 0)
				writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
				return
			}
			colID = ref.ID
			store.PutMovieColRef(id, colID)
		}
		detail, ok := store.GetCollection(colID)
		if !ok {
			if tmdbClient == nil || !tmdbClient.HasToken() {
				writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			var derr error
			detail, derr = tmdbClient.Collection(ctx, colID)
			cancel()
			if derr != nil {
				writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
				return
			}
			store.PutCollection(detail)
		}
		if len(detail.Parts) <= 1 {
			writeJSONResponse(w, http.StatusOK, map[string]any{"ok": true, "collection": nil})
			return
		}
		sum := summarizeCollection(detail, "", emIdx, emConfigured, mpIdx, mpConfigured)
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":              true,
			"emby_configured": emConfigured,
			"mp_configured":   mpConfigured,
			"collection":      sum,
		})
	})

	// Ranked charts: douban (Top 50 classics, SQLite cached) or tmdb_top (TMDB Top 100)
	mux.HandleFunc("GET /api/lists/chart", func(w http.ResponseWriter, r *http.Request) {
		chartID := strings.TrimSpace(r.URL.Query().Get("id"))
		if chartID == "" {
			chartID = "douban"
		}
		emIdx, emConfigured, mpIdx, mpConfigured := loadStates(r.Context())
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()

		var title, subtitle string
		var items []listMovieItem
		warming := false

		switch chartID {
		case "tmdb_top":
			title = "TMDB 高分电影榜"
			subtitle = "全球影迷评分最高的 100 部电影"
			if tmdbClient == nil || !tmdbClient.HasToken() {
				writeJSONResponse(w, http.StatusOK, map[string]any{
					"ok": false, "error": "需在设置中配置 TMDB 令牌以加载高分榜", "items": []listMovieItem{},
				})
				return
			}
			hits, err := tmdbClient.TopRatedMovies(ctx, 5)
			if err != nil {
				writeJSONResponse(w, http.StatusOK, map[string]any{
					"ok": false, "error": "加载 TMDB 高分榜失败，请稍后重试", "items": []listMovieItem{},
				})
				return
			}
			items = make([]listMovieItem, 0, len(hits))
			for i, hit := range hits {
				pURL := ""
				if hit.PosterPath != "" {
					pURL = "https://image.tmdb.org/t/p/w780" + hit.PosterPath
				}
				year := ""
				if len(hit.ReleaseDate) >= 4 {
					year = hit.ReleaseDate[:4]
				}
				rating := ""
				if hit.VoteAverage > 0 {
					rating = fmt.Sprintf("%.1f", hit.VoteAverage)
				}
				item := listMovieItem{
					Rank:        i + 1,
					TMDBID:      hit.ID,
					Title:       hit.Title,
					Year:        year,
					ReleaseDate: hit.ReleaseDate,
					Rating:      rating,
					Overview:    hit.Overview,
					Thumb:       posterProxyURL(pURL, true),
					Poster:      posterProxyURL(pURL, false),
				}
				annotateListMovie(&item, emIdx, emConfigured, mpIdx, mpConfigured)
				items = append(items, item)
			}
		default:
			chartID = "douban"
			title = "豆瓣电影 Top 250"
			subtitle = "豆瓣实时 Top 250 影史经典 · 精确对齐 Emby 片库与 TMDB"
			dbList, ok := store.GetDoubanList()
			if !ok {
				if fetched, err := fetchDoubanTop250(ctx, nil); err == nil && len(fetched) > 0 {
					store.PutDoubanList(fetched)
					dbList = fetched
				}
			}
			if len(dbList) == 0 {
				writeJSONResponse(w, http.StatusOK, map[string]any{
					"ok": false, "error": "暂时无法获取豆瓣 Top 250 榜单，请稍后重试", "items": []listMovieItem{},
				})
				return
			}

			items = make([]listMovieItem, len(dbList))
			unresolved := 0
			for i, entry := range dbList {
				item := listMovieItem{
					Rank:         entry.Rank,
					Title:        entry.Title,
					Year:         entry.Year,
					DoubanRating: entry.Rating,
					Quote:        entry.Quote,
				}
				if entry.CoverURL != "" {
					item.Thumb = posterProxyURL(entry.CoverURL, true)
					item.Poster = posterProxyURL(entry.CoverURL, false)
				}
				if hit, ok := store.GetDoubanTMDB(entry.DoubanID); ok {
					if hit.ID > 0 {
						item.TMDBID = hit.ID
						if hit.PosterPath != "" {
							pURL := "https://image.tmdb.org/t/p/w780" + hit.PosterPath
							item.Thumb = posterProxyURL(pURL, true)
							item.Poster = posterProxyURL(pURL, false)
						}
						if hit.ReleaseDate != "" {
							item.ReleaseDate = hit.ReleaseDate
						}
						if hit.VoteAverage > 0 {
							item.Rating = fmt.Sprintf("%.1f", hit.VoteAverage)
						}
						item.Overview = hit.Overview
					}
				} else if tmdbClient != nil && tmdbClient.HasToken() {
					unresolved++
				}
				annotateListMovie(&item, emIdx, emConfigured, mpIdx, mpConfigured)
				items[i] = item
			}
			if unresolved > 0 && tmdbClient != nil && tmdbClient.HasToken() && !store.RecentlyWarmed() {
				store.TriggerWarm(tmdbClient, em)
			}
			warming = store.warming.Load()
		}

		embyCount, mpCount := 0, 0
		for _, it := range items {
			if it.EmbyInLibrary {
				embyCount++
			}
			if it.MPSubscribed {
				mpCount++
			}
		}
		writeJSONResponse(w, http.StatusOK, map[string]any{
			"ok":              true,
			"id":              chartID,
			"title":           title,
			"subtitle":        subtitle,
			"discovering":     warming,
			"total_count":     len(items),
			"emby_count":      embyCount,
			"mp_count":        mpCount,
			"emby_configured": emConfigured,
			"mp_configured":   mpConfigured,
			"items":           items,
		})
	})
}
