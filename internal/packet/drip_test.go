package packet

import (
	"strings"
	"testing"
	"time"
)

func TestDripBodies(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	base := Values{"title": "晚上好", "amount": "10", "count": "3"}
	for _, c := range []struct {
		v    Values
		want string
	}{
		{nil, `{"count":3,"kind":"lucky","rule":"double","title":"晚上好","total":"10.00","ttlHours":24}`},
		{Values{"source": "💧", "mode": "均分", "deadline": "3d", "square": "是", "tokens": "否"}, `{"count":3,"kind":"equal","public":true,"title":"晚上好","tokensOk":false,"total":"10.00","ttlHours":72}`},
		{Values{"source": "LDC", "split": "上下浮动", "spread": "20", "min_level": "2"}, `{"count":3,"currency":"ldc","kind":"lucky","minLevel":2,"rule":"band","spread":20,"title":"晚上好","total":"10.00","ttlHours":24}`},
		{Values{"passwords": "恭喜发财大吉 新年快乐平安", "hint": "过年", "split": "随机切", "levels": []any{int64(3), int64(4)}}, `{"count":3,"hint":"过年","kind":"lucky","minLevel":3,"passwords":["恭喜发财大吉","新年快乐平安"],"rule":"cut","title":"晚上好","total":"10.00","ttlHours":24}`},
		{Values{"topic": "https://linux.do/t/topic/3163356/2", "human": "Cap turnstile", "open_at": "2026-12-26T00:00:00Z"}, `{"checks":["cap","turnstile"],"count":3,"kind":"lucky","openAt":"2026-12-26T00:00:00.000Z","rule":"double","title":"晚上好","topicId":3163356,"total":"10.00","ttlHours":24}`},
		// a lafish table with those columns empty, or taken away, is fine
		{Values{"quantity": "", "before": "-", "human": "不要", "levels": "0 1 2 3 4"}, `{"count":3,"kind":"lucky","rule":"double","title":"晚上好","total":"10.00","ttlHours":24}`},
	} {
		p, err := BuildDrip(1, base.Over(c.v), now)
		if got := text(p.DripBody("")); err != nil || got != c.want {
			t.Errorf("%v: %v\n got %s\nwant %s", c.v, err, got, c.want)
		}
	}
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"source": "🐟"}, "只能写 雨额 | LDC"},
		{Values{"mode": "自定义"}, "只能写 拼手气 | 均分"},
		{Values{"amounts": "1 2 3"}, "Drip 没有"},
		{Values{"amounts": []any{int64(1)}}, "Drip 没有"},
		{Values{"users": "neo"}, "Drip 没有"},
		{Values{"title": strings.Repeat("字", 41)}, "最多 40 个字"},
		{Values{"amount": "0.02"}, "每份至少 0.01"},
		{Values{"amount": "1000000.01"}, "最多 1000000"},
		{Values{"count": "1001"}, "1 到 1000"},
		{Values{"deadline": "2h"}, "1h | 6h"},
		{Values{"deadline": "2026-12-26 20:00"}, "1h | 6h"},
		{Values{"split": "上下浮动"}, "「上下浮动」要是 1 到 100"},
		{Values{"spread": "20"}, "只用于分法是上下浮动"},
		{Values{"mode": "均分", "split": "随机切"}, "只用于拼手气"},
		{Values{"levels": "2"}, "只能限制最低等级"},
		{Values{"levels": "1 3 4"}, "只能限制最低等级"},
		{Values{"levels": "3 4", "min_level": "2"}, "对不上"},
		{Values{"hint": "a"}, "只用于口令红包"},
		{Values{"passwords": "太短"}, "6–32"},
		{Values{"passwords": "abcdef ａｂｃｄｅｆ"}, "有重复"},
		{Values{"human": "captcha"}, "没有「captcha」这种"},
		{Values{"open_at": "2026-12-25T11:00:00Z"}, "已经过去"},
		{Values{"open_at": "2027-01-02T00:00:00Z"}, "最晚 7 天"},
	} {
		if _, err := BuildDrip(1, base.Over(c.v), now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want %q", c.v, err, c.want)
		}
	}
	// all of it at once, and a wrong 口令 is not shown
	if _, err := BuildDrip(1, Values{"passwords": "se-c"}, now); err == nil || strings.Count(err.Error(), "\n") != 3 || strings.Contains(err.Error(), "se-c") {
		t.Error(err)
	}
}
