package notification

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TimothyYe/godns/internal/settings"
)

type wxPusherTransport func(*http.Request) (*http.Response, error)

func (f wxPusherTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return f(req)
}

func TestWxPusherConfig(t *testing.T) {
	if _, ok := initNotifications(&settings.Settings{})[WxPusher]; ok {
		t.Fatal("unexpected default registration")
	}
	dir := t.TempDir()
	t.Setenv("GODNS_SPT_PATH", filepath.Join(dir, "secret"))
	if err := os.WriteFile(os.Getenv("GODNS_SPT_PATH"), []byte("SPT_local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for ext, input := range map[string]string{
		"json": `{"notify":{"wxpusher":{"enabled":true,"spt_file":"$GODNS_SPT_PATH","spt":"SPT_unused"}}}`,
		"yaml": "notify:\n  wxpusher:\n    enabled: true\n    spt: SPT_unused\n    spt_file: $GODNS_SPT_PATH\n",
	} {
		path := filepath.Join(dir, "config."+ext)
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		var conf settings.Settings
		if err := settings.LoadSettings(path, &conf); err != nil {
			t.Fatal(err)
		}
		n, ok := initNotifications(&conf)["wxpusher"].(*WxPusherNotification)
		if !ok || n.client.Timeout <= 0 {
			t.Fatal("expected registered notifier with timeout")
		}
		n.client.Transport = wxPusherTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodPost || req.URL.String() != "https://wxpusher.zjiecode.com/api/send/message/simple-push" ||
				req.Header.Get("Content-Type") != "application/json" {
				t.Fatal("unexpected request")
			}
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if len(body) != 3 || body["spt"] != "SPT_local" || body["contentType"] != float64(1) ||
				body["content"] != "GoDNS updated DNS records." {
				t.Fatal("unexpected payload")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"code":1000,"success":true,"data":[{"code":1000}]}`))}, nil
		})
		if err := n.Send("[ test ] of example.invalid (via provider)", "192.0.2.1"); err != nil {
			t.Fatal(err)
		}
		if err := conf.SaveSettings(path); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || strings.Contains(string(data), "SPT_local") {
			t.Fatal("saved config should not contain file secret")
		}
	}
}

func TestWxPusherInvalidInput(t *testing.T) {
	for _, cfg := range []settings.WxPusherNotify{
		{}, {SPT: "SPT_"}, {SPT: "AT_demo"}, {SPT: "SPT_one;SPT_two"},
		{SPT: "SPT_demo", SPTFile: filepath.Join(t.TempDir(), "missing")},
		{SPT: "SPT_demo", MsgTemplate: "{{ .Invalid }}"},
	} {
		n := NewWxPusherNotification(&settings.Settings{}).(*WxPusherNotification)
		n.config = cfg
		n.client.Transport = wxPusherTransport(func(*http.Request) (*http.Response, error) {
			t.Fatal("unexpected request")
			return nil, nil
		})
		err := n.Send("", "")
		if err == nil || strings.Contains(err.Error(), "SPT_demo") || strings.Contains(err.Error(), "missing") {
			t.Fatal("expected sanitized configuration error")
		}
	}
}

func TestWxPusherResponse(t *testing.T) {
	const accepted = `{"code":1000,"data":[{"code":1000,"success":true}]}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		ok     bool
	}{
		{"accepted", 200, accepted, true},
		{"transport", 0, "", false},
		{"redirect", 307, accepted, false},
		{"server error", 503, accepted, false},
		{"malformed", 200, accepted + "!", false},
		{"oversize", 200, accepted + strings.Repeat(" ", 65536), false},
		{"rejected", 200, `{"code":1001,"msg":"SPT_demo","data":[{"code":1000}]}`, false},
		{"false success", 200, `{"code":1000,"success":false,"data":[{"code":1000}]}`, false},
		{"absent", 200, `{"code":1000}`, false},
		{"empty", 200, `{"code":1000,"data":[]}`, false},
		{"multiple", 200, `{"code":1000,"data":[{"code":1000},{"code":1000}]}`, false},
		{"recipient error", 200, `{"code":1000,"data":[{"code":1001}]}`, false},
		{"recipient rejected", 200, `{"code":1000,"data":[{"code":1000,"success":false}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := NewWxPusherNotification(&settings.Settings{}).(*WxPusherNotification)
			n.config = settings.WxPusherNotify{SPT: "SPT_demo", MsgTemplate: `{{ .Domain }} -> {{ .CurrentIP }}`}
			calls := 0
			n.client.Transport = wxPusherTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				var body struct {
					Content string
					SPT     string
				}
				if json.NewDecoder(req.Body).Decode(&body) != nil || body.Content != "example.invalid -> 192.0.2.1" || body.SPT != "SPT_demo" {
					t.Fatal("unexpected template output or token")
				}
				if tc.status == 0 {
					return nil, errors.New("SPT_demo")
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Location": {"https://elsewhere.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			err := n.Send("example.invalid", "192.0.2.1")
			if calls != 1 || (err == nil) != tc.ok || (err != nil && strings.Contains(err.Error(), "SPT_demo")) {
				t.Fatal("unexpected send result or leaked response")
			}
		})
	}
}
