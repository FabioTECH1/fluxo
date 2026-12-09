package notifications

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/smtp"
	"strconv"
	"time"
)

const deliveryTimeout = 12 * time.Second

type sender struct {
	http      *http.Client
	smtpRoots *x509.CertPool
	dial      func(context.Context, string, string) (net.Conn, error)
}

func newSender() sender {
	return sender{
		http: &http.Client{
			Transport:     &http.Transport{DialContext: dialPublic, DisableKeepAlives: true},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		dial: dialPublic,
	}
}

func (s sender) send(ctx context.Context, channel Channel, address AddressSettings, secret string, msg message) error {
	ctx, cancel := context.WithTimeout(ctx, deliveryTimeout)
	defer cancel()
	address, err := validateChannel(channel, address, secret)
	if err != nil {
		return err
	}
	text := msg.title + "\n" + msg.textBody()
	if msg.chatIcons != "" {
		text = msg.chatIcons + " " + text
	}
	switch channel {
	case Email:
		return s.email(ctx, address, secret, msg)
	case Telegram:
		return s.post(ctx, "https://api.telegram.org/bot"+secret+"/sendMessage", map[string]any{
			"chat_id": address.ChatID, "text": text, "link_preview_options": map[string]bool{"is_disabled": true},
		}, true)
	case Slack:
		return s.post(ctx, secret, map[string]any{
			"text": text, "mrkdwn": false, "unfurl_links": false, "unfurl_media": false,
		}, false)
	case Discord:
		return s.post(ctx, secret+"?wait=true", map[string]any{
			"content": text, "allowed_mentions": map[string]any{"parse": []string{}}, "flags": 4,
		}, false)
	}
	return errors.New("Choose a notification channel.")
}

func (s sender) post(ctx context.Context, endpoint string, data any, checkTelegram bool) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return errors.New("Could not format the notification.")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("Check the notification destination.")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		return errors.New("Could not reach the notification service.")
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusTooManyRequests:
		return errors.New("The notification service is limiting messages. Try again shortly.")
	case response.StatusCode >= 500:
		return errors.New("The notification service is unavailable. Try again shortly.")
	case response.StatusCode < 200 || response.StatusCode >= 300:
		return errors.New("The notification service rejected the message. Check the destination and access.")
	}
	if checkTelegram {
		var data struct{ OK bool }
		if err := json.NewDecoder(io.LimitReader(response.Body, 32<<10)).Decode(&data); err != nil || !data.OK {
			return errors.New("Telegram did not accept the message. Check the bot and chat.")
		}
	}
	return nil
}

func (s sender) email(ctx context.Context, address AddressSettings, secret string, msg message) error {
	if len(address.Recipients) == 0 {
		return errEmailRecipientRequired
	}
	raw, err := composeEmail(address.From, msg)
	if err != nil {
		return errors.New("Could not format the email notification.")
	}
	conn, err := s.dial(ctx, "tcp", net.JoinHostPort(address.SMTPHost, strconv.Itoa(address.SMTPPort)))
	if err != nil {
		return errors.New("Could not reach the mail server. Check the SMTP host and port.")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return errors.New("Could not set a timeout for the mail server.")
		}
	}
	tlsConfig := &tls.Config{ServerName: address.SMTPHost, MinVersion: tls.VersionTLS12, RootCAs: s.smtpRoots}
	secured := conn
	if address.SMTPTLS == "tls" {
		remote := tls.Client(conn, tlsConfig)
		if err := remote.HandshakeContext(ctx); err != nil {
			return errors.New("Could not secure the connection to the mail server. Check the encryption type.")
		}
		secured = remote
	}
	client, err := smtp.NewClient(secured, address.SMTPHost)
	if err != nil {
		return errors.New("The mail server did not accept the connection. Check the port and encryption type.")
	}
	defer client.Close()
	if address.SMTPTLS == "starttls" {
		if err := client.StartTLS(tlsConfig); err != nil {
			return errors.New("The mail server could not start an encrypted connection. Check the encryption type.")
		}
	}
	if err := client.Auth(smtp.PlainAuth("", address.Username, secret, address.SMTPHost)); err != nil {
		return errors.New("The mail server rejected the sign-in. Check the SMTP username and password.")
	}
	if err := client.Mail(address.From); err != nil {
		return errors.New("The mail server rejected the sender address. Check your SMTP settings.")
	}
	for _, recipient := range address.Recipients {
		if err := client.Rcpt(recipient); err != nil {
			return errors.New("The mail server rejected a recipient. Check the recipient list.")
		}
	}
	writer, err := client.Data()
	if err != nil {
		return errors.New("The mail server did not accept the message.")
	}
	if _, err = writer.Write(raw); err != nil {
		return errors.New("Could not send the message to the mail server.")
	}
	if err = writer.Close(); err != nil {
		return errors.New("The mail server did not accept the message.")
	}
	_ = client.Quit()
	return nil
}

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 4 * time.Second}
	for _, ip := range ips {
		if !publicIP(ip.Unmap()) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("No reachable public address for the notification destination.")
}

var nonPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
}

func publicIP(ip netip.Addr) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, block := range nonPublic {
		if block.Contains(ip) {
			return false
		}
	}
	return true
}
