package iqiyi

// The upcoming feed groups regular series and some short/AI productions under
// the same channel. Hold these exact album IDs out until their format is clear.
func IncludeDrama(id string) bool {
	switch id {
	case "5695878872450501": // 超能足球: its official trailer lists an animation micro-drama registration.
		return false
	case "2688559109420501", // 百草追凶
		"2897924395674301", // 这里是火星
		"1375413616741301", // 天地男儿
		"5536247868759801", // 生化危机9420
		"5241050836803501", // 怒火觉醒
		"1691466960731101": // 杀敌
		return false // Pending format verification, not a confirmed classification.
	default:
		return true
	}
}
