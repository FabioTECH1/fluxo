package notifications

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/netip"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"fluxo/internal/config"
	"fluxo/internal/database"
)

func testManager(t *testing.T) *Manager {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(database.CurrentSchemaSQL()); err != nil {
		t.Fatal(err)
	}
	if err = config.InitEncryption(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return New(db)
}

const slackTestURL = "https://hooks.slack.com/services/T001/B002/test_token"

func TestNotificationLinksPreferConfiguredPanelDomain(t *testing.T) {
	m := testManager(t)
	ctx := t.Context()
	checkOrigin := func(want string) {
		t.Helper()
		got, err := m.panelOrigin(ctx)
		if err != nil || got != want {
			t.Fatalf("panel origin = %q, want %q: %v", got, want, err)
		}
	}
	checkOrigin("")
	if _, err := m.SaveChannel(ctx, Slack, ChannelUpdate{Enabled: true, Secret: slackTestURL}, "http://[2001:db8::5]:9595"); err != nil {
		t.Fatal(err)
	}
	checkOrigin("http://[2001:db8::5]:9595")
	if _, err := m.db.Exec("UPDATE panel_domain SET domain='panel.example.test', ssl_provider='letsencrypt' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	checkOrigin("https://panel.example.test")
	if _, err := m.SaveChannel(ctx, Slack, ChannelUpdate{Enabled: true, Revision: 1}, "https://panel.example.test"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.db.Exec("UPDATE panel_domain SET domain='', ssl_provider='' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	checkOrigin("http://[2001:db8::5]:9595")
	if _, err := m.SaveChannel(ctx, Slack, ChannelUpdate{Enabled: true, Revision: 2}, "https://bad.example.test/path"); err != nil {
		t.Fatal(err)
	}
	checkOrigin("http://[2001:db8::5]:9595")
}

func TestNotificationSettingsAndDeliveryRetry(t *testing.T) {
	m := testManager(t)
	ctx := t.Context()
	if err := m.SendTest(ctx, Slack); !errors.Is(err, ErrChannelNotConfigured) {
		t.Fatalf("unexpected unconfigured test: %v", err)
	}
	saved, err := m.SaveChannel(ctx, Slack, ChannelUpdate{Enabled: true, Secret: slackTestURL}, "https://203.0.113.10:9595")
	if err != nil || !saved.SecretSet || saved.Revision != 1 {
		t.Fatal(saved, err)
	}
	var encrypted string
	if err := m.db.QueryRow("SELECT secret FROM notification_channels WHERE channel='slack'").Scan(&encrypted); err != nil ||
		!strings.HasPrefix(encrypted, "enc:") || strings.Contains(encrypted, "test_token") {
		t.Fatal("webhook was not encrypted", err)
	}
	settings, err := m.Settings(ctx)
	wire, marshalErr := json.Marshal(settings)
	if err != nil || marshalErr != nil || len(settings.Channels) != 4 || strings.Contains(string(wire), "test_token") {
		t.Fatal("unexpected settings projection", err, marshalErr)
	}
	if _, err := m.db.Exec(`INSERT INTO sites(id,domain,path) VALUES(4,'example.test','/test');
		INSERT INTO deployments(id,site_id,status,commit_hash,commit_message)
		VALUES(17,4,'failed','cef6887deadbeefcafe0123456789abcdef01234','Fix deployment checkout');
		INSERT INTO notification_deliveries(channel,event_key,revision,title,site,detail,path)
		VALUES('slack','deployment:17',1,'Deployment failed','example.test','main','/sites/4/deployments?deployment_id=17')`); err != nil {
		t.Fatal(err)
	}
	attempts := 0
	m.send = func(_ context.Context, channel Channel, _ AddressSettings, secret string, msg message) error {
		attempts++
		if channel != Slack || secret != slackTestURL || !strings.Contains(msg.textBody(), "https://203.0.113.10:9595/sites/4/deployments?deployment_id=17") {
			t.Fatal("wrong destination or link", channel, msg)
		}
		if msg.commit != "cef6887" || !strings.Contains(msg.emailText(), "Commit: cef6887 - Fix deployment checkout") || strings.Contains(msg.textBody(), "Commit:") {
			t.Fatal("recorded deployment commit was not limited to the email")
		}
		if attempts == 1 {
			return errors.New("Temporary delivery problem.")
		}
		return nil
	}
	if worked, err := m.deliverNext(ctx); !worked || err != nil {
		t.Fatal(worked, err)
	}
	if worked, err := m.deliverNext(ctx); worked || err != nil {
		t.Fatal("retry ignored its delay", worked, err)
	}
	if _, err := m.db.Exec("UPDATE notification_deliveries SET due_at=0"); err != nil {
		t.Fatal(err)
	}
	// A new worker can resume pending work using the saved settings.
	resumed := New(m.db)
	resumed.send = m.send
	if worked, err := resumed.deliverNext(ctx); !worked || err != nil || attempts != 2 {
		t.Fatal("pending notification was not retried", worked, attempts, err)
	}
	if worked, err := resumed.deliverNext(ctx); worked || err != nil {
		t.Fatal("delivered notification was repeated", worked, err)
	}
	if _, err := m.db.Exec(`INSERT INTO notification_deliveries(channel,event_key,revision,title,site,detail,path)
		VALUES('slack','deployment:18',1,'Deployment failed','example.test','','/sites/4/deployments')`); err != nil {
		t.Fatal(err)
	}
	if result, err := m.SaveChannel(ctx, Slack, ChannelUpdate{Enabled: false, Revision: 1}, ""); err != nil || !result.SecretSet {
		t.Fatal("disabling should preserve a saved webhook", result, err)
	}
	if _, err := m.SaveChannel(ctx, Slack, ChannelUpdate{Enabled: true, Revision: 1}, ""); !errors.Is(err, ErrConflict) {
		t.Fatal("another editor overwrote a newer revision", err)
	}
	if worked, err := resumed.deliverNext(ctx); worked || err != nil {
		t.Fatal("an alert queued for previous settings was delivered", worked, err)
	}
}

func TestEmailUsesCurrentAdminWhenRecipientsAreEmpty(t *testing.T) {
	m := testManager(t)
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := m.db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	setAdminEmail := func(address string) {
		t.Helper()
		exec("UPDATE users SET admin_email=? WHERE id=1", address)
	}
	request := ChannelUpdate{
		AddressSettings: AddressSettings{
			SMTPHost: "smtp.example.test", SMTPPort: 587, SMTPTLS: "starttls",
			Username: "sender", From: "sender@example.test",
		},
		Secret: "test-password",
	}
	exec("INSERT INTO users(id,username,token_hash) VALUES(1,'admin','test')")
	if _, err := m.SaveChannel(ctx, Email, request, ""); !errors.Is(err, errEmailRecipientRequired) {
		t.Fatalf("saving without any recipient returned %v", err)
	}
	setAdminEmail(" first@example.test ")
	saved, err := m.SaveChannel(ctx, Email, request, "")
	if err != nil || len(saved.Recipients) != 0 {
		t.Fatal("default recipient should not be copied into the saved settings", saved, err)
	}
	request.Revision = saved.Revision
	request.Secret = ""
	request.Enabled = true
	saved, err = m.SaveChannel(ctx, Email, request, "")
	if err != nil {
		t.Fatal(err)
	}
	var delivered [][]string
	m.send = func(_ context.Context, channel Channel, address AddressSettings, _ string, _ message) error {
		if channel != Email || address.From != request.From {
			t.Fatal("the fallback changed the channel or sender", channel, address)
		}
		delivered = append(delivered, address.Recipients)
		return nil
	}
	if err := m.SendTest(ctx, Email); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO notification_deliveries(channel,event_key,revision,title,site,detail,path)
		VALUES('email','deployment:1',?,'Deployment failed','example.test','main','/sites/1/deployments')`, saved.Revision)
	setAdminEmail("updated@example.test")
	if worked, err := m.deliverNext(ctx); err != nil || !worked {
		t.Fatalf("queued alert delivery = %t, %v", worked, err)
	}

	request.Revision = saved.Revision
	request.Recipients = []string{"ops@example.test", "other@example.test"}
	setAdminEmail("invalid address")
	saved, err = m.SaveChannel(ctx, Email, request, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SendTest(ctx, Email); err != nil {
		t.Fatal(err)
	}
	if len(delivered) != 3 ||
		!slices.Equal(delivered[0], []string{"first@example.test"}) ||
		!slices.Equal(delivered[1], []string{"updated@example.test"}) ||
		!slices.Equal(delivered[2], request.Recipients) {
		t.Fatal("unexpected recipients for the test, queued alert, or override", delivered)
	}

	request.Revision = saved.Revision
	request.Recipients = nil
	if _, err := m.SaveChannel(ctx, Email, request, ""); !errors.Is(err, errEmailRecipientRequired) {
		t.Fatalf("an invalid admin email should not permit an empty list: %v", err)
	}
	setAdminEmail("updated@example.test")
	saved, err = m.SaveChannel(ctx, Email, request, "")
	if err != nil || len(saved.Recipients) != 0 {
		t.Fatal("clearing explicit recipients should restore the fallback", saved, err)
	}
	setAdminEmail("")
	if err := m.SendTest(ctx, Email); !errors.Is(err, errEmailRecipientRequired) || len(delivered) != 3 {
		t.Fatalf("test notification with no recipient was sent or returned the wrong error: %v", err)
	}
	request.Revision = saved.Revision
	request.Enabled = false
	if saved, err := m.SaveChannel(ctx, Email, request, ""); err != nil || saved.Enabled {
		t.Fatal("missing fallback should still allow turning off alerts", saved, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestChatProviderRequests(t *testing.T) {
	for _, tc := range []struct {
		channel        Channel
		target, secret string
		address        AddressSettings
	}{
		{Telegram, "api.telegram.org", "123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ", AddressSettings{ChatID: "-100122"}},
		{Slack, "hooks.slack.com", slackTestURL, AddressSettings{}},
		{Discord, "discord.com", "https://discord.com/api/webhooks/123/demo-token", AddressSettings{}},
	} {
		t.Run(string(tc.channel), func(t *testing.T) {
			var wantTitle string
			var reject bool
			s := sender{http: &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
				if request.Method != "POST" || request.URL.Scheme != "https" || request.URL.Host != tc.target {
					t.Fatal("wrong provider destination", request.URL.Host)
				}
				var body map[string]json.RawMessage
				if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				textField := "text"
				if tc.channel == Discord {
					textField = "content"
					if string(body["allowed_mentions"]) != `{"parse":[]}` || request.URL.Query().Get("wait") != "true" {
						t.Fatal("Discord confirmation or mention settings missing")
					}
				}
				var text string
				if err := json.Unmarshal(body[textField], &text); err != nil || !strings.HasPrefix(text, wantTitle+"\n") {
					t.Fatalf("notification text = %q, want title %q: %v", text, wantTitle, err)
				}
				status := 200
				if reject {
					status = 400
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"ok":true,"description":"` + tc.secret + `"}`))}, nil
			})}}
			for _, alert := range []struct {
				key, title, icon string
			}{
				{"deployment:1", "Deployment failed", "🚀"},
				{"backup:1", "Scheduled backup failed", "💾"},
				{"ssl:1:42", "SSL renewal failed", "🔒"},
			} {
				wantTitle = "❌ " + alert.icon + " " + alert.title
				msg := formatDelivery(delivery{key: alert.key, title: alert.title, site: "example.test"}, "")
				if err := s.send(t.Context(), tc.channel, tc.address, tc.secret, msg); err != nil {
					t.Fatal(err)
				}
			}
			m := testManager(t)
			m.send = s.send
			if _, err := m.SaveChannel(t.Context(), tc.channel, ChannelUpdate{AddressSettings: tc.address, Secret: tc.secret}, ""); err != nil {
				t.Fatal(err)
			}
			wantTitle = "🔔 Fluxo test notification"
			if err := m.SendTest(t.Context(), tc.channel); err != nil {
				t.Fatal(err)
			}
			reject = true
			err := m.SendTest(t.Context(), tc.channel)
			if err == nil || strings.Contains(err.Error(), tc.secret) {
				t.Fatal("remote response was not safely handled")
			}
		})
	}
	for _, ip := range []string{"127.0.0.1", "169.254.169.254", "100.100.100.200", "::1", "fd00::1", "64:ff9b::a00:1"} {
		if publicIP(netip.MustParseAddr(ip)) {
			t.Fatal("non-public addresses must be refused", ip)
		}
	}
	if _, err := validateChannel(Slack, AddressSettings{}, "https://hooks.slack.com@169.254.169.254/services/T/B/s"); err == nil {
		t.Fatal("unrecognized provider origin accepted")
	}
}

