package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"hb/internal/auth"
	"hb/internal/provider/lafish"
)

type fakeRecords struct {
	sent   map[string]string // page by cursor, as the site answers
	joined map[string]string
	asked  []lafish.RecordOptions
}

func (f *fakeRecords) History(context.Context, auth.Session) (lafish.HistorySummary, error) {
	return lafish.HistorySummary{InitiatedCount: 3, ParticipatedCount: 9, SentAmount: "12.50", ReceivedAmount: "7.70"}, nil
}

func (f *fakeRecords) Sent(_ context.Context, _ auth.Session, o lafish.RecordOptions) (l lafish.SentList, err error) {
	f.asked = append(f.asked, o)
	return l, json.Unmarshal([]byte(f.sent[o.Cursor]), &l)
}

func (f *fakeRecords) Joined(_ context.Context, _ auth.Session, o lafish.RecordOptions) (l lafish.ParticipationList, err error) {
	f.asked = append(f.asked, o)
	return l, json.Unmarshal([]byte(f.joined[o.Cursor]), &l)
}

func TestReceived(t *testing.T) {
	activity := `"activity":{"id":"` + idDirect + `","title":"包\u001b[31m","status":"ended","author":{"username":"alice"}`
	claim := func(amount, more string) string {
		return `{"kind":"claim","claim":{"id":"c","claimedAt":"2026-12-19T02:00:00.000Z","sourcePassword":"我的口令","amount":"` + amount + `",` + more + `}}`
	}
	f := &fakeRecords{joined: map[string]string{
		"": `{"total":7,"nextCursor":"n2","items":[` + strings.Join([]string{
			claim("1.00", activity+`},"payment":{"status":"confirmed"}`),
			claim("2.00", activity+`},"payment":{"status":"waiting","reason":"funds"}`),
			claim("3.00", activity+`,"funding":"balance"}`),
			claim("4.00", activity+`,"funding":"points","points":{"name":"D币","unit":"D币"}},"payment":{"status":"failed"}`),
		}, ",") + `]}`,
		"n2": `{"total":7,"nextCursor":null,"items":[
			{"kind":"registration","registration":{"id":"r","registeredAt":"2026-12-19T01:00:00.000Z","status":"not_won","drawAt":null,"claim":null,` + activity + `}}},
			{"kind":"registration","registration":{"id":"r","registeredAt":"2026-12-19T01:00:00.000Z","status":"won","drawAt":null,"claim":{"amount":"5.00","payment":{"status":"sending"}},` + activity + `}}},
			{"kind":"registration","registration":{"id":"r","registeredAt":"2026-12-19T01:00:00.000Z","status":"registered","drawAt":"2026-12-20T01:00:00.000Z","claim":null,` + activity + `}}}]}`,
	}}
	var out bytes.Buffer
	if err := executeReceived(context.Background(), f, auth.Session{}, recordsOptions{Status: "ended", Limit: 6}, &out); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{
		"一共参与 9 个，领到 7.70 LDC", "领到 1.00 LDC · 已到账", "领到 2.00 LDC · 发放暂停", "领到 3.00 LDC · 已进🐟额",
		"领到 4.00 D币 · 发放失败，没有到账", "未中奖", "中奖 5.00 LDC · 发放中", "@alice", packetLink(idDirect), "显示 6 个，共 7 个",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") || strings.Contains(got, "开奖 ") {
		t.Errorf("an escape from a title, or more than --limit:\n%q", got)
	}
	if len(f.asked) != 2 || f.asked[0].Status != "finished" || f.asked[1].Cursor != "n2" {
		t.Errorf("asked %+v", f.asked)
	}

	out.Reset()
	if err := executeReceived(context.Background(), f, auth.Session{}, recordsOptions{Status: "all", Limit: 20, JSON: true}, &out); err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Count int
		Items []struct{ Link string }
	}
	if err := json.Unmarshal(out.Bytes(), &answer); err != nil || answer.Count != 7 || answer.Items[6].Link != packetLink(idDirect) {
		t.Errorf("err=%v answer=%+v", err, answer)
	}
	if strings.Contains(out.String(), "我的口令") {
		t.Error("the 口令 is in the output")
	}
}

func TestSent(t *testing.T) {
	f := &fakeRecords{sent: map[string]string{"": `{"total":5,"nextCursor":null,"items":[
		{"id":"` + idDirect + `","title":"均分","status":"active","createdAt":"2026-12-19T02:00:00.000Z","openedAt":null,"deadlineAt":null,"totalCount":10,"claimedCount":4,"reward":{"mode":"fixed","totalAmount":"10.00"}},
		{"id":"` + idDirect + `","title":"奖池","status":"ended","createdAt":"2026-12-19T02:00:00.000Z","totalCount":500,"claimedCount":2,"poolLeft":"1.20","funding":"balance","reward":{"mode":"code","totalAmount":"5.00"}},
		{"id":"` + idDirect + `","title":"抽奖","status":"ended","createdAt":"2026-12-19T02:00:00.000Z","totalCount":1,"claimedCount":1,"draw":{"state":"completed","registeredCount":8,"participantLimit":null}},
		{"id":"` + idDirect + `","title":"抢完","status":"ended","createdAt":"2026-12-19T02:00:00.000Z","totalCount":3,"claimedCount":3},
		{"id":"` + idDirect + `","title":"没开","status":"draft","createdAt":"2026-12-19T02:00:00.000Z","totalCount":3,"claimedCount":0}]}`}}
	var out bytes.Buffer
	if err := executeSent(context.Background(), f, auth.Session{}, recordsOptions{Status: "all", Limit: 20}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"一共发过 3 个，被领走 12.50 LDC", "进行中 均分  已领 4/10 份 · 共 10.00 LDC", "已结束 奖池  2 人领到 · 奖池剩 1.20 LDC · 共 5.00 LDC（🐟额）",
		"已开奖 抽奖  已报名 8 人", "已领完 抢完", "草稿 没开",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestRecordOptions(t *testing.T) {
	for _, args := range [][]string{{"received", "--status", "draft"}, {"sent", "--status", "x"}, {"sent", "--limit", "0"}} {
		if _, err := runCmd(t, args...); err == nil || !strings.HasPrefix(err.Error(), "--") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
