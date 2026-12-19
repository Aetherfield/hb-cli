package lafish

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hb/internal/auth"
	"hb/internal/httpx"
)

type JudgePerson struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	AvatarURL   string `json:"avatarUrl"`
}

type JudgeStats struct {
	Hongbao int `json:"hongbao"`
	Judged  int `json:"judged"`
	Claimed int `json:"claimed"`
}

type JudgeNotice struct {
	Text string `json:"text"`
	At   string `json:"at"`
}

type SquareJudge struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Author      JudgePerson  `json:"author"`
	Featured    bool         `json:"featured"`
	BySiteOwner bool         `json:"bySiteOwner"`
	Network     bool         `json:"network"`
	Old         bool         `json:"old,omitempty"`
	Updating    int          `json:"updating,omitempty"`
	Outdated    bool         `json:"outdated,omitempty"`
	Notice      *JudgeNotice `json:"notice,omitempty"`
	Stats       JudgeStats   `json:"stats"`
}

type SquareJudgeList struct {
	Items      []SquareJudge `json:"items"`
	NextCursor string        `json:"nextCursor"`
}

type JudgeSquareOptions struct {
	Tab    string // featured | all
	Sort   string // recent | used
	Cursor string
}

type JudgePageVersion struct {
	N          int    `json:"n"`
	DeployedAt string `json:"deployedAt"`
	Opened     int    `json:"opened"`
}

type JudgePage struct {
	SquareJudge
	Own        bool               `json:"own"`
	Listed     bool               `json:"listed"`
	CodePublic string             `json:"codePublic"`
	Versions   []JudgePageVersion `json:"versions"`
	Version    *struct {
		N           int    `json:"n"`
		Fingerprint string `json:"fingerprint"`
		DeployedAt  string `json:"deployedAt"`
		Code        string `json:"code"`
	} `json:"version"`
}

type JudgeVersionCode struct {
	N           int    `json:"n"`
	Fingerprint string `json:"fingerprint"`
	Code        string `json:"code"`
	Tests       string `json:"tests,omitempty"`
}

type MyJudge struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	CodePublic  string       `json:"codePublic"`
	CreatedAt   string       `json:"createdAt"`
	UpdatedAt   string       `json:"updatedAt"`
	Opened      int          `json:"opened"`
	Listed      bool         `json:"listed"`
	Featurable  bool         `json:"featurable"`
	Featured    *int         `json:"featured"`
	Outdated    bool         `json:"outdated"`
	Notice      *JudgeNotice `json:"notice"`
	Stats       JudgeStats   `json:"stats"`
	Latest      *struct {
		N          int    `json:"n"`
		DeployedAt string `json:"deployedAt"`
		Passed     bool   `json:"passed"`
	} `json:"latest"`
	Usable *struct {
		N int `json:"n"`
	} `json:"usable"`
}

type MyJudgeVersion struct {
	N           int    `json:"n"`
	Fingerprint string `json:"fingerprint"`
	DeployedAt  string `json:"deployedAt"`
	CheckedAt   string `json:"checkedAt"`
	Protocol    int    `json:"protocol"`
	Passed      bool   `json:"passed"`
	Opened      int    `json:"opened"`
	WithdrawnAt string `json:"withdrawnAt"`
}

type MyJudgeDetail struct {
	MyJudge
	Versions     []MyJudgeVersion `json:"versions"`
	PublicN      *int             `json:"publicN"`
	Updating     *int             `json:"updating"`
	Withdrawable *int             `json:"withdrawable"`
}

// JudgeCheckTarget is where a deploy goes: one's own 判定器 by ID alone, or a
// new one by name. A new one is made with the site's defaults, 结束后公开 and
// not in the 广场: making code public cannot be taken back, so a deploy never does.
type JudgeCheckTarget struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	BasedOn     string `json:"basedOn,omitempty"`
}

type JudgeCheckInput struct {
	Code  string            `json:"code"`
	Tests string            `json:"tests"`
	Judge *JudgeCheckTarget `json:"judge,omitempty"`
}

type JudgeProblem struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

type JudgeTestOutcome struct {
	Name    string          `json:"name"`
	Passed  bool            `json:"passed"`
	Problem string          `json:"problem,omitempty"`
	Actual  json.RawMessage `json:"actual,omitempty"`
	Ms      *int            `json:"ms,omitempty"`
}

