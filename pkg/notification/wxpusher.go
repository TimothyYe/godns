package notification

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/TimothyYe/godns/internal/settings"
)

const wxPusherEndpoint = "https://wxpusher.zjiecode.com/api/send/message/simple-push"

var wxPusherToken = regexp.MustCompile(`^SPT_[a-zA-Z0-9_-]+$`)

// WxPusherNotification sends one personal message per update.
type WxPusherNotification struct {
	config settings.WxPusherNotify
	client *http.Client
}

// NewWxPusherNotification creates a notifier that never forwards tokens to redirects.
func NewWxPusherNotification(conf *settings.Settings) INotification {
	return &WxPusherNotification{
		config: conf.Notify.WxPusher,
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Send omits network details unless the user requests them in a template.
func (n *WxPusherNotification) Send(domain, currentIP string) error {
	token, err := n.config.PersonalToken()
	if err != nil {
		return errors.New("wxpusher: cannot read personal token file")
	}
	if !wxPusherToken.MatchString(token) {
		return errors.New("wxpusher: expected one personal push token (SPT)")
	}

	message := "GoDNS updated DNS records."
	if tpl := n.config.MsgTemplate; tpl != "" {
		message = buildTemplate(currentIP, domain, tpl)
		if strings.TrimSpace(message) == "" {
			return errors.New("wxpusher: message template produced no text")
		}
	}

	payload, err := json.Marshal(map[string]any{
		"spt":         token,
		"content":     message,
		"contentType": 1,
	})
	if err != nil {
		return err
	}
	resp, err := n.client.Post(wxPusherEndpoint, "application/json", bytes.NewReader(payload))
	if err != nil {
		return errors.New("wxpusher: request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("wxpusher: unexpected HTTP status")
	}

	const maxResponse = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(body) > maxResponse {
		return errors.New("wxpusher: invalid response body")
	}
	// An accepted request can still contain a rejected recipient.
	var result struct {
		wxPusherStatus
		Data []wxPusherStatus `json:"data"`
	}
	if json.Unmarshal(body, &result) != nil || !result.accepted() || len(result.Data) != 1 || !result.Data[0].accepted() {
		return errors.New("wxpusher: message acceptance not confirmed")
	}
	return nil
}

type wxPusherStatus struct {
	Code    int             `json:"code"`
	Success json.RawMessage `json:"success"`
}

func (s wxPusherStatus) accepted() bool {
	return s.Code == 1000 && (s.Success == nil || string(s.Success) == "true")
}
