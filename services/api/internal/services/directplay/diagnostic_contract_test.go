package directplay

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"strconv"
	"strings"
	"testing"
	"time"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
)

// TestGatewayDiagnosticContractTimingProducer exports actual formatter output
// for the separate Python contract runner; ordinary Go tests need no Python.
func TestGatewayDiagnosticContractTimingProducer(t *testing.T) {
	type timingCase struct {
		Name   string   `json:"name"`
		Fields []string `json:"fields"`
	}
	packet := struct {
		Kind  string       `json:"kind"`
		Cases []timingCase `json:"cases"`
	}{Kind: "timing"}
	media, download := newMediaResolutionCache(1), newDownloadURLCache(1)
	cacheTime := time.Unix(1, 0)
	for index, name := range []string{"miss", "hit", "bypass"} {
		ctx, recorder := withTiming(context.Background())
		now := cacheTime
		recorder.started, recorder.now = now, func() time.Time { return now }
		now = now.Add(3 * time.Millisecond)
		finishPreparation(ctx)
		// Traverse the production stage list: adding a Go timing stage must
		// also keep that stage in the Python filter and summary.
		for stageIndex, stage := range timingStages {
			if stage == "prepare" {
				continue
			}
			calls := 1
			if stage == "preIDWait" {
				calls = 2
			}
			for call := 0; call < calls; call++ {
				finish := measureStage(ctx, stage)
				now = now.Add(time.Duration(stageIndex+1) * time.Millisecond)
				finish()
			}
		}
		now = now.Add(7 * time.Millisecond)
		mediaReason, downloadReason := "", ""
		switch name {
		case "miss":
			mediaReason, downloadReason = "dependent_url_expired", "forced_refresh"
		case "bypass":
			mediaReason, downloadReason = "key_unavailable", "cache_unavailable"
		}
		recordMediaCache(ctx, name, mediaReason)
		recordDownloadCache(ctx, name, downloadReason)
		recordPreIDCache(ctx, name)
		if name != "bypass" {
			// Real capacity removals produce cumulative snapshots 1/2, then
			// 3/4; repeated observations must not become an eviction delta.
			for entry := index * 2; entry < index*2+2; entry++ {
				key := "contract-media-" + strconv.Itoa(entry)
				media.put(key, RedirectCandidate{downloadCacheKey: "contract-download",
					resolvedSHA1: directPlaySourceSHA1, resolvedSize: 1}, cacheTime, cacheTime, cacheTime.Add(time.Hour), "contract-session")
			}
			start, end := index*2+1, index*2+3
			if index == 0 {
				start = 0
			}
			for entry := start; entry < end; entry++ {
				download.put("contract-download-"+strconv.Itoa(entry), p115.DownloadURLResult{
					URL: "https://cdn.115.com/contract-fixture", ExpiresAt: cacheTime.Add(time.Hour),
				}, cacheTime)
			}
			recordCacheUse(ctx, media, download)
		}
		timing := recorder.finish()
		fields := cacheDiagnosticFields(t, timing)
		if fields["preIDWaitCalls"] != "2" || fields["preIDWaitMs"] == "0" {
			t.Fatal("fixture must exercise measured preID waiting")
		}
		for _, stage := range timingStages {
			if fields[stage+"Ms"] == "" || fields[stage+"Calls"] == "" {
				t.Fatalf("fixture omitted timing stage %s", stage)
			}
		}
		packet.Cases = append(packet.Cases, timingCase{Name: name, Fields: timing.LogFields()})
	}
	encoded, err := json.Marshal(packet)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("GATEWAY_DIAGNOSTIC_CONTRACT %s", encoded)
}

// TestGatewayDiagnosticContractWarmProducer 导出只读预热的真实结束与丢弃日志，
// 供跨语言合同核对采集过滤保留固定结果、原因与耗时。
func TestGatewayDiagnosticContractWarmProducer(t *testing.T) {
	var output bytes.Buffer
	previousOutput, previousFlags := log.Writer(), log.Flags()
	log.SetOutput(&output)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
	})
	previousLevel := "info"
	if logging.DebugEnabled() {
		previousLevel = "debug"
	}
	if err := logging.ApplyLevel(t.Context(), "debug"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logging.ApplyLevel(t.Context(), previousLevel) })

	fixture := newWarmFixture(t)
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("WarmSource() rejected")
	}
	fixture.await(t)
	if fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: warmFixturePath}) {
		t.Fatal("duplicate WarmSource() accepted")
	}
	fixture.service.provider = &backgroundRecordingProvider{preIDProvider: fixture.provider, yield: true}
	if !fixture.service.WarmSource(context.Background(), SourceWarmRequest{Path: "/mnt/cloudNAS/115lifetime/Media/busy.mkv"}) {
		t.Fatal("busy WarmSource() rejected")
	}
	fixture.await(t)

	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		if strings.Contains(line, "code=source_warm_") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 3 || strings.Contains(output.String(), "traceId=") || strings.Contains(output.String(), "contract-private") || strings.Contains(output.String(), warmFixturePath) {
		t.Fatalf("warm diagnostic lines=%d", len(lines))
	}
	encoded, err := json.Marshal(struct {
		Kind  string   `json:"kind"`
		Lines []string `json:"lines"`
	}{Kind: "warm", Lines: lines})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("GATEWAY_DIAGNOSTIC_CONTRACT %s", encoded)
}