type JudgeCheckResult struct {
	Fingerprint         string             `json:"fingerprint"`
	TestsDigest         string             `json:"testsDigest"`
	Protocol            int                `json:"protocol"`
	Passed              bool               `json:"passed"`
	NetworkProblems     []string           `json:"networkProblems,omitempty"`
	DeclarationProblems []string           `json:"declarationProblems,omitempty"`
	Reminders           []string           `json:"reminders,omitempty"`
	Problems            []JudgeProblem     `json:"problems"`
	TestsProblem        string             `json:"testsProblem,omitempty"`
	LoadProblem         string             `json:"loadProblem,omitempty"`
	Tests               []JudgeTestOutcome `json:"tests"`
	Unstable            []string           `json:"unstable"`
	SlowestMs           *int               `json:"slowestMs"`
	CheckedAt           string             `json:"checkedAt"`
	Kind                string             `json:"kind"`
	DeploysLeft         int                `json:"deploysLeft"`
	Judge               *struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Version     int    `json:"version"`
	} `json:"judge,omitempty"`
}

// JudgeTryHongbao is the 红包 a try pretends to be in. The site takes no
// fields but its own and refuses a request with another.
type JudgeTryHongbao struct {
	Title string `json:"title"`
	Total int    `json:"total"` // 分
}

type JudgeTryInput struct {
	Params  map[string]any  `json:"params"`
	Hongbao JudgeTryHongbao `json:"hongbao"`
	Input   string          `json:"input"`
}

// JudgeTry is one judgment on no 红包: {judged,added,settled} from protocol 5,
// {ok,amount} before it, or {failure,detail} when the code did not answer.
type JudgeTry struct {
	Judged  bool   `json:"judged,omitempty"`
	Added   int    `json:"added"` // 分
	Settled bool   `json:"settled"`
	OK      *bool  `json:"ok,omitempty"`
	Amount  int    `json:"amount,omitempty"` // 分
	Message string `json:"message,omitempty"`
	Failure string `json:"failure,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// judgeRunTimeout is for what runs the tests before it answers: up to 200 of
// them, twice each.
const judgeRunTimeout = 8 * time.Minute

// doJudge is do for what runs a 判定器: it waits for a long run, and keeps
// what a 429 says (the day's deploys used up is not "try in a second").
func (l *Lafish) doJudge(ctx context.Context, s auth.Session, method, path string, body any) (json.RawMessage, error) {
	client, web := *l.HTTP, *l.HTTP.HTTP
	web.Timeout = judgeRunTimeout
	client.HTTP = &web
	slow := *l
	slow.HTTP = &client
	raw, err := slow.do(ctx, s, method, path, body)
	var limited *httpx.RateLimitedError
	if errors.As(err, &limited) {
		var env struct {
			Error struct{ Code, Message string }
		}
		if json.Unmarshal(limited.Body, &env) == nil && strings.HasPrefix(env.Error.Code, "JUDGE_") {
			return nil, &APIError{Status: http.StatusTooManyRequests, Code: env.Error.Code, Message: env.Error.Message,
				RetryAfter: limited.RetryAfter, Body: limited.Body, ByToken: s.Token != ""}
		}
	}
	return raw, err
}

func (l *Lafish) ListSquareJudges(ctx context.Context, s auth.Session, opts JudgeSquareOptions) (SquareJudgeList, error) {
	q := url.Values{}
	if opts.Tab == "all" {
		q.Set("tab", "all")
	} else {
		q.Set("tab", "featured")
	}
	if opts.Sort == "used" {
		q.Set("sort", "used")
	} else {
		q.Set("sort", "recent")
	}
	if opts.Cursor != "" {
		q.Set("cursor", opts.Cursor)
	}
	raw, err := l.do(ctx, s, http.MethodGet, "/judges?"+q.Encode(), nil)
	if err != nil {
		return SquareJudgeList{}, err
	}
	var out SquareJudgeList
	if err := json.Unmarshal(raw, &out); err != nil {
		return SquareJudgeList{}, fmt.Errorf("lafish /judges: bad JSON: %w", err)
	}
	return out, nil
}

func (l *Lafish) GetJudgePage(ctx context.Context, s auth.Session, id string) (JudgePage, error) {
	raw, err := l.do(ctx, s, http.MethodGet, "/judges/"+url.PathEscape(id), nil)
	if err != nil {
		return JudgePage{}, err
	}
	var env struct {
		Judge JudgePage `json:"judge"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return JudgePage{}, fmt.Errorf("lafish /judges/%s: bad JSON: %w", id, err)
	}
	return env.Judge, nil
}

