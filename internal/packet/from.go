package packet

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
)

// From reads the settings back out of a packet made before, so that another
// can be made like it. left names what was not taken.
func From(config map[string]any) (v Values, left []string, err error) {
	v = Values{}
	str := func(k string) string { s, _ := config[k].(string); return s }
	on := func(k string) bool { b, _ := config[k].(bool); return b }
	number := func(x any) string {
		switch n := x.(type) {
		case float64:
			return strconv.FormatFloat(n, 'f', -1, 64)
		case json.Number:
			return n.String()
		}
		return ""
	}
	set := func(id, s string) {
		if s != "" {
			v[id] = s
		}
	}
	flag := func(id, k string) {
		if on(k) {
			v[id] = true
		}
	}
	set("title", str("title"))
	set("topic", str("topicUrl"))
	switch str("funding") {
	case Fish:
		v["source"] = "🐟"
	case Points:
		v["source"] = "积分:" + str("pointsSystemId")
	default:
		v["source"] = "LDC"
	}
	money, _ := config["money"].(map[string]any)
	mode, _ := money["mode"].(string)
	name := map[string]string{"random": "拼手气", "fixed": "均分", "custom": "自定义", "timed_draw": "限时开奖"}[mode]
	if name == "" {
		return nil, nil, errors.New("这是代码判定红包，还抄不了")
	}
	v["mode"] = name
	if mode == "custom" {
		v["amounts"] = money["amounts"]
		if str("allocation") == "random" {
			v["order"] = "随机"
		}
	} else {
		v["amount"], v["count"] = money["totalAmount"], number(money["count"])
	}
	if a, _ := money["algorithm"].(string); a == "bounded_mean_v1" {
		v["split"] = "上下限"
	}
	if mode == "timed_draw" {
		set("limit", number(money["participantLimit"]))
		if full, ok := money["distributeFullPool"].(bool); ok && !full {
			v["fill"] = false
		}
	}
	deadline, _ := config["deadline"].(map[string]any)
	switch {
	case mode == "timed_draw" && number(money["countdownSeconds"]) != "":
		v["deadline"] = number(money["countdownSeconds"]) + "s"
	case deadline["mode"] == "duration" && number(deadline["value"]) != "":
		unit, _ := deadline["unit"].(string)
		v["deadline"] = number(deadline["value"]) + map[string]string{"minutes": "m", "hours": "h", "days": "d"}[unit]
	case deadline["mode"] == "at":
		left = append(left, "截止时间（原来写的是具体时间）")
	}
	if l, _ := config["passwords"].([]any); len(l) > 0 {
		v["passwords"] = l
	}
	flag("page_only", "forceDedicated")
	flag("square", "joinSquare")
	flag("raise", "allowRaise")
	flag("convert", "convertToBalance")
	flag("big", "largeShares")
	if t, ok := config["allowTokens"].(bool); ok && !t {
		v["tokens"] = false
	}
	if on("humanCheck") {
		if v["human"] = str("humanCheckMethod"); v["human"] == "" {
			v["human"] = "turnstile" // before there was a choice
		}
	}
	names := func(x any) (out []any) {
		l, _ := x.([]any)
		for _, p := range l {
			if m, ok := p.(map[string]any); ok {
				out = append(out, m["username"])
			}
		}
		return out
	}
	scope, _ := config["scope"].(map[string]any)
	if l, _ := scope["levels"].([]any); len(l) > 0 {
		var levels []any
		for _, x := range l {
			levels = append(levels, number(x))
		}
		v["levels"] = levels
	} else if scope["levels"] != nil {
		return nil, nil, fmt.Errorf("这个红包的等级范围是旧写法，还抄不了")
	}
	if u := names(scope["users"]); len(u) > 0 {
		v["users"] = u
	}
	if u := names(config["blocked"]); len(u) > 0 {
		v["blocked"] = u
	}
	if q := str("quantityVisibility"); q == "fuzzy" {
		v["quantity"] = "模糊"
	}
	set("page", str("pageUrl"))
	flag("page_open", "pageAutoOpen")
	set("before", str("beforeInfo"))
	set("after", str("afterClaimInfo"))
	set("end", str("afterEndInfo"))
	return v, left, nil
}
