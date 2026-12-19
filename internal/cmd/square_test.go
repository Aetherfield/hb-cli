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

type stubSquareClient struct {
	pages []lafish.DiscoveryList
	calls int
}

func (s *stubSquareClient) ListSquare(_ context.Context, _ auth.Session, _ lafish.SquareOptions) (lafish.DiscoveryList, error) {
	idx := s.calls
	s.calls++
	if idx >= len(s.pages) {
		return lafish.DiscoveryList{}, nil
	}
	return s.pages[idx], nil
}

func TestExecuteSquareTextAndJSON(t *testing.T) {
	client := &stubSquareClient{
		pages: []lafish.DiscoveryList{
			{
				Total: 2,
				Items: []lafish.DiscoveryCard{
					{
						ID:                "00000000-0000-0000-0000-000000000001",
						Title:             "测试🐟额红包",
						ParticipationMode: "direct",
						Funding:           "balance",
						Author:            lafish.ActivityAuthor{Username: "alice"},
						Quantity:          lafish.PublicQuantity{Mode: "exact", Remaining: 5, Total: 10},
						Reward:            &lafish.ActivityRewardSummary{TotalAmount: "10.00"},
					},
				},
				NextCursor: "p2",
			},
			{
				Total: 2,
				Items: []lafish.DiscoveryCard{
					{
						ID:                "00000000-0000-0000-0000-000000000002",
						Title:             "代码判定包",
						ParticipationMode: "code",
						HumanCheck:        true,
						HumanCheckMethod:  "cap",
						Author:            lafish.ActivityAuthor{Username: "bob"},
						Quantity:          lafish.PublicQuantity{Mode: "pool", Left: "20.00"},
					},
				},
			},
		},
	}

	var buf bytes.Buffer
	err := executeSquare(context.Background(), client, auth.Session{}, squareOptions{
		Status: "active",
		Type:   "all",
		Limit:  10,
	}, &buf)
	if err != nil {
		t.Fatalf("executeSquare text failed: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"测试🐟额红包", "🐟额", "剩 5/10 份", "代码判定包", "验证:cap", "奖池剩 20.00 LDC"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}

	// JSON output
	client.calls = 0
	buf.Reset()
	err = executeSquare(context.Background(), client, auth.Session{}, squareOptions{
		Status: "active",
		Type:   "all",
		Limit:  10,
		JSON:   true,
	}, &buf)
	if err != nil {
		t.Fatalf("executeSquare json failed: %v", err)
	}
	var parsed struct {
		Count int `json:"count"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if parsed.Count != 2 || parsed.Total != 2 {
		t.Fatalf("unexpected counts: %+v", parsed)
	}
}