func TestEmailUsesTLSAndMultipleEnvelopeRecipients(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	cert := server.Certificate()
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	certificates := server.TLS.Certificates
	host := cert.DNSNames[0]
	for _, mode := range []string{"tls", "starttls"} {
		t.Run(mode, func(t *testing.T) {
			client, raw := net.Pipe()
			defer client.Close()
			done := make(chan error, 1)
			go func() {
				defer raw.Close()
				done <- smtpFixture(raw, certificates, mode)
			}()
			s := sender{smtpRoots: roots, dial: func(context.Context, string, string) (net.Conn, error) { return client, nil }}
			address := AddressSettings{SMTPHost: host, SMTPPort: 587, SMTPTLS: mode, Username: "fixture", From: "sender@example.test",
				Recipients: []string{"first@example.test", "second@example.test", "first@example.test"}}
			if err := s.send(t.Context(), Email, address, "test-password", formatDelivery(delivery{
				key: "deployment:17", title: "Deployment failed", site: "example.test", detail: "main",
				commit: "cef6887deadbeefcafe0123456789abcdef01234", path: "/sites/4/deployments?deployment_id=17",
				commitSubject: strings.Repeat("界", 101) + "\nAdditional commit details",
			}, "https://panel.example.test")); err != nil {
				t.Error(err)
				client.Close()
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func smtpFixture(conn net.Conn, certs []tls.Certificate, mode string) error {
	upgrade := func() { conn = tls.Server(conn, &tls.Config{Certificates: certs}) }
	if mode == "tls" {
		upgrade()
	}
	wire := textproto.NewConn(conn)
	if err := wire.PrintfLine("220 smtp.example.test"); err != nil {
		return err
	}
	want := func(prefix, reply string) error {
		line, err := wire.ReadLine()
		if err != nil {
			return err
		}
		if !strings.HasPrefix(line, prefix) {
			return errors.New("unexpected SMTP command for " + prefix)
		}
		return wire.PrintfLine("%s", reply)
	}
	if mode == "starttls" {
		if err := want("EHLO ", "250-fixture\r\n250 STARTTLS"); err != nil {
			return err
		}
		if err := want("STARTTLS", "220 Start TLS"); err != nil {
			return err
		}
		upgrade()
		wire = textproto.NewConn(conn)
	}
	for _, exchange := range [][2]string{
		{"EHLO ", "250-fixture\r\n250 AUTH PLAIN"}, {"AUTH PLAIN ", "235 Accepted"},
		{"MAIL FROM:<sender@example.test>", "250 Accepted"}, {"RCPT TO:<first@example.test>", "250 Accepted"},
		{"RCPT TO:<second@example.test>", "250 Accepted"}, {"DATA", "354 Continue"},
	} {
		if err := want(exchange[0], exchange[1]); err != nil {
			return err
		}
	}
	data, err := wire.ReadDotBytes()
	if err != nil {
		return err
	}
	email, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if email.Header.Get("To") != "undisclosed-recipients:;" ||
		email.Header.Get("Subject") != "Fluxo - Deployment failed" ||
		bytes.Contains(data, []byte("first@example.test")) || bytes.Contains(data, []byte("second@example.test")) {
		return errors.New("email headers are incorrect or expose recipients")
	}
	mediaType, params, err := mime.ParseMediaType(email.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/alternative" || params["boundary"] == "" {
		return errors.New("email does not include both body formats")
	}
	parts := multipart.NewReader(email.Body, params["boundary"])
	plain, err := parts.NextPart()
	if err != nil {
		return err
	}
	text, err := io.ReadAll(plain)
	if err != nil {
		return err
	}
	const link = "https://panel.example.test/sites/4/deployments?deployment_id=17"
	subject := strings.Repeat("界", 99) + "…"
	const summary = "Your recent deployment for example.test didn’t complete."
	const nextStep = "Review the deployment log in Fluxo to see what stopped it before you retry."
	plainBody := strings.ReplaceAll(string(text), "\r\n", "\n")
	if plain.Header.Get("Content-Type") != "text/plain; charset=UTF-8" ||
		!strings.Contains(plainBody, "Commit: cef6887 - "+subject) || !strings.HasPrefix(plainBody, summary+"\n\n"+nextStep) ||
		!strings.Contains(string(text), link) {
		return errors.New("plain-text email is missing the commit, guidance or panel link")
	}

	alternative, err := parts.NextPart()
	if err != nil {
		return err
	}
	mediaType, params, err = mime.ParseMediaType(alternative.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/related" || params["type"] != "text/html" || params["boundary"] == "" {
		return errors.New("HTML alternative does not contain its inline assets")
	}
	related := multipart.NewReader(alternative, params["boundary"])
	html, err := related.NextPart()
	if err != nil {
		return err
	}
	body, err := io.ReadAll(html)
	if err != nil {
		return err
	}
	logo, err := related.NextPart()
	if err != nil {
		return err
	}
	png, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, logo))
	if err != nil {
		return err
	}
	logoID := strings.Trim(logo.Header.Get("Content-ID"), "<>")
	if html.Header.Get("Content-Type") != "text/html; charset=UTF-8" ||
		!strings.Contains(string(body), "cef6887</code> "+subject) ||
		!strings.Contains(string(body), summary) || !strings.Contains(string(body), nextStep) ||
		!strings.Contains(string(body), `href="`+link+`"`) || !strings.Contains(string(body), ">View deployment</a>") ||
		strings.Contains(string(body), ">fluxo</td>") ||
		!strings.Contains(string(body), "&copy; "+time.Now().Format("2006")+" Fluxo") ||
		logoID == "" || !strings.Contains(string(body), `src="cid:`+logoID+`"`) ||
		logo.Header.Get("Content-Type") != "image/png" || !bytes.Equal(png, emailLogo) {
		return errors.New("HTML email is missing the commit, action or Fluxo branding")
	}
	for _, footer := range []struct {
		url, label string
	}{
		{"https://fluxo.fabiotech.dev", "Website"},
		{"https://fluxo.fabiotech.dev/blog", "Blog"},
		{"https://fluxo.fabiotech.dev/docs/", "Docs"},
	} {
		if !strings.Contains(string(body), `href="`+footer.url+`"`) || !strings.Contains(string(body), ">"+footer.label+"</a>") {
			return errors.New("HTML email is missing a Fluxo footer link")
		}
	}
	if strings.Count(string(body), "href=") != 4 {
		return errors.New("HTML email should have one panel action and three footer links")
	}
	if _, err := related.NextPart(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing HTML part")
	}
	if _, err := parts.NextPart(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing email alternative")
	}

	if err = wire.PrintfLine("250 Accepted"); err != nil {
		return err
	}
	return want("QUIT", "221 Goodbye")
}

func TestEmailTemplateEscapesDetails(t *testing.T) {
	var html bytes.Buffer
	msg := formatDelivery(delivery{key: "ssl:1:42", title: "SSL renewal failed", detail: `Certificate: <example.test & aliases>`}, "")
	if err := renderEmail(&html, msg, "logo@fluxo.local"); err != nil {
		t.Fatal(err)
	}
	if text := html.String(); !strings.Contains(text, "Certificate: &lt;example.test &amp; aliases&gt;") ||
		strings.Contains(text, "View SSL settings") {
		t.Fatal("email details were not escaped or a panel action appeared without an address")
	}
}

func TestRenewalLogMatchesOnlyAffectedActiveCertificates(t *testing.T) {
	m := testManager(t)
	const log = `2026-12-01 00:00:00,001:DEBUG:certbot._internal.main:Arguments: ['renew', '--quiet']
2026-12-01 00:00:01,100:ERROR:certbot._internal.renewal:Failed to renew certificate site-a with error: auth failure
2026-12-01 00:00:01,200:ERROR:certbot._internal.renewal:Failed to renew certificate site-b with error: auth failure
2026-12-01 00:00:02,100:ERROR:certbot._internal.renewal:Failed to renew certificate inactive with error: auth failure
2026-12-01 00:00:03,001:DEBUG:certbot._internal.main:Arguments: ['renew', '--dry-run']
2026-12-01 00:00:04,001:ERROR:certbot._internal.renewal:Failed to renew certificate only-dry-run with error: simulated
`
	failures := map[string]time.Time{}
	if err := parseRenewalFailures(strings.NewReader(log), failures); err != nil || len(failures) != 3 {
		t.Fatal(failures, err)
	}
	if _, err := m.db.Exec(`INSERT INTO notification_channels(channel,enabled,settings,secret,revision,updated_at) VALUES('slack',1,'{}','',1,0);
		INSERT INTO sites(id,domain,path) VALUES(1,'one.example.test','/one'),(2,'two.example.test','/two');
		INSERT INTO certificates(id,site_id,domain,provider,active,cert_path) VALUES
		(1,1,'a.example.test','letsencrypt',1,'/etc/letsencrypt/live/site-a/fullchain.pem'),
		(2,2,'b.example.test','letsencrypt',1,'/etc/letsencrypt/live/site-b/fullchain.pem'),
		(3,1,'inactive.example.test','letsencrypt',0,'/etc/letsencrypt/live/inactive/fullchain.pem'),
		(4,1,'dry.example.test','letsencrypt',1,'/etc/letsencrypt/live/only-dry-run/fullchain.pem')`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.Local)
	for range 2 {
		err := m.queueRenewalFailures(t.Context(), now, failures, func(path string) (certificateDates, error) {
			if strings.Contains(path, "site-b") {
				return certificateDates{issued: now, expires: now.Add(90 * 24 * time.Hour)}, nil
			}
			return certificateDates{issued: now.Add(-60 * 24 * time.Hour), expires: now.Add(3 * 24 * time.Hour)}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	var site string
	if err := m.db.QueryRow("SELECT count(*), site FROM notification_deliveries").Scan(&count, &site); err != nil ||
		count != 1 || site != "one.example.test" {
		t.Fatal("expected one alert for the matching active expiring certificate", count, site, err)
	}
}
