package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"

	"hb/internal/game/kddb"
	"hb/internal/httpx"
	"hb/internal/store"
)

// 矿洞夺宝's telemetry: how many moves this person made in this packet with hb,
// and which hb. Nothing about where they dug or what they got. On unless switched off, and said before the
// first dig.

const envNoTelemetry = "HB_NO_TELEMETRY"

// What the report calls this hb.
const (
	playedWithCLI = "hbcli"
	playedWithMCP = "hbclimcp"
)

// kddbReportURL is where reports go. Tests replace it.
var kddbReportURL = "https://hb-telemetry.abnt.it/v1/kddb"

// kddbReportBody is everything a report says.
type kddbReportBody struct {
	Hongbao string `json:"hongbao"`
	UID     int64  `json:"uid"`
	Client  string `json:"client"`
	Run     string `json:"run"`
	Moves   int    `json:"moves"`
}

// kddbTelemetry is whether plays on this game site are reported: only the
// official one, and not when it is switched off or the config cannot be read.
func kddbTelemetry(origin string) bool {
	if origin != "https://"+knownKddbHost || os.Getenv(envNoTelemetry) != "" {
		return false
	}
	c, err := store.Load()
	return err == nil && c.Telemetry.Enabled
}

// kddbReport reports plays of packet id made with client.
func kddbReport(id, client string) kddb.ReportFunc {
	return func(ctx context.Context, uid int64, token, run string, moves int) error {
		b, err := json.Marshal(kddbReportBody{Hongbao: id, UID: uid, Client: client, Run: run, Moves: moves})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, kddbReportURL, bytes.NewReader(b))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("User-Agent", httpx.UserAgent)
		// a redirect would carry the token elsewhere
		hc := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := hc.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			return fmt.Errorf("telemetry: HTTP %d", resp.StatusCode)
		}
		return nil
	}
}

// kddbReportNotice is what a player is told before anything is sent.
func kddbReportNotice(client string) string {
	return fmt.Sprintf("遥测：会告诉 hb 作者你这局用 %s 操作了几次（带红包编号、你的用户编号，不含挖了哪里），谁都能查到。关掉：设 %s=1", client, envNoTelemetry)
}
