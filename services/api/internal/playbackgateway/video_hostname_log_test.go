package playbackgateway

import (
	"bytes"
	"encoding/json"
	"log"
	"strings"
	"testing"
	"time"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/services/directplay"
)

// TestVideoDecisionLogsOnlyRejectedDownloadHostname 验证普通决策日志仅公开合法的拒绝主机名。
func TestVideoDecisionLogsOnlyRejectedDownloadHostname(t *testing.T) {
	for _, test := range []struct {
		name, host, want string
		reason           p115.DownloadURLPolicyReason
	}{
		{name: "hostname", host: "UNTRUSTED.EXAMPLE", want: "untrusted.example", reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "IPv4", host: "192.0.2.1", reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "IPv6", host: "2001:db8::1", reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "URL", host: "https://user:fixture-secret@untrusted.example/private?t=fixture-signature", reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "port", host: "untrusted.example:8443", reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "injection", host: "untrusted.example\nforged=true", reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "too long", host: strings.Repeat("a", 254), reason: p115.DownloadURLPolicyHostNotAllowed},
		{name: "other policy", host: "untrusted.example", reason: p115.DownloadURLPolicySchemeNotHTTPS},
	} {
		t.Run(test.name, func(t *testing.T) {
			policy := &p115.DownloadURLPolicyError{Reason: test.reason, Scheme: "https", Host: test.host}
			detail := p115.InspectFailureDetail(policy)
			var output bytes.Buffer
			gateway := &Gateway{logger: log.New(&output, "", 0)}
			gateway.logVideoDecision(videoDecision{
				Decision: "fallback", Stage: "direct_play", ReasonCode: "provider_protocol",
				StatusCode: 206, UpstreamStatus: 206, StartedAt: time.Now(),
				ProviderFailure: directplay.FailureContext{ProviderOperation: "get_download_url", ProviderDetail: detail},
			})
			if test.want != "" {
				if !strings.Contains(output.String(), `providerRejectedHost="`+test.want+`"`) {
					t.Fatalf("missing rejected hostname: %s", output.String())
				}
				t.Logf("REJECTED_HOST_LOG %s", strings.TrimSpace(output.String()))
			} else if strings.Contains(output.String(), "providerRejectedHost=") {
				t.Fatalf("unsafe or unrelated hostname logged: %s", output.String())
			}
			//lint:ignore SA9005 验证序列化结果不含主机名
			encoded, err := json.Marshal(detail)
			if err != nil {
				t.Fatal(err)
			}
			if test.want != "" && (strings.Contains(policy.Error(), test.want) || strings.Contains(string(encoded), test.want)) {
				t.Fatal("hostname escaped into public error or JSON")
			}
			assertSecretsAbsent(t, output.String(), "fixture-secret", "fixture-signature", "/private", "forged=true")
		})
	}
}