func (l *Lafish) GetJudgeVersionCode(ctx context.Context, s auth.Session, id string, version int) (JudgeVersionCode, error) {
	path := fmt.Sprintf("/judges/%s/versions/%d", url.PathEscape(id), version)
	raw, err := l.do(ctx, s, http.MethodGet, path, nil)
	if err != nil {
		return JudgeVersionCode{}, err
	}
	var out JudgeVersionCode
	if err := json.Unmarshal(raw, &out); err != nil {
		return JudgeVersionCode{}, fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return out, nil
}

func (l *Lafish) ListMyJudges(ctx context.Context, s auth.Session) ([]MyJudge, error) {
	raw, err := l.do(ctx, s, http.MethodGet, "/me/judges", nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Items []MyJudge `json:"items"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("lafish /me/judges: bad JSON: %w", err)
	}
	return env.Items, nil
}

func (l *Lafish) GetMyJudge(ctx context.Context, s auth.Session, id string) (MyJudgeDetail, error) {
	raw, err := l.do(ctx, s, http.MethodGet, "/me/judges/"+url.PathEscape(id), nil)
	if err != nil {
		return MyJudgeDetail{}, err
	}
	var env struct {
		Judge MyJudgeDetail `json:"judge"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return MyJudgeDetail{}, fmt.Errorf("lafish /me/judges/%s: bad JSON: %w", id, err)
	}
	return env.Judge, nil
}

func (l *Lafish) GetMyJudgeVersion(ctx context.Context, s auth.Session, id string, version int) (JudgeVersionCode, error) {
	path := fmt.Sprintf("/me/judges/%s/versions/%d", url.PathEscape(id), version)
	raw, err := l.do(ctx, s, http.MethodGet, path, nil)
	if err != nil {
		return JudgeVersionCode{}, err
	}
	var out JudgeVersionCode
	if err := json.Unmarshal(raw, &out); err != nil {
		return JudgeVersionCode{}, fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return out, nil
}

func (l *Lafish) CheckOrDeployJudge(ctx context.Context, s auth.Session, in JudgeCheckInput) (JudgeCheckResult, error) {
	raw, err := l.doJudge(ctx, s, http.MethodPost, "/judge/check", in)
	if err != nil {
		return JudgeCheckResult{}, err
	}
	var env struct {
		Check JudgeCheckResult `json:"check"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return JudgeCheckResult{}, fmt.Errorf("lafish /judge/check: bad JSON: %w", err)
	}
	return env.Check, nil
}

func (l *Lafish) TryJudge(ctx context.Context, s auth.Session, id string, version int, in JudgeTryInput) (JudgeTry, error) {
	path := fmt.Sprintf("/me/judges/%s/versions/%d/try", url.PathEscape(id), version)
	raw, err := l.doJudge(ctx, s, http.MethodPost, path, in)
	if err != nil {
		return JudgeTry{}, err
	}
	var out JudgeTry
	if err := json.Unmarshal(raw, &out); err != nil {
		return JudgeTry{}, fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return out, nil
}

func (l *Lafish) WithdrawMyJudgeVersion(ctx context.Context, s auth.Session, id string, version int) (MyJudgeDetail, error) {
	path := fmt.Sprintf("/me/judges/%s/versions/%d/withdraw", url.PathEscape(id), version)
	raw, err := l.do(ctx, s, http.MethodPost, path, nil)
	if err != nil {
		return MyJudgeDetail{}, err
	}
	var env struct {
		Judge MyJudgeDetail `json:"judge"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return MyJudgeDetail{}, fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return env.Judge, nil
}

func (l *Lafish) SetMyJudgeListing(ctx context.Context, s auth.Session, id string, listed, featurable bool) (MyJudgeDetail, error) {
	path := fmt.Sprintf("/me/judges/%s/listing", url.PathEscape(id))
	raw, err := l.do(ctx, s, http.MethodPut, path, map[string]bool{
		"listed":     listed,
		"featurable": featurable,
	})
	if err != nil {
		return MyJudgeDetail{}, err
	}
	var env struct {
		Judge MyJudgeDetail `json:"judge"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return MyJudgeDetail{}, fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return env.Judge, nil
}

func (l *Lafish) SetMyJudgeNotice(ctx context.Context, s auth.Session, id string, notice string, outdated bool) (MyJudgeDetail, error) {
	path := fmt.Sprintf("/me/judges/%s/notice", url.PathEscape(id))
	raw, err := l.do(ctx, s, http.MethodPut, path, map[string]any{
		"notice":   notice,
		"outdated": outdated,
	})
	if err != nil {
		return MyJudgeDetail{}, err
	}
	var env struct {
		Judge MyJudgeDetail `json:"judge"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return MyJudgeDetail{}, fmt.Errorf("lafish %s: bad JSON: %w", path, err)
	}
	return env.Judge, nil
}
