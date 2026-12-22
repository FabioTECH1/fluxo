package updatecheck

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type channelTransport func(*http.Request) (*http.Response, error)

func (f channelTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestChannelDiscovery(t *testing.T) {
	release := func(v string) string {
		return fmt.Sprintf(`{"tag_name":"v%s","html_url":"https://github.com/FabioTECH1/fluxo/releases/tag/v%s","published_at":"2026-12-22T12:00:00Z","immutable":true,"prerelease":true,"body":"Changes"}`, v, v)
	}
	three := release("0.4.72-test.3")
	for _, tc := range []struct {
		name, from, stable, list, want string
	}{
		{"stable isolated", "0.4.71", "0.4.71", "", "0.4.71"},
		{"stable rejects leaked test", "0.4.71", "0.4.72-test.3", "", ""},
		{"test to stable", "0.4.72-test.2", "0.4.72", "", "0.4.72"},
		{"test to test", "0.4.72-test.2", "0.4.71", "[" + three + "]", "0.4.72-test.3"},
		{"numeric ordering", "0.4.72-test.2", "0.4.71", "[" + release("0.4.72-test.10") + "," + three + "]", "0.4.72-test.10"},
		{"ignore unrelated", "0.4.72-test.2", "0.4.71", "[" + strings.Join([]string{release("0.4.73-test.3"), release("0.4.72-rc.4"), release("0.4.72-test.1"), strings.Replace(three, "true", "false", 1), strings.Replace(three, "true", "true,\"draft\":true", 1), release("0.4.72-test.03")}, ",") + "]", "0.4.71"},
		{"wrong repo", "0.4.72-test.2", "0.4.71", "[" + strings.Replace(three, "FabioTECH1", "other", 1) + "]", ""},
		{"unavailable", "0.4.72-test.2", "0.4.71", "{}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewBase(tc.from)
			calls := 0
			c.client.Transport = channelTransport(func(req *http.Request) (*http.Response, error) {
				body := fmt.Sprintf(`{"version":"%s","tag":"v%s","published_at":"2026-12-22T12:00:00Z","release_url":"https://github.com/FabioTECH1/fluxo/releases/tag/v%s"}`, tc.stable, tc.stable, tc.stable)
				switch req.URL.String() {
				case DefaultEndpoint:
				case recentReleases:
					calls++
					body = tc.list
				default:
					t.Fatal(req.URL)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			s := c.Status(context.Background())
			if (calls == 1) != (tc.list != "") || s.LatestVersion != tc.want || s.CheckAvailable != (tc.want != "") || s.UpdateAvailable != AllowsUpgrade(tc.from, tc.want) {
				t.Fatalf("calls=%d status=%+v", calls, s)
			}
			if IsTestVersion(tc.want) && s.ReleaseNotes != "Changes" {
				t.Fatal("missing notes")
			}
			if tc.name == "test to test" {
				c.now = func() time.Time { return time.Now().Add(time.Minute) }
				tc.list = "[" + release("0.4.72-test.4") + "]"
				if c.Status(context.Background()) != s || c.Refresh(context.Background()).LatestVersion != "0.4.72-test.4" {
					t.Fatal("review did not refresh the offer")
				}
			}
		})
	}
}
